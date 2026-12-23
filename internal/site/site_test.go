package site

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/lang"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func service(t *testing.T, version string) (*Service, *database.Store) {
	t.Helper()
	store, err := database.Open(context.Background(), config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.DB.Close(); lang.SetGame("en") })
	if _, err = store.DB.Exec(`INSERT INTO users VALUES ('owner','owner','unused','owner',1),('admin','admin','unused','admin',1)`); err != nil {
		t.Fatal(err)
	}
	return reopen(t, store, version), store
}

func reopen(t *testing.T, store *database.Store, version string) *Service {
	t.Helper()
	s, err := New(context.Background(), store, version, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSettingsAreCheckedStoredAndApplied(t *testing.T) {
	ctx := context.Background()
	s, store := service(t, "1.0.0")
	v := s.Settings()
	if v.About || v.PublicStaff || v.RequireTwoFactor || v.HideBots || v.Banners || v.Pictures || v.UpdateCheck {
		t.Fatal("something optional starts on", v)
	}
	for name, change := range map[string]func(*Settings){
		"script link":   func(v *Settings) { v.Links = []Link{{"x", "javascript:alert(1)"}} },
		"plain link":    func(v *Settings) { v.Links = []Link{{"x", "http://example.test"}} },
		"login in link": func(v *Settings) { v.Links = []Link{{"x", "https://a:b@example.test"}} },
		"colour":        func(v *Settings) { v.Accent = "red;}" },
		"preset":        func(v *Settings) { v.Preset = "other" },
		"language":      func(v *Settings) { v.Language = "xx" },
		"repository":    func(v *Settings) { v.UpdateRepository = "a/b/../../c" },
		"control":       func(v *Settings) { v.Name = "a\x1b" },
		"owner role":    func(v *Settings) { v.Roles = security.Policy{"owner": {"chat.read": false}} },
		"above ceiling": func(v *Settings) { v.Roles = security.Policy{"viewer": {"rcon.console": true}} },
		"unknown right": func(v *Settings) { v.Roles = security.Policy{"viewer": {"staff.manage": true}} },
	} {
		v := s.Settings()
		change(&v)
		if err := s.Save(ctx, "owner", v); !errors.Is(err, ErrSettings) {
			t.Fatal(name, err)
		}
	}
	v.Name, v.Accent, v.GameLanguage = " Our Servers ", "#3B82F6", "de"
	v.Roles = security.Policy{"viewer": {"players.read": false}, "admin": {"players.read": true}}
	if err := s.Save(ctx, "admin", v); !errors.Is(err, database.ErrAccessDenied) {
		t.Fatal(err)
	}
	if !store.Allowed("viewer", "players.read") {
		t.Fatal("a refused save took effect")
	}
	if err := s.Save(ctx, "owner", v); err != nil {
		t.Fatal(err)
	}
	if store.Allowed("viewer", "players.read") || !store.Allowed("moderator", "players.read") || !store.Allowed("owner", "players.read") {
		t.Fatal("policy not applied")
	}
	// A restart reads the same values back, without the unchanged admin entry.
	store.SetRules(database.Rules{})
	lang.SetGame("en")
	v = reopen(t, store, "1.0.0").Settings()
	if v.Name != "Our Servers" || v.Accent != "#3b82f6" || len(v.Roles) != 1 || store.Allowed("viewer", "players.read") || lang.Game() != "de" {
		t.Fatal(v)
	}
}

func TestLogoSurvivesARestart(t *testing.T) {
	s, store := service(t, "1.0.0")
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveImage(context.Background(), "owner", "icon", b.Bytes()); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Image("icon")
	after, ok := reopen(t, store, "1.0.0").Image("icon")
	if !ok || after.Version != before.Version || !bytes.Equal(after.Data, before.Data) {
		t.Fatal("logo lost")
	}
}

func TestPicturesAreFetchedOnceAndChecked(t *testing.T) {
	requests, answer := 0, "\x89PNG\r\n\x1a\nrest"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Cookie")+r.Header.Get("Referer")+r.Header.Get("X-Forwarded-For") != "" {
			t.Error("visitor details were passed on")
		}
		w.Header().Set("Content-Type", "image/png")
		io.WriteString(w, answer)
	}))
	defer server.Close()
	ctx := context.Background()
	s, _ := service(t, "1.0.0")
	s.pictures.address = server.URL + "/"
	hash, ok := PictureHash(" Player@Example.test ")
	if again, _ := PictureHash("player@example.test"); !ok || again != hash {
		t.Fatal(hash)
	}
	if _, ok = PictureHash("nobody"); ok {
		t.Fatal("accepted text that is no address")
	}
	if _, _, err := s.Picture(ctx, hash); err != ErrNoPicture || requests != 0 {
		t.Fatal("asked while turned off", err)
	}
	v := s.Settings()
	v.Pictures = true
	if err := s.Save(ctx, "owner", v); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if kind, data, err := s.Picture(ctx, hash); err != nil || kind != "image/png" || string(data) != answer {
			t.Fatal(kind, err)
		}
	}
	answer = "<svg onload=alert(1)>"
	other, _ := PictureHash("other@example.test")
	for range 2 {
		if _, _, err := s.Picture(ctx, other); err != ErrNoPicture {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Picture(ctx, "../x"); err != ErrNoPicture || requests != 2 {
		t.Fatal(requests, err)
	}
}

func TestUpdateCheck(t *testing.T) {
	status, answer := 200, `{"tag_name":"v1.2.0","html_url":"https://github.com/HiveSoftware/HiveOps/releases/tag/v1.2.0"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer server.Close()
	s, _ := service(t, "1.1.0")
	s.updates.address = server.URL + "/"
	if v := s.CheckUpdate(context.Background()); !v.Newer || v.Latest != "1.2.0" || v.URL == "" || v.Error != "" {
		t.Fatal(v)
	}
	if s.updates.due("HiveSoftware/HiveOps", time.Now()) || !s.updates.due("other/repo", time.Now()) {
		t.Fatal("wrong time for the next check")
	}
	answer = `{"tag_name":"v1.3.0","html_url":"https://evil.example/x"}`
	if v := s.CheckUpdate(context.Background()); !v.Newer || v.URL != "" {
		t.Fatal(v)
	}
	status = 404
	if v := s.CheckUpdate(context.Background()); v.Newer || v.Error == "" {
		t.Fatal(v)
	}
	for _, c := range []struct {
		latest, current string
		want            bool
	}{{"v1.10.0", "1.9.9", true}, {"1.0.0", "1.0.0", false}, {"1.0.0", "1.0.0-dev", true}, {"1.0.0-rc1", "1.0.0", false}, {"0.9.0", "1.0.0", false}, {"nightly", "1.0.0", false}, {"2.0.0", "unknown", false}} {
		if newer(c.latest, c.current) != c.want {
			t.Fatal(c)
		}
	}
}

func TestBannerHoldsOnlySafeText(t *testing.T) {
	svg := Banner{Name: `<script>"&` + strings.Repeat("x", 90) + "\x00", Status: "Online", Map: "rust", Players: "5 / 18", Game: "IW4x", Accent: `"/><script>`}.SVG()
	if strings.Contains(string(svg), "<script") {
		t.Fatal(string(svg))
	}
	d := xml.NewDecoder(strings.NewReader(string(svg)))
	for {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
}
