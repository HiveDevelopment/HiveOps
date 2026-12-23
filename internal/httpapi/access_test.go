package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestPerServerAuthorizationAndRevocation(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true, PublicWeb: true, SessionTTL: time.Hour, LogSources: []config.LogSource{{ServerID: "a", Path: "unused-a"}, {ServerID: "b", Path: "unused-b"}}}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, role := range []string{"owner", "admin", "viewer", "moderator"} {
		if _, err := s.DB.Exec(`INSERT INTO users VALUES (?,?,?, ?,1)`, role, role, "unused", role); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"a", "b"} {
		if _, err := s.DB.Exec(`INSERT INTO game_servers VALUES (?,?,?,?,'iw4x',1)`, id, "Server "+id, "127.0.0.1", 28960+i); err != nil {
			t.Fatal(err)
		}
		cp, err := s.Source(ctx, "source-"+id, id)
		if err != nil {
			t.Fatal(err)
		}
		next := cp
		next.Position = 1
		next.Anchor = "anchor"
		if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: "event-" + id, ServerID: id, SourceID: cp.SourceID, Kind: "Unparsed", Payload: `{"fields":{"private":"secret-` + id + `"}}`, IngestedAt: int64(i + 1)}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO audit_log VALUES (?,?,?,?,1)`, "audit-"+id, "owner", "server.update", id); err != nil {
			t.Fatal(err)
		}
	}
	// A large volume on an unassigned server must not starve authorized activity
	// by being filtered only after the global latest-100 limit.
	cp, err := s.Source(ctx, "source-b", "b")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 200
	next.Anchor = "next"
	noise := make([]database.Event, 105)
	for i := range noise {
		noise[i] = database.Event{ID: fmt.Sprint("noise-", i), ServerID: "b", SourceID: cp.SourceID, Position: int64(i + 1), Kind: "Unparsed", Payload: `{"fields":{"private":"secret-b"}}`, IngestedAt: int64(i + 3)}
	}
	if err := s.AppendEvents(ctx, cp, next, noise); err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	mint := func(role string) {
		t.Helper()
		token := security.Token()
		tokens[role] = token
		if _, err := s.DB.Exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(token), role, time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"owner", "admin", "viewer", "moderator"} {
		mint(role)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tailers := ingestion.NewSupervisor(s, cfg.LogSources, log)
	h := NewWithWorkers(s, cfg, log, Workers{Tailers: tailers})
	request := func(role, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-HiveOps-Request", "1")
		if role != "" {
			r.Header.Set("Cookie", "hiveops_session="+tokens[role])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %s: want %d got %d %s", method, path, role, want, w.Code, w.Body.String())
		}
		return w
	}
	if w := request("admin", "GET", "/api/servers", "", 200); w.Body.String() != "[]\n" {
		t.Fatal("default server access not denied")
	}
	request("admin", "POST", "/api/servers", `{}`, 403)
	request("admin", "PUT", "/api/staff/viewer/servers", `{"servers":[]}`, 403)
	request("owner", "PUT", "/api/staff/owner/servers", `{"servers":[]}`, 400)
	request("owner", "PUT", "/api/staff/viewer/servers", `{"servers":[{"server_id":"a","rcon_read":true}]}`, 400)
	request("owner", "PUT", "/api/staff/admin/servers", `{"servers":[{"server_id":"missing"}]}`, 400)
	request("owner", "PUT", "/api/staff/admin/servers", `{"servers":[{"server_id":"a"},{"server_id":"a"}]}`, 400)
	request("owner", "PUT", "/api/staff/admin/servers", `{"servers":[{"server_id":"a","rcon_execute":true}]}`, 400)
	request("owner", "PUT", "/api/staff/admin/servers", `{"servers":[{"server_id":"a","manage":true,"rcon_read":true}]}`, 204)
	request("admin", "GET", "/api/servers", "", 401)
	mint("admin")
	for _, path := range []string{"/api/servers", "/api/activity", "/api/log-sources", "/api/audit-log"} {
		w := request("admin", "GET", path, "", 200)
		if strings.Contains(w.Body.String(), "secret-b") || strings.Contains(w.Body.String(), `"b"`) || strings.Contains(w.Body.String(), "Server b") {
			t.Fatal("unassigned server leaked", path, w.Body.String())
		}
	}
	if w := request("admin", "GET", "/api/activity", "", 200); !strings.Contains(w.Body.String(), "secret-a") {
		t.Fatal("authorized activity starved by unassigned server")
	}
	request("admin", "GET", "/api/servers/a/events", "", 200)
	for _, test := range []struct{ method, path string }{
		{"GET", "/api/servers/b/events"}, {"PUT", "/api/servers/b"}, {"DELETE", "/api/servers/b"},
		{"GET", "/api/servers/b/rcon"}, {"PUT", "/api/servers/a/rcon"}, {"DELETE", "/api/servers/a/rcon"},
		{"GET", "/api/servers/b/rcon/commands"}, {"GET", "/api/servers/b/rcon/commands/command"},
		{"POST", "/api/servers/a/rcon/commands"}, {"DELETE", "/api/servers/a/rcon/commands/command"},
	} {
		request("admin", test.method, test.path, `{}`, 403)
	}
	request("admin", "GET", "/api/servers/a/rcon", "", 503)
	request("admin", "GET", "/api/players", "", 200)
	var overview map[string]any
	json.Unmarshal(request("admin", "GET", "/api/overview", "", 200).Body.Bytes(), &overview)
	if overview["pending"] != float64(1) || overview["players"] != float64(0) {
		t.Fatal("global counts exposed", overview)
	}
	var diagnostic map[string]any
	json.Unmarshal(request("admin", "GET", "/api/diagnostics", "", 200).Body.Bytes(), &diagnostic)
	if diagnostic["live_log_sources"] != float64(1) || diagnostic["shadow_mode"] != true {
		t.Fatal("diagnostic scope/default", diagnostic)
	}
	request("owner", "PUT", "/api/staff/viewer/servers", `{"servers":[{"server_id":"a"}]}`, 204)
	mint("viewer")
	request("viewer", "GET", "/api/servers/a/events", "", 200)
	request("viewer", "PUT", "/api/servers/a", `{}`, 403)
	request("owner", "PUT", "/api/staff/admin/servers", `{"servers":[]}`, 204)
	request("admin", "GET", "/api/activity", "", 401)
	mint("admin")
	if w := request("admin", "GET", "/api/activity", "", 200); w.Body.String() != "[]\n" {
		t.Fatal("revoked feed visible")
	}
	request("admin", "GET", "/api/servers/a/events", "", 403)
	// Community publication has its own policy; staff grants do not publish it.
	request("owner", "PUT", "/api/servers/b/publication", `{"published":true,"chat":true,"roster":true,"profiles":true,"join":true}`, 200)
	w := request("", "GET", "/api/public/servers", "", 200)
	if !strings.Contains(w.Body.String(), "Server b") {
		t.Fatal("public policy accidentally changed")
	}
}
