package httpapi

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/security"
	"github.com/HiveSoftware/HiveOps/internal/site"
)

type siteFixture struct {
	t        *testing.T
	store    *database.Store
	site     *site.Service
	h        http.Handler
	restarts int
	header   http.Header
	fresh    func() // a new handler, with unused sign-in limits
}

func newSiteFixture(t *testing.T, change func(*config.Config)) *siteFixture {
	t.Helper()
	ctx := context.Background()
	for _, name := range []string{"HIVEOPS_PUBLIC_WEB", "HIVEOPS_WEB_ALLOWLIST", "HIVEOPS_RCON_WORKERS"} {
		t.Setenv(name, "")
	}
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, Shadow: true, CredentialKey: make([]byte, 32), SessionTTL: time.Hour}
	if change != nil {
		change(&cfg)
	}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	f := &siteFixture{t: t, store: s, header: http.Header{}}
	hash, err := security.HashPassword("fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	player := identity.ID("iw4x", "abc12345")
	for i, id := range []string{"a", "b"} {
		f.exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, id, "Server "+id, 28960+i)
		if _, err = s.Source(ctx, "source-"+id, id); err != nil {
			t.Fatal(err)
		}
		f.exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES (?,?,?,0,'PlayerConnected','{}',1)`, "event-"+id, id, "source-"+id)
		f.exec(`INSERT INTO player_observations VALUES (?,?,?,'iw4x','abc12345',?,1,?)`, "event-"+id, player, id, "Alice on "+id, i)
	}
	for _, role := range []string{"owner", "admin", "moderator", "viewer"} {
		f.exec(`INSERT INTO users VALUES (?,?,?,?,1)`, role, role, hash, role)
		if role != "owner" {
			if err = s.ReplaceServerAccess(ctx, "owner", role, []database.ServerAccess{{ServerID: "a", Moderate: role != "viewer"}}); err != nil {
				t.Fatal(err)
			}
		}
		f.session(role)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if f.site, err = site.New(ctx, s, "1.0.0", log); err != nil {
		t.Fatal(err)
	}
	f.fresh = func() { f.h = NewWithWorkers(s, cfg, log, Workers{Site: f.site, Restart: func() { f.restarts++ }}) }
	f.fresh()
	return f
}

func (f *siteFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.store.DB.Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *siteFixture) send(session, method, path string, body any) *httptest.ResponseRecorder {
	encoded, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, strings.NewReader(string(encoded)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-HiveOps-Request", "1")
	for k, v := range f.header {
		r.Header[k] = v
	}
	if session != "" {
		r.Header.Set("Cookie", "hiveops_session="+session)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func (f *siteFixture) call(session, method, path string, body any, want int) string {
	f.t.Helper()
	w := f.send(session, method, path, body)
	if w.Code != want {
		f.t.Fatalf("%s %s as %q: status=%d want=%d body=%s", method, path, session, w.Code, want, w.Body.String())
	}
	return w.Body.String()
}

// session signs a role in with its own name as the cookie. Signing in for real
// replaces it, because an account has one session.
func (f *siteFixture) session(role string) {
	f.t.Helper()
	f.exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix())
}

type obj = map[string]any

func code(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(at.Unix()/30))
	m := hmac.New(sha1.New, key)
	m.Write(counter[:])
	sum := m.Sum(nil)
	o := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[o:])&0x7fffffff)%1000000)
}

func TestSiteEndpointsNeedTheRightRole(t *testing.T) {
	f := newSiteFixture(t, nil)
	player := identity.ID("iw4x", "abc12345")
	for _, route := range [][2]string{{"GET", "/api/site-settings"}, {"PUT", "/api/site-settings"}, {"POST", "/api/site-settings/update-check"}, {"GET", "/api/host-settings"}, {"PUT", "/api/host-settings"}, {"POST", "/api/restart"}, {"POST", "/api/tags"}, {"DELETE", "/api/tags/x"}, {"DELETE", "/api/staff/viewer/two-factor"}} {
		f.call("", route[0], route[1], obj{}, 401)
		for _, role := range []string{"admin", "moderator", "viewer"} {
			f.call(role, route[0], route[1], obj{}, 403)
		}
	}
	if f.restarts != 0 {
		t.Fatal("restarted without permission")
	}
	f.call("owner", "POST", "/api/restart", nil, 202)
	if f.restarts != 1 {
		t.Fatal("did not restart")
	}
	for _, path := range []string{"/api/chat", "/api/chat/context?message=x", "/api/staff-list", "/api/tags", "/api/players/" + player + "/picture"} {
		f.call("", "GET", path, nil, 401)
	}
	f.call("viewer", "GET", "/api/audit-log", nil, 403)
	f.call("viewer", "PUT", "/api/players/"+player+"/tags/x", nil, 403)

	// Taking a right away closes its page at once, and only for that role.
	v := f.site.Settings()
	v.Roles = security.Policy{"viewer": {"players.read": false, "chat.read": false, "activity.read": false, "staff.read": false, "penalties.read": false, "reports.read": false, "alerts.read": false, "commands.read": false, "players.sessions": false}}
	f.call("owner", "PUT", "/api/site-settings", v, 204)
	for _, path := range []string{"/api/players", "/api/players/" + player, "/api/player-sessions", "/api/chat", "/api/activity", "/api/activity/stream", "/api/staff-list", "/api/penalties", "/api/reports", "/api/alerts", "/api/chat-commands/history", "/api/servers/a/events"} {
		f.call("viewer", "GET", path, nil, 403)
	}
	f.call("moderator", "GET", "/api/players", nil, 200)
	if body := f.call("viewer", "GET", "/api/auth/me", nil, 200); strings.Contains(body, "players.read") || strings.Contains(body, "fixture") || strings.Contains(body, "$2") {
		t.Fatal(body)
	}
}

func TestSearchFollowsServerAccess(t *testing.T) {
	f := newSiteFixture(t, nil)
	player := identity.ID("iw4x", "abc12345")
	for i, id := range []string{"a", "b"} {
		f.exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES (?,?,?,9,'chat','{}',1)`, "say-"+id, id, "source-"+id)
		f.exec(`INSERT INTO community_activity(id,server_id,kind,player_id,name,message,observed_at) VALUES (?,?,'chat',?,?,?,?)`, "say-"+id, id, player, "Alice", "secret of "+id, 1000+i)
	}
	if body := f.call("viewer", "GET", "/api/chat?q=secret", nil, 200); !strings.Contains(body, "secret of a") || strings.Contains(body, "secret of b") || !strings.Contains(body, `"total":1`) {
		t.Fatal(body)
	}
	if body := f.call("owner", "GET", "/api/chat?q=secret", nil, 200); !strings.Contains(body, `"total":2`) {
		t.Fatal(body)
	}
	f.call("viewer", "GET", "/api/chat?server_id=b", nil, 403)
	f.call("viewer", "GET", "/api/chat/context?message=say-b", nil, 404)
	f.call("viewer", "GET", "/api/chat/context?message=say-a", nil, 200)
	f.call("viewer", "GET", "/api/chat/context", nil, 400)
	f.call("viewer", "GET", "/api/chat?from=yesterday", nil, 400)
	f.call("viewer", "GET", "/api/players?address=%25", nil, 400)
	f.call("viewer", "GET", "/api/players?rank=9", nil, 400)
	// Without a page the list stays a plain array.
	if body := f.call("viewer", "GET", "/api/players", nil, 200); !strings.HasPrefix(body, "[") || strings.Contains(body, "on b") {
		t.Fatal(body)
	}
	if body := f.call("viewer", "GET", "/api/players?page=1&page_size=10", nil, 200); !strings.HasPrefix(body, "{") || !strings.Contains(body, `"total":1`) {
		t.Fatal(body)
	}

	f.call("owner", "POST", "/api/tags", obj{"name": "VIP"}, 204)
	var tags []database.Tag
	if err := json.Unmarshal([]byte(f.call("owner", "GET", "/api/tags", nil, 200)), &tags); err != nil || len(tags) != 1 {
		t.Fatal(tags, err)
	}
	f.call("owner", "PUT", "/api/players/"+player+"/tags/"+tags[0].ID, nil, 204)
	if body := f.call("viewer", "GET", "/api/players/"+player, nil, 200); !strings.Contains(body, `"VIP"`) || !strings.Contains(body, `"rank_name"`) {
		t.Fatal(body)
	}
	if body := f.call("viewer", "GET", "/api/players?tag="+tags[0].ID, nil, 200); !strings.Contains(body, "Alice") {
		t.Fatal(body)
	}
	if body := f.call("owner", "GET", "/api/audit-log?page=1&page_size=10&action=tag", nil, 200); !strings.Contains(body, `"total":`) || strings.Contains(body, `"total":0`) {
		t.Fatal(body)
	}
}

func TestTwoFactorLogin(t *testing.T) {
	f := newSiteFixture(t, nil)
	login := func(code string, want int) string {
		t.Helper()
		return f.call("", "POST", "/api/auth/login", obj{"username": "moderator", "password": "fixture-password", "two_factor_code": code}, want)
	}
	login("", 200)
	f.session("moderator")
	// Nobody can require it before their own account is ready.
	v := f.site.Settings()
	v.RequireTwoFactor = true
	f.call("owner", "PUT", "/api/site-settings", v, 409)

	f.call("moderator", "POST", "/api/account/two-factor", obj{"password": "wrong"}, 403)
	enroll := func(session string) (string, []string, time.Time) {
		t.Helper()
		var started struct{ Secret, Address string }
		if err := json.Unmarshal([]byte(f.call(session, "POST", "/api/account/two-factor", obj{"password": "fixture-password"}, 200)), &started); err != nil || !strings.HasPrefix(started.Address, "otpauth://totp/") {
			t.Fatal(started, err)
		}
		f.call(session, "POST", "/api/account/two-factor/confirm", obj{"code": "12"}, 400)
		at := time.Now()
		var done struct {
			Codes []string `json:"backup_codes"`
		}
		if err := json.Unmarshal([]byte(f.call(session, "POST", "/api/account/two-factor/confirm", obj{"code": code(t, started.Secret, at)}, 200)), &done); err != nil || len(done.Codes) != 10 {
			t.Fatal(done, err)
		}
		return started.Secret, done.Codes, at
	}
	// Codes follow this moment, because a slow run can pass into the next 30 seconds.
	secret, backup, enrolled := enroll("moderator")
	var stored string
	if err := f.store.DB.QueryRow(`SELECT secret FROM account_security WHERE user_id='moderator'`).Scan(&stored); err != nil || strings.Contains(stored, secret) {
		t.Fatal("secret stored in the clear", err)
	}
	if body := login("", 401); !strings.Contains(body, `"two_factor":true`) {
		t.Fatal(body)
	}
	if body := f.call("", "POST", "/api/auth/login", obj{"username": "moderator", "password": "wrong"}, 401); strings.Contains(body, "two_factor") {
		t.Fatal("a wrong password reveals two-factor login", body)
	}
	f.fresh()
	login("000", 401)
	login(code(t, secret, enrolled), 401) // spent while confirming
	next := code(t, secret, enrolled.Add(30*time.Second))
	login(next, 200)
	login(next, 401)
	login(backup[0], 200)
	login(backup[0], 401)

	f.fresh()
	enroll("owner")
	f.call("owner", "PUT", "/api/site-settings", v, 204)
	// The others can only reach their own account until they set it up.
	f.call("viewer", "GET", "/api/servers", nil, 403)
	f.call("viewer", "GET", "/api/account/security", nil, 200)
	if body := f.call("viewer", "GET", "/api/auth/me", nil, 200); !strings.Contains(body, `"must_enroll":true`) {
		t.Fatal(body)
	}
	f.session("moderator")
	f.call("moderator", "GET", "/api/servers", nil, 200)

	f.call("owner", "DELETE", "/api/staff/owner/two-factor", nil, 409)
	f.call("owner", "DELETE", "/api/staff/moderator/two-factor", nil, 204)
	f.call("owner", "DELETE", "/api/staff/moderator/two-factor", nil, 404)
	f.call("moderator", "GET", "/api/auth/me", nil, 401)
}

func TestAPIKeysOnlyReadPlainPages(t *testing.T) {
	f := newSiteFixture(t, nil)
	f.call("viewer", "POST", "/api/account/keys", obj{"name": "x", "password": "fixture-password"}, 403)
	f.call("admin", "POST", "/api/account/keys", obj{"name": "x", "password": "wrong"}, 403)
	var made struct{ Key string }
	if err := json.Unmarshal([]byte(f.call("admin", "POST", "/api/account/keys", obj{"name": "Site", "password": "fixture-password"}, 201)), &made); err != nil {
		t.Fatal(err)
	}
	if body := f.call("admin", "GET", "/api/account/security", nil, 200); strings.Contains(body, made.Key) || !strings.Contains(body, `"Site"`) {
		t.Fatal(body)
	}
	player := identity.ID("iw4x", "abc12345")
	f.header.Set("Authorization", "Bearer "+made.Key)
	if body := f.call("", "GET", "/api/servers", nil, 200); strings.Contains(body, "Server b") {
		t.Fatal(body)
	}
	f.call("", "GET", "/api/players/"+player, nil, 200)
	for _, route := range [][2]string{{"GET", "/api/account/security"}, {"POST", "/api/account/keys"}, {"GET", "/api/players/" + player + "/connections"}, {"GET", "/api/player-sessions"}, {"GET", "/api/audit-log"}, {"GET", "/api/players/" + player + "/notes"}, {"POST", "/api/penalties/x/lift"}} {
		f.call("", route[0], route[1], obj{}, 403)
	}
	// A key never borrows a signed-in browser's rights.
	f.header.Set("Authorization", "Bearer hiveops_wrong")
	f.call("owner", "GET", "/api/servers", nil, 401)
	f.header.Set("Authorization", "Bearer "+made.Key)
	time.Sleep(1100 * time.Millisecond)
	limited := false
	for range 25 {
		limited = f.send("", "GET", "/api/tags", nil).Code == 429 || limited
	}
	if !limited {
		t.Fatal("no request limit")
	}
	time.Sleep(1100 * time.Millisecond)
	v := f.site.Settings()
	v.Roles = security.Policy{"admin": {"api.use": false}}
	if err := f.site.Save(context.Background(), "owner", v); err != nil {
		t.Fatal(err)
	}
	f.call("", "GET", "/api/servers", nil, 403)
}

func TestWebsiteAllowlist(t *testing.T) {
	networks := func(text string) []netip.Prefix {
		v, err := config.ParseNetworks(text)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		remote, forwarded, proxies, want string
	}{
		{"203.0.113.9:1", "10.0.0.1", "", "203.0.113.9"},
		{"127.0.0.1:1", "198.51.100.7", "127.0.0.1", "198.51.100.7"},
		{"127.0.0.1:1", "10.0.0.1, 198.51.100.7", "127.0.0.1", "198.51.100.7"},
		{"127.0.0.1:1", "198.51.100.7, 172.16.0.2", "127.0.0.1,172.16.0.0/12", "198.51.100.7"},
		{"[::ffff:127.0.0.1]:1", "", "127.0.0.1", "127.0.0.1"},
		{"127.0.0.1:1", "nonsense", "127.0.0.1", "invalid IP"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := clientAddress(r, networks(c.proxies)).String(); got != c.want {
			t.Fatal(c, got)
		}
	}
	f := newSiteFixture(t, func(c *config.Config) { c.WebAllowlist = networks("10.0.0.0/8") })
	// httptest calls from 192.0.2.1.
	f.header.Set("X-Forwarded-For", "10.0.0.1")
	for _, path := range []string{"/", "/api/site", "/api/public/overview", "/api/servers"} {
		f.call("owner", "GET", path, nil, 403)
	}
	f.call("", "GET", "/healthz", nil, 200)
}

func TestPublicSitePagesShowOnlyWhatWasChosen(t *testing.T) {
	f := newSiteFixture(t, nil)
	f.call("", "GET", "/api/public/about", nil, 404)
	f.call("", "GET", "/banners/a.svg", nil, 404)
	v := f.site.Settings()
	v.Name, v.About, v.Banners, v.Description, v.Festive = "Our Servers", true, true, "Hello", "halloween"
	f.call("owner", "PUT", "/api/site-settings", v, 204)
	if body := f.call("", "GET", "/api/site", nil, 200); !strings.Contains(body, "Our Servers") || !strings.Contains(body, `"festive":"halloween"`) || strings.Contains(body, "require") || strings.Contains(body, "roles") {
		t.Fatal(body)
	}
	if body := f.call("", "GET", "/api/public/about", nil, 200); !strings.Contains(body, "Hello") || !strings.Contains(body, `"staff":[]`) {
		t.Fatal(body)
	}
	f.call("", "GET", "/banners/a.svg", nil, 404)
	if err := f.store.ReplacePublication(context.Background(), "owner", "a", database.Publication{Published: true}); err != nil {
		t.Fatal(err)
	}
	if body := f.call("", "GET", "/banners/a.svg", nil, 200); !strings.Contains(body, "Server a") || strings.Contains(body, "127.0.0.1") {
		t.Fatal(body)
	}
	f.call("", "GET", "/banners/b.svg", nil, 404)
	f.call("", "GET", "/api/public/players/"+identity.ID("iw4x", "abc12345")+"/picture", nil, 404)
}

func TestHostSettingsPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	if err := os.WriteFile(path, []byte(`{"public_web":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newSiteFixture(t, func(c *config.Config) { c.File = path })
	if body := f.call("owner", "GET", "/api/host-settings", nil, 200); !strings.Contains(body, `"available":true`) || !strings.Contains(body, `"your_address":"192.0.2.1"`) {
		t.Fatal(body)
	}
	change := func(name string, value any, want int) {
		t.Helper()
		f.call("owner", "PUT", "/api/host-settings", obj{"changes": obj{name: value}}, want)
	}
	change("shadow", false, 400)
	change("web_allowlist", []string{"10.0.0.0/8"}, 400) // would lock this browser out
	change("web_allowlist", []string{"192.0.2.0/24"}, 204)
	change("rcon_workers", 2, 204)
	c, err := config.LoadFile(path)
	if err != nil || c.RCONWorkers != 2 || len(c.WebAllowlist) != 1 || !c.Shadow {
		t.Fatal(c, err)
	}
	if err = os.WriteFile(path, []byte(`{"broken"`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.call("owner", "POST", "/api/restart", nil, 409)
	if f.restarts != 0 {
		t.Fatal("restarted into a broken file")
	}
}
