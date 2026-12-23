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

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestChatEndpointsEnforceAccess(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), PublicWeb: true, SessionTTL: time.Hour}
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
	for _, role := range []string{"owner", "admin", "moderator", "viewer"} {
		exec(`INSERT INTO users VALUES (?,?,'unused',?,1)`, role, role, role)
		exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix())
	}
	player := identity.ID("iw4x", "abc12345")
	for i, id := range []string{"a", "b"} {
		exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, id, "Server "+id, 28960+i)
		if _, err = s.Source(ctx, "source-"+id, id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO events(id,server_id,source_id,position,kind,payload,ingested_at) VALUES (?,?,?,0,'PlayerConnected','{}',1)`, "event-"+id, id, "source-"+id)
		exec(`INSERT INTO player_observations VALUES (?,?,?,'iw4x','abc12345',?,1,?)`, "event-"+id, player, id, "Alice on "+id, i)
		if _, err = s.AddReport(ctx, database.Report{ServerID: id, ReporterID: "r", ReporterName: "Bob", TargetID: player, TargetName: "Alice", Reason: "Report on " + id}, 0, 1); err != nil {
			t.Fatal(err)
		}
		if _, err = s.ClaimChatCommand(ctx, database.ChatCommand{EventID: "command-" + id, ServerID: id, PlayerID: player, Name: "Alice", Command: "say", Arguments: "Said on " + id, State: "done", CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
		if err = s.AuditChat(ctx, player, "fastrestart", id); err != nil {
			t.Fatal(err)
		}
	}
	for role, grant := range map[string]database.ServerAccess{"admin": {ServerID: "a"}, "moderator": {ServerID: "a", Moderate: true}, "viewer": {ServerID: "a"}} {
		if err = s.ReplaceServerAccess(ctx, "owner", role, []database.ServerAccess{grant}); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix())
	}
	service, err := chat.New(ctx, s, false, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithWorkers(s, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Workers{Chat: service})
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
	for _, path := range []string{"/api/reports", "/api/chat-commands", "/api/chat-commands/history", "/api/chat-settings", "/api/ranks"} {
		call("", "GET", path, nil, 401)
	}
	// Reports, history and audit names never cross a server grant.
	for _, path := range []string{"/api/reports", "/api/chat-commands/history"} {
		if body := call("viewer", "GET", path, nil, 200); !strings.Contains(body, "on a") || strings.Contains(body, "on b") || !strings.Contains(body, `"total":1`) {
			t.Fatal(path, body)
		}
		call("viewer", "GET", path+"?server_id=b", nil, 403)
	}
	if body := call("admin", "GET", "/api/audit-log", nil, 200); !strings.Contains(body, "Alice on a (in game)") || strings.Contains(body, "Alice on b") {
		t.Fatal(body)
	}
	reports, err := s.Reports(ctx, database.User{ID: "owner", Role: "owner"}, "", true, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range reports.Items {
		path := "/api/reports/" + v.ID + "/clear"
		if v.ServerID == "b" {
			call("moderator", "POST", path, nil, 404)
			continue
		}
		call("viewer", "POST", path, nil, 403)
		call("moderator", "POST", path, nil, 204)
		call("moderator", "POST", path, nil, 409)
	}
	// Settings, ranks and links belong to owners.
	call("admin", "GET", "/api/chat-settings", nil, 403)
	call("admin", "GET", "/api/ranks", nil, 403)
	call("admin", "PUT", "/api/ranks", database.RankRequest{PlayerID: player, AllServers: true, Rank: 6}, 403)
	call("admin", "PUT", "/api/staff/admin/player", map[string]string{"player_id": player}, 403)
	call("moderator", "POST", "/api/account/game-code", nil, 409)
	call("owner", "PUT", "/api/ranks", database.RankRequest{PlayerID: player, AllServers: true, Rank: 1}, 400)
	call("owner", "PUT", "/api/ranks", database.RankRequest{PlayerID: player, ServerID: "nope", Rank: 3}, 404)
	call("owner", "PUT", "/api/ranks", database.RankRequest{PlayerID: player, ServerID: "a", Rank: 3}, 204)
	call("owner", "PUT", "/api/staff/moderator/player", map[string]string{"player_id": player}, 204)
	call("owner", "PUT", "/api/staff/viewer/player", map[string]string{"player_id": player}, 400)
	if body := call("moderator", "POST", "/api/account/game-code", nil, 200); !strings.Contains(body, `"command":"!login"`) {
		t.Fatal(body)
	}
	if body := call("owner", "GET", "/api/ranks", nil, 200); !strings.Contains(body, `"rank_name":"Moderator"`) || !strings.Contains(body, `"username":"moderator"`) {
		t.Fatal(body)
	}
	var document struct {
		Settings chat.Document `json:"settings"`
	}
	if err = json.Unmarshal([]byte(call("owner", "GET", "/api/chat-settings", nil, 200)), &document); err != nil || len(document.Settings.Servers) != 2 || document.Settings.Servers[0].Enabled {
		t.Fatal("commands are not off by default", document, err)
	}
	if body := call("", "GET", "/api/public/commands", nil, 200); strings.Contains(body, "whoami") {
		t.Fatal("commands advertised while off", body)
	}
	document.Settings.Prefix = "abc"
	call("owner", "PUT", "/api/chat-settings", document.Settings, 400)
	document.Settings.Prefix, document.Settings.Servers[0].Enabled = ".", true
	call("owner", "PUT", "/api/chat-settings", document.Settings, 204)
	if body := call("viewer", "GET", "/api/chat-commands", nil, 200); !strings.Contains(body, `"prefix":"."`) || !strings.Contains(body, `"servers":["a"]`) {
		t.Fatal(body)
	}
	exec(`UPDATE server_publication SET published=1`)
	// A code sign-in needs the setting and a real code, and shares the login limit.
	for i := range 11 {
		want := 401
		if i == 10 {
			want = 429
		}
		call("", "POST", "/api/auth/game-code", map[string]string{"username": "moderator", "code": "AAAAAAAA"}, want)
	}
	call("", "POST", "/api/auth/login", map[string]string{"username": "moderator", "password": "x"}, 429)
}
