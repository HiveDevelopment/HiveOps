package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/notify"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestMessageEndpointsEnforceAccess(t *testing.T) {
	ctx, now := context.Background(), time.Now().UnixMilli()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, Shadow: true, CredentialKey: make([]byte, 32), SessionTTL: time.Hour}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	player := identity.ID("iw4x", "abc12345")
	for i, id := range []string{"a", "b"} {
		exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, id, "Server "+id, 28960+i)
		if _, err = s.Source(ctx, "source-"+id, id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES (?,?,?,0,'PlayerConnected','{}',1)`, "event-"+id, id, "source-"+id)
		exec(`INSERT INTO player_observations VALUES (?,?,?,'iw4x','abc12345',?,1,?)`, "event-"+id, player, id, "Alice on "+id, i)
	}
	for _, role := range []string{"owner", "admin", "moderator", "viewer"} {
		exec(`INSERT INTO users VALUES (?,?,'unused',?,1)`, role, role, role)
		if role != "owner" {
			if err = s.ReplaceServerAccess(ctx, "owner", role, []database.ServerAccess{{ServerID: "a", Moderate: role != "viewer"}}); err != nil {
				t.Fatal(err)
			}
		}
		exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix())
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := rcon.New(ctx, s, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	manager, err := moderation.New(ctx, s, engine, true, log)
	if err != nil {
		t.Fatal(err)
	}
	notices, err := notify.New(ctx, s, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	notices.Attach(engine, notify.Options{Unread: func(string) string { return "" }})
	h := NewWithWorkers(s, cfg, log, Workers{RCON: engine, Moderation: manager, Notify: notices})
	call := func(role, method, path string, body any, want int) string {
		t.Helper()
		encoded, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(encoded)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-HiveOps-Request", "1")
		if role != "" {
			r.Header.Set("Cookie", "hiveops_session="+role)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %q: status=%d want=%d body=%s", method, path, role, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	type m = map[string]any
	for _, id := range []string{"a", "b"} {
		if err = s.OpenAlert(ctx, id, database.AlertLost, "No answer", now); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/api/alerts", "/api/staff-board", "/api/server-delays", "/api/announcements", "/api/message-settings"} {
		call("", "GET", path, nil, 401)
	}
	// Everything that names a server follows current access.
	if body := call("viewer", "GET", "/api/alerts", nil, 200); !strings.Contains(body, `"server_id":"a"`) || strings.Contains(body, `"server_id":"b"`) {
		t.Fatal(body)
	}
	if body := call("viewer", "GET", "/api/server-delays", nil, 200); !strings.Contains(body, `"a":{"rcon":{"ms":0,"measured_at":0},"log":{"ms":0,"measured_at":0},"last_log_at":1}`) || strings.Contains(body, `"b"`) {
		t.Fatal(body)
	}
	if body := call("viewer", "GET", "/api/staff-board", nil, 200); !strings.Contains(body, `"open_reports":0`) {
		t.Fatal(body)
	}
	call("viewer", "POST", "/api/alerts/dismiss", m{}, 400)
	call("viewer", "POST", "/api/alerts/dismiss", m{"all": true}, 204)
	if body := call("viewer", "GET", "/api/alerts", nil, 200); !strings.Contains(body, `"total":0`) {
		t.Fatal(body)
	}
	if body := call("admin", "GET", "/api/alerts", nil, 200); !strings.Contains(body, `"total":1`) {
		t.Fatal(body)
	}
	// Settings, announcements and Discord belong to owners.
	for _, role := range []string{"admin", "moderator", "viewer"} {
		call(role, "GET", "/api/message-settings", nil, 403)
		call(role, "PUT", "/api/message-settings", m{}, 403)
		call(role, "GET", "/api/announcements", nil, 403)
		call(role, "POST", "/api/announcements", m{}, 403)
		call(role, "POST", "/api/discord-channels", m{}, 403)
		call(role, "POST", "/api/discord-channels/x/test", nil, 403)
		call(role, "DELETE", "/api/discord-channels/x", nil, 403)
	}
	var overview notify.Overview
	if err = json.Unmarshal([]byte(call("owner", "GET", "/api/message-settings", nil, 200)), &overview); err != nil || overview.Settings.Servers[0].Enabled || len(overview.Settings.Timed.Messages) != 0 || !overview.Shadow || !overview.KeyLoaded {
		t.Fatal(overview, err)
	}
	overview.Settings.Timed.Seconds = 5
	call("owner", "PUT", "/api/message-settings", overview.Settings, 400)
	overview.Settings.Timed.Seconds = 120
	call("owner", "PUT", "/api/message-settings", overview.Settings, 204)
	call("owner", "POST", "/api/announcements", m{"title": "Cup", "content": "Friday"}, 400)
	call("owner", "POST", "/api/announcements", m{"all_servers": true, "title": "Cup", "content": "Friday", "active": true}, 204)
	call("owner", "POST", "/api/announcements", m{"server_id": "b", "title": "Hidden", "content": "x", "active": true}, 204)
	body := call("", "GET", "/api/public/announcements", nil, 200)
	if !strings.Contains(body, "Cup") || strings.Contains(body, "Hidden") || strings.Contains(body, "owner") {
		t.Fatal(body)
	}
	var list []database.Announcement
	if err = json.Unmarshal([]byte(call("owner", "GET", "/api/announcements", nil, 200)), &list); err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	call("owner", "PUT", "/api/announcements/"+list[0].ID, m{"all_servers": true, "title": "Cup", "content": "Saturday"}, 204)
	call("owner", "PUT", "/api/announcements/missing", m{"all_servers": true, "title": "Cup", "content": "Saturday"}, 404)
	call("owner", "DELETE", "/api/announcements/"+list[0].ID, nil, 204)
	call("owner", "DELETE", "/api/announcements/"+list[0].ID, nil, 404)
	secret := strings.Repeat("sEcret_", 10)
	call("owner", "POST", "/api/discord-channels", m{"all_servers": true, "name": "x", "topics": []string{"servers"}, "webhook": "https://example.test/" + secret}, 400)
	call("owner", "POST", "/api/discord-channels", m{"all_servers": true, "name": "x", "topics": []string{"servers"}, "webhook": "https://discord.com/api/webhooks/123456789/" + secret}, 204)
	if body = call("owner", "GET", "/api/message-settings", nil, 200); strings.Contains(body, secret) || !strings.Contains(body, `"topics":["servers"]`) {
		t.Fatal(body)
	}
	if body = call("owner", "GET", "/api/audit-log", nil, 200); strings.Contains(body, secret) {
		t.Fatal("webhook in the audit log")
	}
	if err = json.Unmarshal([]byte(call("owner", "GET", "/api/message-settings", nil, 200)), &overview); err != nil {
		t.Fatal(err)
	}
	call("owner", "DELETE", "/api/discord-channels/"+overview.Channels[0].ID, nil, 204)
}
