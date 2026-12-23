package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestOwnPasswordChange(t *testing.T) {
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), SessionTTL: time.Hour, Shadow: true, SecureCookies: true}
	s, err := database.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	hash, _ := security.HashPassword("old test password")
	for _, id := range []string{"viewer", "owner"} {
		if _, err := s.DB.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (?,?,?,?,?)`, id, id, hash, id, 1); err != nil {
			t.Fatal(err)
		}
	}
	h := New(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	request := func(path, body string, cookie *http.Cookie, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if csrf {
			r.Header.Set("X-HiveOps-Request", "1")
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
	login := request("/api/auth/login", `{"username":"viewer","password":"old test password"}`, nil, true)
	check(login, 200)
	cookie := login.Result().Cookies()[0]
	body := `{"current_password":"old test password","new_password":"new test password"}`
	check(request("/api/account/password", body, nil, true), 401)
	check(request("/api/account/password", body, cookie, false), 403)
	check(request("/api/account/password", `{"current_password":"incorrect","new_password":"new test password"}`, cookie, true), 403)
	check(request("/api/account/password", `{"current_password":"old test password","new_password":"short"}`, cookie, true), 400)
	check(request("/api/account/password", `{"current_password":"old test password","new_password":"new test password","username":"owner"}`, cookie, true), 400)
	changed := request("/api/account/password", body, cookie, true)
	check(changed, 204)
	expired := changed.Result().Cookies()
	if len(expired) != 1 || expired[0].MaxAge != -1 || !expired[0].HttpOnly || !expired[0].Secure || expired[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe expired cookie")
	}
	check(request("/api/account/password", body, cookie, true), 401)
	check(request("/api/auth/login", `{"username":"viewer","password":"old test password"}`, nil, true), 401)
	check(request("/api/auth/login", `{"username":"viewer","password":"new test password"}`, nil, true), 200)
	u, err := s.UserByName(context.Background(), "viewer")
	if err != nil || u.Role != "viewer" || !security.VerifyPassword(u.PasswordHash, "new test password") {
		t.Fatal("account changed incorrectly")
	}
	other, err := s.UserByName(context.Background(), "owner")
	if err != nil || other.PasswordHash != hash {
		t.Fatal("another account changed")
	}
	var actor, target string
	if err := s.DB.QueryRow(`SELECT actor_id,target_id FROM audit_log WHERE action='auth.password.change'`).Scan(&actor, &target); err != nil || actor != "viewer" || target != "viewer" {
		t.Fatal("missing self-change audit", err)
	}
}

func TestPasswordProcessingIsBounded(t *testing.T) {
	a := &API{loginSlots: make(chan struct{}, 2)}
	a.loginSlots <- struct{}{}
	a.loginSlots <- struct{}{}
	w := httptest.NewRecorder()
	a.changePassword(w, httptest.NewRequest("POST", "/api/account/password", strings.NewReader(`{}`)))
	if w.Code != 429 {
		t.Fatal("unbounded concurrent password processing", w.Code)
	}
	<-a.loginSlots
	<-a.loginSlots
	for attempt := 2; attempt <= 11; attempt++ {
		w = httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/account/password", strings.NewReader(`{"new_password":"short"}`))
		r.Header.Set("Content-Type", "application/json")
		a.changePassword(w, r)
		want := 400
		if attempt == 11 {
			want = 429
		}
		if w.Code != want {
			t.Fatalf("attempt %d: want %d got %d", attempt, want, w.Code)
		}
	}
	if w.Header().Get("Retry-After") != "60" {
		t.Fatal("missing retry guidance")
	}
}
