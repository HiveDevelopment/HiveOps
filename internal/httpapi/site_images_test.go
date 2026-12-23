package httpapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func testPNG(t *testing.T, width, height int, noise bool) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	if noise {
		rand.New(rand.NewSource(1)).Read(picture.Pix)
	} else {
		picture.Set(0, 0, color.NRGBA{255, 0, 0, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, picture); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (f *siteFixture) upload(session, kind, mime string, data []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("PUT", "/api/site-settings/images/"+kind, bytes.NewReader(data))
	r.Header.Set("Content-Type", mime)
	r.Header.Set("X-HiveOps-Request", "1")
	if session != "" {
		r.Header.Set("Cookie", "hiveops_session="+session)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func (f *siteFixture) logoURL() string {
	var look struct{ Logo string }
	if err := json.Unmarshal([]byte(f.call("", "GET", "/api/site", nil, 200)), &look); err != nil {
		f.t.Fatal(err)
	}
	return look.Logo
}

func TestOwnLogo(t *testing.T) {
	// The login page shows the logo, so it is served without community pages too.
	f := newSiteFixture(t, func(c *config.Config) { c.PublicWeb = false })
	good := testPNG(t, 60, 20, false)
	for role, want := range map[string]int{"": 401, "admin": 403, "moderator": 403, "viewer": 403} {
		if w := f.upload(role, "logo", "image/png", good); w.Code != want {
			t.Fatal(role, w.Code)
		}
		f.call(role, "DELETE", "/api/site-settings/images/logo", nil, want)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for name, v := range map[string]struct {
		kind, mime string
		data       []byte
		want       int
	}{
		"svg":           {"logo", "image/svg+xml", svg, 415},
		"svg as png":    {"logo", "image/png", svg, 400},
		"no parameters": {"logo", "image/png; x=1", good, 415},
		"empty":         {"logo", "image/png", nil, 400},
		"cut short":     {"logo", "image/png", good[:len(good)-20], 400},
		"too wide":      {"logo", "image/png", testPNG(t, 1025, 4, false), 400},
		"too detailed":  {"logo", "image/png", testPNG(t, 600, 600, true), 413},
		"unknown kind":  {"other", "image/png", good, 400},
	} {
		if w := f.upload("owner", v.kind, v.mime, v.data); w.Code != v.want {
			t.Fatal(name, w.Code, w.Body.String())
		}
	}
	if f.logoURL() != "" {
		t.Fatal("a refused picture is shown")
	}
	f.call("", "GET", "/api/site/images/logo", nil, 404)

	// Anything behind the picture itself is dropped.
	if w := f.upload("owner", "logo", "image/png", append(bytes.Clone(good), "<script>alert(1)</script>"...)); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	path := f.logoURL()
	w := f.send("", "GET", path, nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal(w.Code, w.Header())
	}
	if c, err := png.DecodeConfig(bytes.NewReader(w.Body.Bytes())); err != nil || c.Width != 60 || c.Height != 20 || strings.Contains(w.Body.String(), "script") {
		t.Fatal(c, err)
	}
	if w = f.send("", "GET", "/api/site/images/logo?v=old", nil); w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("an old address is kept", w.Header())
	}
	if f.upload("owner", "logo", "image/png", testPNG(t, 61, 20, false)).Code != 204 || f.logoURL() == path {
		t.Fatal("a new picture kept the old address")
	}
	f.call("owner", "DELETE", "/api/site-settings/images/logo", nil, 204)
	if f.logoURL() != "" {
		t.Fatal("logo not removed")
	}
	if body := f.call("owner", "GET", "/api/audit-log", nil, 200); !strings.Contains(body, `"site.logo"`) {
		t.Fatal(body)
	}
}
