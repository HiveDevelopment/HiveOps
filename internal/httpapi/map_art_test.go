package httpapi

import (
	"context"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestConfiguredMapArtworkIsBoundedAndReadOnly(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, MapAssetsDir: root}
	s, err := database.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	file, err := os.Create(filepath.Join(root, "art_mp_rust.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if err = jpeg.Encode(file, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	file.Close()
	h := New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := func(path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatal(path, w.Code)
		}
		if want == 200 && w.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatal("wrong content type")
		}
	}
	request("/api/public/maps/mp_rust", 200)
	request("/api/public/maps/missing", 404)
	if err = os.Link(filepath.Join(root, "art_mp_rust.jpg"), filepath.Join(root, "weapon_ak47.jpg")); err != nil {
		t.Fatal(err)
	}
	request("/api/public/weapons/ak47", 200)
	request("/api/public/weapons/missing", 404)
	bundled := httptest.NewRecorder()
	h.ServeHTTP(bundled, httptest.NewRequest("GET", "/api/public/weapons/m4", nil))
	if bundled.Code != 200 || bundled.Header().Get("Content-Type") != "image/png" {
		t.Fatal("bundled weapon icon", bundled.Code)
	}
	request("/api/public/weapons/..%2Fart_mp_rust", 404)
	request("/api/weapons/ak47", 401)
	request("/api/maps/mp_rust", 401)
	request("/api/public/maps/..%2Fsecret", 404)
	t.Run("symlink escape", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "private.jpg")
		if err = os.WriteFile(outside, []byte("not-public"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(outside, filepath.Join(root, "art_mp_escape.jpg")); err != nil {
			t.Skip("symlink creation unavailable")
		}
		request("/api/public/maps/mp_escape", 404)
	})
}

func TestJoinLinkRejectsCommandSyntax(t *testing.T) {
	for _, host := range []string{"example.org/quit", "user@host", "host?command=quit", "localhost;quit", "a%20b"} {
		if joinURL(host, 28960) != "" {
			t.Fatal("unsafe join host", host)
		}
	}
	if joinURL("127.0.0.1", 28960) != "iw4x://127.0.0.1:28960" {
		t.Fatal("protocol framing")
	}
}
