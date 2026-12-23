package httpapi

import (
	"context"
	"encoding/json"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuthenticatedServerLifecycle(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), SessionTTL: time.Hour, Shadow: true}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	hash, err := security.HashPassword("a long test password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`, "owner", "admin", hash, "owner", 1); err != nil {
		t.Fatal(err)
	}
	h := New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := func(method, path, body string, cookie *http.Cookie, csrf bool, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if csrf {
			r.Header.Set("X-HiveOps-Request", "1")
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("want %d got %d: %s", status, w.Code, w.Body.String())
		}
	}
	check(request("GET", "/api/servers", "", nil, false, ""), 401)
	for _, route := range []string{"/api/overview", "/api/players", "/api/activity", "/api/log-sources"} {
		check(request("GET", route, "", nil, false, ""), 401)
	}
	check(request("POST", "/api/auth/login", `{"username":"admin","password":"a long test password"}`, nil, false, ""), 403)
	check(request("POST", "/api/auth/login", `{}`, nil, true, "https://evil.example"), 403)
	check(request("POST", "/api/auth/login", `{"username":"admin","password":"incorrect"}`, nil, true, ""), 401)
	w := request("POST", "/api/auth/login", `{"username":"admin","password":"a long test password"}`, nil, true, "")
	check(w, 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe cookie")
	}
	cookie := cookies[0]
	for _, route := range []string{"/api/overview", "/api/players", "/api/activity", "/api/log-sources"} {
		check(request("GET", route, "", cookie, false, ""), 200)
	}
	check(request("GET", "/api/activity?after=invalid", "", cookie, false, ""), 400)
	if strings.Contains(w.Body.String(), hash) {
		t.Fatal("password hash exposed")
	}
	check(request("POST", "/api/servers", `{"name":"Invalid","address":"localhost","port":0,"game":"iw4x"}`, cookie, true, ""), 400)
	check(request("POST", "/api/servers", `{"name":"Test","address":"localhost","port":28960,"game":"iw4x","unexpected":true}`, cookie, true, ""), 400)
	w = request("POST", "/api/servers", `{"name":"Test <script>","address":"localhost","port":28960,"game":"iw4x"}`, cookie, true, "")
	check(w, 201)
	var server database.Server
	if err := json.Unmarshal(w.Body.Bytes(), &server); err != nil {
		t.Fatal(err)
	}
	check(request("PUT", "/api/servers/"+server.ID, `{"name":"Renamed","address":"localhost","port":28961,"game":"iw4x"}`, cookie, true, ""), 200)
	check(request("PUT", "/api/servers/missing", `{"name":"Renamed","address":"localhost","port":28961,"game":"iw4x"}`, cookie, true, ""), 404)
	check(request("POST", "/api/servers", `{"name":"Duplicate","address":"localhost","port":28961,"game":"iw4x"}`, cookie, true, ""), 409)
	check(request("GET", "/api/servers", "", cookie, false, ""), 200)
	check(request("DELETE", "/api/servers/"+server.ID, "", cookie, true, ""), 204)
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&count); err != nil || count != 4 {
		t.Fatalf("audit count %d: %v", count, err)
	}
	check(request("POST", "/api/staff", `{"username":"second-owner","password":"another long password","role":"owner"}`, cookie, true, ""), 400)
	w = request("POST", "/api/staff", `{"username":"reader","password":"another long password","role":"viewer"}`, cookie, true, "")
	check(w, 201)
	var viewer database.User
	if err := json.Unmarshal(w.Body.Bytes(), &viewer); err != nil {
		t.Fatal(err)
	}
	if viewer.PasswordHash != "" || strings.Contains(w.Body.String(), "password") {
		t.Fatal("staff creation exposed credentials")
	}
	w = request("POST", "/api/auth/login", `{"username":"reader","password":"another long password"}`, nil, true, "")
	check(w, 200)
	viewerCookie := w.Result().Cookies()[0]
	check(request("GET", "/api/servers", "", viewerCookie, false, ""), 200)
	check(request("POST", "/api/servers", `{"name":"Forbidden","address":"localhost","port":28960,"game":"iw4x"}`, viewerCookie, true, ""), 403)
	check(request("PUT", "/api/servers/anything", `{}`, viewerCookie, true, ""), 403)
	check(request("DELETE", "/api/servers/anything", "", viewerCookie, true, ""), 403)
	check(request("GET", "/api/staff", "", viewerCookie, false, ""), 403)
	check(request("GET", "/api/audit-log", "", viewerCookie, false, ""), 403)
	check(request("GET", "/api/audit-log", "", cookie, false, ""), 200)
	check(request("DELETE", "/api/staff/owner", "", cookie, true, ""), 409)
	check(request("DELETE", "/api/staff/"+viewer.ID, "", cookie, true, ""), 204)
	check(request("GET", "/api/servers", "", viewerCookie, false, ""), 401)
	check(request("POST", "/api/auth/logout", "", cookie, true, ""), 204)
	check(request("GET", "/api/auth/me", "", cookie, false, ""), 401)
	check(request("GET", "/api/missing", "", nil, false, ""), 404)
}

func TestLoginRateLimit(t *testing.T) {
	c := config.Config{Provider: "sqlite", DataDir: t.TempDir(), SessionTTL: time.Hour}
	s, err := database.Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	h := New(s, c, slog.Default())
	for i := 0; i < 11; i++ {
		r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader("{"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-HiveOps-Request", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		want := 400
		if i == 10 {
			want = 429
		}
		if w.Code != want {
			t.Fatalf("attempt %d got %d", i, w.Code)
		}
	}
}
