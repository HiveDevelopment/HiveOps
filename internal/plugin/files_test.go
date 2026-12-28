package plugin_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
	"github.com/HiveSoftware/HiveOps/internal/plugin/plugintest"
)

func TestMain(m *testing.M) { plugintest.Main(m) }

type syncBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func schema() string { return strconv.Itoa(database.CurrentSchemaVersion) }

func prepared(t *testing.T) (config.Config, *database.Store) {
	t.Helper()
	c := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: true}
	s, err := database.Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	for _, query := range []string{`INSERT INTO users VALUES ('owner','owner','x','owner',1)`, `INSERT INTO users VALUES ('admin','admin','x','admin',1)`, `INSERT INTO game_servers VALUES ('a','Server a','127.0.0.1',28960,'iw4x',1)`} {
		if _, err = s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	return c, s
}

func running(t *testing.T, c config.Config, s *database.Store, log *slog.Logger) (*plugin.Service, func()) {
	t.Helper()
	v, err := plugin.New(context.Background(), s, c, log, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { v.Run(ctx); close(done) }()
	return v, func() { cancel(); <-done }
}

func state(t *testing.T, s *plugin.Service) (plugin.Overview, plugin.State) {
	t.Helper()
	v, err := s.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range v.Plugins {
		if p.ID == plugintest.ID {
			return v, p
		}
	}
	return v, plugin.State{}
}

func until(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !condition(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("waited too long: ", what)
		}
	}
}

func TestPluginFileFromTheFolderToItsEnd(t *testing.T) {
	c, db := prepared(t)
	file := plugintest.Write(t, c.DataDir, nil)
	log := &syncBuffer{}
	s, stop := running(t, c, db, slog.New(slog.NewTextHandler(log, nil)))
	defer func() { stop() }()
	ctx := context.Background()

	// Nothing runs before an owner approved exactly this file.
	v, p := state(t, s)
	if p.ID != "" || len(v.Files) != 1 || v.Files[0].Name != "Sample" || v.Files[0].Problem != "" || v.Files[0].Update || len(v.Files[0].SHA256) != 64 {
		t.Fatalf("%+v", v)
	}
	hash := v.Files[0].SHA256
	if err := s.Approve(ctx, "admin", hash); !errors.Is(err, database.ErrAccessDenied) {
		t.Fatal("an admin approved a plugin", err)
	}
	if err := s.Approve(ctx, "owner", strings.Repeat("0", 64)); err == nil {
		t.Fatal("an unknown file was approved")
	}
	if err := s.Approve(ctx, "owner", hash); err != nil {
		t.Fatal(err)
	}
	if v, p = state(t, s); p.Running || !p.File || p.Problem != "" || len(v.Files) != 0 {
		t.Fatalf("an approved plugin is not simply off: %+v", v)
	}
	save := func(settings string, servers ...string) error {
		return s.Save(ctx, "owner", plugintest.ID, plugin.Change{Settings: []byte(settings), Servers: servers})
	}
	if err := save(`{"mode":"refused"}`, "a"); err == nil || err.Error() != "this mode is refused" || !errors.Is(err, plugin.ErrSettings) {
		t.Fatal("refused settings", err)
	}
	if err := save(`{}`, "a"); err != nil {
		t.Fatal(err)
	}
	until(t, "its log", func() bool { return strings.Contains(log.String(), "the sample runs") })

	// Pages, commands and log lines.
	servers := []database.StatServer{{ID: "a", Name: "Server a"}, {ID: "b", Name: "Server b"}}
	page := s.Pages(servers)[plugin.PageLeaderboard]
	if page.ID != plugintest.ID || page.Name != "Sample" || !strings.HasPrefix(page.Files, "/plugin-files/sample/") {
		t.Fatal(page)
	}
	version := strings.Split(page.Files, "/")[3]
	if data, kind, ok := s.WebFile(plugintest.ID, version, "plugin.js"); !ok || !strings.Contains(string(data), "sample") || !strings.HasPrefix(kind, "text/javascript") {
		t.Fatal("the script of its pages")
	}
	for _, name := range []string{"plugin.exe", "../plugin.json", ""} {
		if _, _, ok := s.WebFile(plugintest.ID, version, name); ok {
			t.Fatal("served", name)
		}
	}
	ask := func(path string, r plugin.Request) string {
		r.Path, r.Servers = path, servers
		v, err := s.Data(ctx, plugintest.ID, r)
		if err != nil {
			return err.Error()
		}
		return string(v.(json.RawMessage))
	}
	if got := ask("servers", plugin.Request{May: func(p string) bool { return p == "plugins.configure" }}); got != `{"public":false,"servers":[{"id":"a","name":"Server a"}],"settings":true}` {
		t.Fatal(got)
	}
	var problem plugin.PageError
	if _, err := s.Data(ctx, plugintest.ID, plugin.Request{Path: "servers", Query: map[string][]string{"bad": {"1"}}, Servers: servers}); !errors.As(err, &problem) || problem.Status != 400 {
		t.Fatal(err)
	}
	if _, err := s.Change(ctx, plugintest.ID, plugin.Request{Servers: servers, May: func(string) bool { return false }}, []byte(`1`)); !errors.As(err, &problem) || problem.Status != 403 {
		t.Fatal(err)
	}
	s.Live(ingestion.Line{ServerID: "a", Kind: "chat", Message: "hello"})
	if got := ask("line", plugin.Request{}); got != `"a hello"` {
		t.Fatal(got)
	}
	said := ""
	run := func(arguments string) error {
		return s.Commands("a")[0].Run(ctx, chat.Caller{ServerID: "a", Name: "Ember", Arguments: arguments,
			Tell: func(lines ...string) error { said = strings.Join(lines, ", "); return nil },
			Find: func(term string) (string, string, error) {
				if term == "nobody" {
					return "", "", chat.Refuse("nobody has that name")
				}
				return "1", strings.ToUpper(term), nil
			}})
	}
	if err := run("fox"); err != nil || said != "found FOX, by Ember" {
		t.Fatal(said, err)
	}
	if err := run("nobody"); !chat.Refused(err) || err.Error() != "nobody has that name" {
		t.Fatal(err)
	}

	// A mistake is only a failed page, and a crash only turns the plugin off.
	ask("panic", plugin.Request{})
	if _, p = state(t, s); !p.Running {
		t.Fatal("a failed page stopped the plugin")
	}
	ask("crash", plugin.Request{})
	until(t, "the crash", func() bool { _, p := state(t, s); return p.Problem != "" && !p.Running })
	if strings.Contains(log.String(), "private text") {
		t.Fatal("the log has private text")
	}
	if err := save(`{"board":false}`, "a"); err != nil {
		t.Fatal(err)
	}
	if v := s.Pages(servers); len(v) != 1 || v[plugin.PagePlayerStats].ID != plugintest.ID {
		t.Fatal(v)
	}

	// It is still there after a restart, but not when the file changed.
	stop()
	s, stop = running(t, c, db, slog.New(slog.NewTextHandler(log, nil)))
	until(t, "the restart", func() bool { _, p := state(t, s); return p.Running })
	stop()
	plugintest.Write(t, c.DataDir, func(d *plugin.Definition) { d.Version = "1.3" })
	s, stop = running(t, c, db, slog.New(slog.NewTextHandler(log, nil)))
	if v, p = state(t, s); p.ID != "" || len(v.Files) != 1 || !v.Files[0].Update || v.Files[0].Version != "1.3" {
		t.Fatalf("a changed file: %+v", v)
	}
	if err := s.Approve(ctx, "owner", v.Files[0].SHA256); err != nil {
		t.Fatal(err)
	}
	until(t, "the update", func() bool { _, p := state(t, s); return p.Running && p.Version == "1.3" })

	// The command line has its own program.
	out := &bytes.Buffer{}
	if err := plugin.Command(ctx, db, c, slog.New(slog.NewTextHandler(log, nil)), plugintest.ID, []string{"a", "b"}, out); err != nil || out.String() != "said a+b\n" {
		t.Fatal(out.String(), err)
	}

	if err := s.Remove(ctx, "admin", plugintest.ID); !errors.Is(err, database.ErrAccessDenied) {
		t.Fatal("an admin removed a plugin", err)
	}
	if err := s.Remove(ctx, "owner", plugintest.ID); err != nil {
		t.Fatal(err)
	}
	if v, p = state(t, s); p.ID != "" || len(v.Files) != 0 {
		t.Fatalf("after removing: %+v", v)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("the file is still there")
	}
	if _, err := db.DB.Exec(`SELECT * FROM sample_notes`); err != nil {
		t.Fatal("the plugin's own table is gone")
	}
}

func TestUnusablePluginFilesAreExplained(t *testing.T) {
	c, db := prepared(t)
	folder := filepath.Join(c.DataDir, "plugins")
	name := plugintest.Write(t, c.DataDir, func(d *plugin.Definition) { d.ID = "text-commands" })
	if err := os.Rename(name, filepath.Join(folder, "taken.zip")); err != nil {
		t.Fatal(err)
	}
	pack := func(name string, parts map[string]string) {
		f, err := os.Create(filepath.Join(folder, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		z := zip.NewWriter(f)
		for part, text := range parts {
			w, err := z.Create(part)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(text))
		}
		z.Close()
	}
	pack("other.zip", map[string]string{"plugin.json": `{"id":"other","name":"Other","api":1,"schema":3,"hiveops":"0.1.0"}`})
	pack("system.zip", map[string]string{"plugin.json": `{"id":"system","name":"System","api":2,"schema":` + schema() + `,"programs":{"plan9/arm":"bin/x"}}`})
	pack("path.zip", map[string]string{"plugin.json": `{"id":"path","name":"Path"}`, "../evil": "x"})
	pack("none.zip", map[string]string{"readme.txt": "x"})
	if err := os.WriteFile(filepath.Join(folder, "cut.zip"), []byte("PK"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, stop := running(t, c, db, slog.New(slog.DiscardHandler))
	defer stop()
	v, _ := state(t, s)
	problems := map[string]string{"cut.zip": "not a complete", "none.zip": "not a plugin", "other.zip": "made for HiveOps 0.1.0", "path.zip": "does not belong", "system.zip": "does not run on this system", "taken.zip": "already has a plugin"}
	if len(v.Files) != len(problems) {
		t.Fatalf("%+v", v.Files)
	}
	for _, f := range v.Files {
		if !strings.Contains(f.Problem, problems[f.File]) {
			t.Error(f.File, f.Problem)
		}
		if err := s.Approve(context.Background(), "owner", f.SHA256); err == nil {
			t.Error("approved", f.File)
		}
	}
}
