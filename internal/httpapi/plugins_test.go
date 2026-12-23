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
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestPluginEndpointsAndHelpEnforceAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), SessionTTL: time.Hour, PublicWeb: true}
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
	for i, id := range []string{"a", "b"} {
		exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, id, "Server "+id, 28960+i)
	}
	for _, role := range []string{"owner", "admin", "viewer"} {
		exec(`INSERT INTO users VALUES (?,?,'unused',?,1)`, role, role, role)
	}
	for role, server := range map[string]string{"admin": "a", "viewer": "b"} {
		if err = s.ReplaceServerAccess(ctx, "owner", role, []database.ServerAccess{{ServerID: server}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []string{"owner", "admin", "viewer"} {
		exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix())
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	commands, err := chat.New(ctx, s, false, log)
	if err != nil {
		t.Fatal(err)
	}
	document, err := commands.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range document.Servers {
		document.Servers[i].Enabled = true
	}
	if err = commands.Save(ctx, "owner", document); err != nil {
		t.Fatal(err)
	}
	plugins, err := plugin.New(ctx, s, false, log, commands.Reserved)
	if err != nil {
		t.Fatal(err)
	}
	commands.Extras(plugins)
	done := make(chan struct{})
	go func() { plugins.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	h := NewWithWorkers(s, cfg, log, Workers{Chat: commands, Plugins: plugins})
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
	change := func(name string) map[string]any {
		return map[string]any{"servers": []string{"a"}, "settings": map[string]any{"commands": []map[string]string{{"name": name, "answer": "Only for a", "rank": "0"}}}}
	}
	for role, want := range map[string]int{"": 401, "viewer": 403, "admin": 403} {
		call(role, "GET", "/api/plugins", nil, want)
		call(role, "PUT", "/api/plugins/text-commands", change("discord"), want)
	}
	call("owner", "PUT", "/api/plugins/text-commands", change("kick"), 400)
	call("owner", "PUT", "/api/plugins/nothing", change("discord"), 404)
	call("owner", "PUT", "/api/plugins/text-commands", change("discord"), 204)
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(call("owner", "GET", "/api/plugins", nil, 200), `"running":true`); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the plugin does not run")
		}
	}
	for role, want := range map[string]bool{"owner": true, "admin": true, "viewer": false} {
		if body := call(role, "GET", "/api/chat-commands", nil, 200); strings.Contains(body, "Only for a") != want || !want && strings.Contains(body, "Server a") {
			t.Fatal(role, body)
		}
	}
	if body := call("", "GET", "/api/public/commands", nil, 200); strings.Contains(body, "Only for a") {
		t.Fatal("an unpublished server's command is public")
	}
	exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES ('b',1,0,0,0,0)`)
	if body := call("", "GET", "/api/public/commands", nil, 200); !strings.Contains(body, "Server b") || strings.Contains(body, "Only for a") {
		t.Fatal(body)
	}
	exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES ('a',1,0,0,0,0)`)
	if body := call("", "GET", "/api/public/commands", nil, 200); !strings.Contains(body, "Only for a") {
		t.Fatal(body)
	}
}
