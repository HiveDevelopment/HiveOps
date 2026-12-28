package httpapi

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/gamescript"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestLiveMatchAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true, PublicWeb: true, SessionTTL: time.Hour, CredentialKey: make([]byte, 32), RCONInterval: time.Millisecond, RCONTimeout: 200 * time.Millisecond}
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
	for _, role := range []string{"owner", "moderator", "viewer"} {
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
	engine, err := rcon.New(ctx, s, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	manager, err := moderation.New(ctx, s, engine, true, log)
	if err != nil {
		t.Fatal(err)
	}
	script.Attach(engine, manager, func(string) bool { return true })
	folder := t.TempDir()
	script.FollowLive([]config.LogSource{{ServerID: "a", Path: filepath.Join(folder, "stats.log"), Stats: true}})
	h := NewWithWorkers(s, cfg, log, Workers{Script: script})
	call := func(role, method, path string, body any, want int) string {
		t.Helper()
		encoded, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(encoded))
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
	publish := func(published, roster bool) {
		call("owner", "PUT", "/api/servers/a/publication", map[string]bool{"published": published, "chat": false, "roster": roster, "profiles": true, "join": false}, 200)
	}
	settings := func(public bool) {
		call("owner", "PUT", "/api/script-settings", map[string]any{"action": "record", "checks": map[string]bool{"bone": true}, "live": map[string]any{"a": map[string]any{"public": public, "delay": 60}}, "servers": []map[string]any{{"server_id": "a", "enabled": true}, {"server_id": "b"}}}, 204)
	}

	// Everybody needs all three: a published server, its players and the live match.
	const public = "/api/public/servers/a/live"
	for _, v := range [][3]bool{{false, true, true}, {true, false, true}, {true, true, false}, {true, true, true}} {
		publish(v[0], v[1])
		settings(v[2])
		all := v == [3]bool{true, true, true}
		want := map[bool]int{true: 200, false: 404}[all]
		call("", "GET", public, nil, want)
		if listed := strings.Contains(call("", "GET", "/api/public/servers", nil, 200), `"live":true`); listed != all {
			t.Fatal(v, listed)
		}
		if body := call("", "GET", "/api/public/servers/a", nil, map[bool]int{true: 200, false: 404}[v[0]]); strings.Contains(body, `"live":true`) != all || strings.Contains(body, "127.0.0.1") {
			t.Fatal(v, body)
		}
	}
	call("", "GET", "/api/public/servers/b/live", nil, 404)
	call("", "GET", "/api/public/servers/unknown/live", nil, 404)
	call("", "GET", public+"?after=x", nil, 400)

	call("", "GET", "/api/servers/a/live", nil, 401)
	call("viewer", "GET", "/api/servers/a/live", nil, 403)
	call("moderator", "GET", "/api/servers/b/live", nil, 403)

	// Staff see a match at once, and visitors are told to wait.
	done := make(chan struct{})
	go func() { defer close(done); script.Run(ctx) }()
	defer func() { cancel(); <-done }()
	seen := false
	for number := 1; number < 60 && !seen; number++ {
		n := strconv.Itoa(number)
		text := "L;1;" + n + ";l1;mp_rust;war;1\nT;1000;0;0;-1\nP;0;abc12345;allies;0;0;0;none;Alice\nS;1000/0,1,2,3,4,5,0\nE;" + n + "\n"
		if err = os.WriteFile(filepath.Join(folder, "live_28960_"+strconv.Itoa(number%8)+".txt"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
		seen = strings.Contains(call("moderator", "GET", "/api/servers/a/live", nil, 200), "Alice")
	}
	if !seen {
		t.Fatal("staff never saw the match")
	}
	if body := call("", "GET", public, nil, 200); strings.Contains(body, "Alice") || strings.Contains(body, "mp_rust") || !strings.Contains(body, `"state":"waiting"`) || !strings.Contains(body, `"delay":60`) || !strings.Contains(body, "Server a") {
		t.Fatal(body)
	}

	// Drawings come only from their own folder.
	drawings := filepath.Join(cfg.DataDir, "map-drawings")
	if err = os.MkdirAll(drawings, 0700); err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	w.Write([]byte("HIVEMAP2"))
	w.Close()
	if err = os.WriteFile(filepath.Join(drawings, "mp_rust.hivemap"), packed.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if body := call("", "GET", "/api/public/map-drawings/mp_rust", nil, 200); body != packed.String() {
		t.Fatal("wrong drawing")
	}
	call("moderator", "GET", "/api/map-drawings/mp_rust", nil, 200)
	call("", "GET", "/api/map-drawings/mp_rust", nil, 401)
	call("", "GET", "/api/public/live-figures", nil, 404)
	if err = os.WriteFile(filepath.Join(drawings, "figures.hivefigures"), packed.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if body := call("", "GET", "/api/public/live-figures", nil, 200); body != packed.String() {
		t.Fatal("wrong figures")
	}
	call("moderator", "GET", "/api/live-figures", nil, 200)
	call("", "GET", "/api/live-figures", nil, 401)
	for _, name := range []string{"mp_dome", "..%2fhiveops", "mp_rust.hivemap", "figures", "figures.hivefigures"} {
		call("", "GET", "/api/public/map-drawings/"+name, nil, 404)
	}
}
