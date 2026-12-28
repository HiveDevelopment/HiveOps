package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/plugin/plugintest"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

func TestMain(m *testing.M) { plugintest.Main(m) }

func TestPluginPagesFollowServersAndAccess(t *testing.T) {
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
	for _, role := range []string{"owner", "admin", "viewer"} { // a change of access signs people out
		exec(`INSERT INTO sessions VALUES (?,?,?)`, security.HashToken(role), role, time.Now().Add(time.Hour).Unix())
	}
	exec(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES ('b',1,0,0,1,0)`)
	plugintest.Write(t, cfg.DataDir, nil)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	plugins, err := plugin.New(ctx, s, cfg, log, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { plugins.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	h := NewWithWorkers(s, cfg, log, Workers{Plugins: plugins})
	get := func(role, path string, want int, part string) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if role != "" {
			r.Header.Set("Cookie", "hiveops_session="+role)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || !strings.Contains(w.Body.String(), part) {
			t.Fatalf("%s as %q: status=%d want=%d body=%s", path, role, w.Code, want, w.Body.String())
		}
	}
	save := func(settings string, servers ...string) {
		t.Helper()
		if err := plugins.Save(ctx, "owner", plugintest.ID, plugin.Change{Settings: []byte(settings), Servers: servers}); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(20 * time.Second); len(servers) > 0; time.Sleep(time.Millisecond) {
			v, err := plugins.Overview(ctx)
			if err != nil || time.Now().After(deadline) {
				t.Fatal("the plugin does not run", err)
			}
			if v.Plugins[1].Running {
				break
			}
		}
	}
	file := func(name string) string {
		return `"` + name + `":{"id":"sample","name":"Sample","files":"/plugin-files/sample/`
	}
	get("owner", "/api/plugins", 200, `"sha256":"`)
	get("admin", "/api/plugins", 403, "")
	post := func(role, body string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/plugin-files", strings.NewReader(body))
		r.Header.Set("Cookie", "hiveops_session="+role)
		r.Header.Set("X-HiveOps-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal("approve as ", role, w.Code, w.Body.String())
		}
	}
	v, err := plugins.Overview(ctx)
	if err != nil || len(v.Files) != 1 {
		t.Fatal(v, err)
	}
	approval := `{"sha256":"` + v.Files[0].SHA256 + `"}`
	post("admin", approval, 403)
	post("owner", `{"sha256":"x"}`, 400)
	post("owner", approval, 204)
	get("owner", "/api/plugin-pages", 200, `{}`)
	get("owner", "/api/plugin-data/sample/servers", 404, "")
	save(`{}`, "a")
	get("owner", "/api/plugin-pages", 200, file("leaderboard"))
	get("admin", "/api/plugin-pages", 200, file("player-stats"))
	get("viewer", "/api/plugin-pages", 200, `{}`)
	get("", "/api/plugin-pages", 401, "")
	get("", "/api/public", 200, `"pages":{}`)
	get("admin", "/api/plugin-data/sample/servers", 200, `"servers":[{"id":"a","name":"Server a"}]`)
	get("viewer", "/api/plugin-data/sample/servers", 404, "")
	get("", "/api/plugin-data/sample/servers", 401, "")
	get("", "/api/public/plugin-data/sample/servers", 404, "")
	get("admin", "/api/plugin-data/sample/servers?bad=1", 400, "that is not right")
	get("admin", "/api/plugin-data/text-commands/servers", 404, "")
	save(`{"board":false}`, "a", "b")
	get("owner", "/api/plugin-pages", 200, `{`+file("player-stats"))
	get("", "/api/public", 200, `"pages":{`+file("player-stats"))
	get("", "/api/public/plugin-data/sample/servers", 200, `"public":true,"servers":[{"id":"b","name":"Server b"}],"settings":false`)
	get("", "/leaderboard/match/1", 200, `og:title" content="Leaderboard"`)
	get("", plugins.Pages([]database.StatServer{{ID: "a"}})[plugin.PagePlayerStats].Files+"plugin.js", 200, "sample")
	get("", "/plugin-files/sample/0000000000000000/plugin.js", 404, "")
	save(`{}`, "a", "b")
	get("", "/leaderboard/match/1", 200, `<title>Match &lt;1&gt; · HiveOps</title>`)
	get("", "/leaderboard/match/1", 200, `og:description" content="Server b"`)
	get("", "/leaderboard/match/1", 200, `/preview.jpg?page=%2Fleaderboard%2Fmatch%2F1&amp;v=`)
	get("", "/preview.jpg?page=/leaderboard/match/1", 200, "\xff\xd8")
	save(`{}`)
	get("owner", "/api/plugin-pages", 200, `{}`)
	get("", "/api/public", 200, `"pages":{}`)
}
