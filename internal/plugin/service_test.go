package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
)

// probe is a plugin with every part, which records what happens to it.
type probe struct {
	mu      sync.Mutex
	events  []string
	entered chan struct{}
	release chan struct{}
}

func (p *probe) note(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, text)
}
func (p *probe) seen(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Contains(strings.Join(p.events, "\n")+"\n", text+"\n")
}

func (p *probe) definition() Definition {
	return Definition{
		ID: "probe", Name: "Probe", Version: "2", Author: "Tests",
		Fields: []Field{{Key: "mode", Label: "Mode", Kind: KindText, Default: "good", Min: 1, Max: 10}},
		Open: func(h Host, raw json.RawMessage) (Instance, error) {
			var v struct{ Mode string }
			if err := json.Unmarshal(raw, &v); err != nil {
				return Instance{}, err
			}
			if v.Mode == "open" {
				panic("private text")
			}
			return Instance{
				Commands: []chat.Extra{{Name: "probe", Run: func(ctx context.Context, c chat.Caller) error {
					if v.Mode == "command" {
						panic("private text")
					}
					return c.Tell("mode " + v.Mode)
				}}},
				Live: func(ctx context.Context, line ingestion.Line) {
					p.note("line " + line.ServerID + " " + line.Kind)
					switch line.Kind {
					case "boom":
						panic("private text")
					case "hold":
						p.entered <- struct{}{}
						<-p.release
					}
				},
				Run: func(ctx context.Context) error {
					p.note("start " + v.Mode)
					if v.Mode == "error" {
						return errors.New("no luck")
					}
					<-ctx.Done()
					p.note("stop " + v.Mode)
					return ctx.Err()
				},
			}, nil
		},
	}
}

func wait(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !condition(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out: ", what)
		}
	}
}

func store(t *testing.T) *database.Store {
	t.Helper()
	s, err := database.Open(context.Background(), config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	for _, query := range []string{`INSERT INTO users VALUES ('owner','owner','x','owner',1),('admin','admin','x','admin',1)`, `INSERT INTO game_servers VALUES ('a','A','127.0.0.1',1,'iw4x',1),('b','B','127.0.0.1',2,'iw4x',2)`} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func start(t *testing.T, db *database.Store, definitions ...Definition) (*Service, func()) {
	t.Helper()
	s, err := open(context.Background(), db, false, slog.New(slog.NewTextHandler(io.Discard, nil)), func(word string) bool { return word == "kick" }, definitions)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	stop := sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	wait(t, "run", func() bool { s.saving.Lock(); defer s.saving.Unlock(); return s.ctx != nil })
	return s, stop
}

func (s *Service) state(t *testing.T, id string) State {
	t.Helper()
	v, err := s.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range v.Plugins {
		if p.ID == id {
			return p
		}
	}
	t.Fatal("no plugin ", id)
	return State{}
}

func (s *Service) set(id, settings string, servers ...string) error {
	return s.Save(context.Background(), "owner", id, Change{json.RawMessage(settings), servers})
}

func TestPluginIsOffUntilAnOwnerChoosesServers(t *testing.T) {
	p, db := &probe{}, store(t)
	s, stop := start(t, db, p.definition())
	s.Live(ingestion.Line{ServerID: "a", Kind: "kill"})
	if v := s.state(t, "probe"); v.Running || len(v.Servers) != 0 || v.Settings["mode"] != "good" || len(s.Commands("a")) != 0 || len(p.events) != 0 {
		t.Fatal("on by default", v, p.events)
	}
	if err := s.Save(context.Background(), "admin", "probe", Change{nil, []string{"a"}}); !errors.Is(err, database.ErrAccessDenied) {
		t.Fatal(err)
	}
	if err := s.set("probe", `{"mode":"one"}`, "a", "a"); err != nil {
		t.Fatal(err)
	}
	wait(t, "start", func() bool { return p.seen("start one") })
	s.Live(ingestion.Line{ServerID: "b", Kind: "kill"})
	s.Live(ingestion.Line{ServerID: "a", Kind: "join"})
	s.Gap("a")
	wait(t, "gap", func() bool { return p.seen("line a gap") })
	if !p.seen("line a join") || p.seen("line b kill") || len(s.Commands("b")) != 0 || len(s.Listed("b")) != 0 {
		t.Fatal("wrong server", p.events)
	}
	if list := s.Listed("a"); len(list) != 1 || list[0] != "Probe 2 by Tests" {
		t.Fatal(list)
	}
	// A change stops the old instance before the new one starts, and a command
	// that waited meanwhile is refused.
	waiting := s.Commands("a")[0]
	if err := s.set("probe", `{"mode":"two"}`, "a"); err != nil {
		t.Fatal(err)
	}
	wait(t, "restart", func() bool { return p.seen("start two") })
	if text := strings.Join(p.events, ","); !strings.Contains(text, "stop one,start two") {
		t.Fatal(text)
	}
	if err := waiting.Run(context.Background(), chat.Caller{}); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatal(err)
	}
	stop()
	if !p.seen("stop two") {
		t.Fatal("not stopped", p.events)
	}
	// The choice survives a restart, and turning it off keeps the settings.
	s, _ = start(t, db, p.definition())
	if v := s.state(t, "probe"); !v.Running || v.Settings["mode"] != "two" {
		t.Fatal(v)
	}
	if err := s.set("probe", `{"mode":"two"}`); err != nil {
		t.Fatal(err)
	}
	if v := s.state(t, "probe"); v.Running || v.Settings["mode"] != "two" || len(s.Commands("a")) != 0 {
		t.Fatal(v)
	}
}

func TestPluginMistakesStayInsideThePlugin(t *testing.T) {
	p, db := &probe{}, store(t)
	var out strings.Builder
	s, _ := start(t, db, p.definition())
	s.log = slog.New(slog.NewTextHandler(&out, nil))
	if err := s.set("probe", `{"mode":"open"}`, "a"); !errors.Is(err, ErrSettings) {
		t.Fatal(err)
	}
	problem := func(what string) {
		t.Helper()
		wait(t, what, func() bool { v := s.state(t, "probe"); return !v.Running && v.Problem != "" })
		if len(s.Commands("a")) != 0 {
			t.Fatal("still answering")
		}
	}
	for _, mode := range []string{"error", "command", "live"} {
		if err := s.set("probe", `{"mode":"`+mode+`"}`, "a"); err != nil {
			t.Fatal(err)
		}
		switch mode {
		case "command":
			if err := s.Commands("a")[0].Run(context.Background(), chat.Caller{}); err == nil || strings.Contains(err.Error(), "private") {
				t.Fatal(err)
			}
		case "live":
			s.Live(ingestion.Line{ServerID: "a", Kind: "boom"})
		}
		problem(mode)
	}
	if err := s.set("probe", `{"mode":"fine"}`, "a"); err != nil {
		t.Fatal(err)
	}
	if v := s.state(t, "probe"); !v.Running || v.Problem != "" {
		t.Fatal("not recovered", v)
	}
	if strings.Contains(out.String(), "private text") {
		t.Fatal("a panic value was logged")
	}
}

func TestSlowPluginLosesLinesAndIsNeverDoubled(t *testing.T) {
	p, db := &probe{entered: make(chan struct{}, 1), release: make(chan struct{})}, store(t)
	s, _ := start(t, db, p.definition())
	s.stopWait = 20 * time.Millisecond
	if err := s.set("probe", `{"mode":"one"}`, "a"); err != nil {
		t.Fatal(err)
	}
	s.Live(ingestion.Line{ServerID: "a", Kind: "hold"})
	<-p.entered
	for range lineQueue + 3 {
		s.Live(ingestion.Line{ServerID: "a", Kind: "kill"})
	}
	if v := s.state(t, "probe"); v.Dropped != 3 {
		t.Fatal(v.Dropped)
	}
	for range 2 {
		if err := s.set("probe", `{"mode":"two"}`, "a"); err != nil {
			t.Fatal(err)
		}
		if v := s.state(t, "probe"); v.Running || !strings.Contains(v.Problem, "Restart HiveOps") || p.seen("start two") {
			t.Fatal("two instances", v, p.events)
		}
	}
	close(p.release)
	s.stopWait = 5 * time.Second
	if err := s.set("probe", `{"mode":"two"}`, "a"); err != nil {
		t.Fatal(err)
	}
	wait(t, "start", func() bool { return p.seen("start two") })
	// Lost lines are announced before the next one.
	s.mu.RLock()
	r := s.active["probe"]
	s.mu.RUnlock()
	r.mu.Lock()
	r.missed["a"] = true
	r.mu.Unlock()
	s.Live(ingestion.Line{ServerID: "a", Kind: "later"})
	wait(t, "later", func() bool { return p.seen("line a gap\nline a later") })
}

func TestUnusableStoredSettingsOnlyTurnThePluginOff(t *testing.T) {
	p, db := &probe{}, store(t)
	for id, payload := range map[string]string{"probe": `{"mode":""}`, "from-another-version": `{"x":1}`} {
		if err := db.SavePlugin(context.Background(), "owner", id, database.PluginRecord{Payload: payload, Servers: []string{"a"}}); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := start(t, db, p.definition())
	if v := s.state(t, "probe"); v.Running || v.Problem == "" || len(v.Servers) != 1 {
		t.Fatal(v)
	}
	if err := s.set("probe", `{"mode":"good"}`, "a"); err != nil || !s.state(t, "probe").Running {
		t.Fatal(err)
	}
	if list, err := db.Plugins(context.Background()); err != nil || list["from-another-version"].Payload != `{"x":1}` {
		t.Fatal("settings of an unknown plugin were lost", list, err)
	}
}

func TestTextCommands(t *testing.T) {
	db := store(t)
	p := &probe{}
	s, _ := start(t, db, textCommands, p.definition())
	command := func(name, answer, rank string) string {
		v, _ := json.Marshal(map[string]any{"commands": []map[string]string{{"name": name, "answer": answer, "rank": rank}}})
		return string(v)
	}
	for _, v := range []string{
		command("kick", "x", "0"), command("probe", "x", "0"), command("two words", "x", "0"), command("", "x", "0"), command("a", "", "0"), command("a", "x", "1"),
		command("a", "50% off", "0"), command("a", "one\ntwo", "0"), command("a", strings.Repeat("é", 120), "0"), command("a", strings.Repeat("x", 121), "0"),
		`{"commands":[{"name":"a","answer":"x"},{"name":"A","answer":"y"}]}`, `{"commands":null}`, `{"other":1}`, `[]`, `{"commands":[{"name":"a","answer":"x","more":1}]}`,
	} {
		if err := s.set("text-commands", v, "a"); !errors.Is(err, ErrSettings) {
			t.Fatal(v, err)
		}
	}
	if err := s.set("text-commands", command("Discord", "Join us: example.com/chat", "2"), "a"); err != nil {
		t.Fatal(err)
	}
	list := s.Commands("a")
	if len(list) != 1 || list[0].Name != "discord" || list[0].Rank != 2 || !list[0].Broadcast {
		t.Fatal(list)
	}
	told := ""
	if err := list[0].Run(context.Background(), chat.Caller{Tell: func(lines ...string) error { told = strings.Join(lines, "|"); return nil }}); err != nil || told != "Join us: example.com/chat" {
		t.Fatal(told, err)
	}
	if err := s.set("text-commands", command("discord", "x", "0"), "gone"); !errors.Is(err, ErrSettings) {
		t.Fatal(err)
	}
	if err := s.set("nothing", `{}`); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	s.reserved = func(word string) bool { return word == "discord" }
	if v := s.state(t, "text-commands"); len(v.Hidden) != 1 {
		t.Fatal("a renamed HiveOps command hides this one without a word", v)
	}
}

func TestCatalogIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range Catalog() {
		if d.ID == "" || len(d.ID) > 64 || seen[d.ID] || d.Name == "" || d.Version == "" || d.Author == "" || d.Text == "" {
			t.Fatal(d.ID)
		}
		seen[d.ID] = true
		if _, err := check(d.Fields, nil); err != nil {
			t.Fatal(d.ID, err)
		}
	}
}
