package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/gamescript"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestGameScriptEndpointsEnforceAccess(t *testing.T) {
	ctx, maps := context.Background(), t.TempDir()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true, SessionTTL: time.Hour, MapAssetsDir: maps}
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
		if err = s.AddDetection(ctx, database.Detection{ServerID: id, PlayerID: "p", Name: "Found on " + id, Check: "bone", Verdict: "flag", Evidence: json.RawMessage(`[]`), State: "recorded", CreatedAt: int64(i)}); err != nil {
			t.Fatal(err)
		}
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
	script, err := gamescript.New(ctx, s, true, log)
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithWorkers(s, cfg, log, Workers{Script: script})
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
	for _, path := range []string{"/api/detections", "/api/script-settings", "/api/radar", "/api/radar/maps/mp_rust", "/api/servers/a/radar"} {
		call("", "GET", path, nil, 401)
		call("viewer", "GET", path, nil, 403)
	}
	for _, role := range []string{"admin", "moderator"} {
		call(role, "GET", "/api/script-settings", nil, 403)
		call(role, "PUT", "/api/script-settings", map[string]any{}, 403)
		if body := call(role, "GET", "/api/detections", nil, 200); !strings.Contains(body, "Found on a") || strings.Contains(body, "Found on b") {
			t.Fatal(body)
		}
		call(role, "GET", "/api/detections?server_id=b", nil, 403)
		call(role, "GET", "/api/servers/b/radar", nil, 403)
	}
	settings := func(action string) map[string]any {
		return map[string]any{"action": action, "checks": map[string]bool{"bone": true}, "servers": []map[string]any{{"server_id": "a", "enabled": true}, {"server_id": "b", "enabled": true}}}
	}
	call("owner", "PUT", "/api/script-settings", settings("kick"), 400)
	call("owner", "PUT", "/api/script-settings", settings("flag"), 204)
	if body := call("owner", "GET", "/api/script-settings", nil, 200); !strings.Contains(body, `"action":"flag"`) || !strings.Contains(body, `"shadow_mode":true`) {
		t.Fatal(body)
	}
	if body := call("moderator", "GET", "/api/radar", nil, 200); strings.TrimSpace(body) != `["a"]` {
		t.Fatal(body)
	}
	if body := call("moderator", "GET", "/api/servers/a/radar", nil, 200); !strings.Contains(body, "Shadow mode") {
		t.Fatal(body)
	}
	// Overhead pictures come only from the owner's own folder.
	call("moderator", "GET", "/api/radar/maps/mp_rust", nil, 404)
	if err = os.WriteFile(filepath.Join(maps, "compass_map_mp_rust@2x.jpg"), []byte("\xff\xd8\xff\xe0picture"), 0600); err != nil {
		t.Fatal(err)
	}
	if body := call("moderator", "GET", "/api/radar/maps/mp_rust", nil, 200); !strings.Contains(body, "picture") {
		t.Fatal(body)
	}
	call("moderator", "GET", "/api/radar/maps/..%2fmp_rust", nil, 404)
}
