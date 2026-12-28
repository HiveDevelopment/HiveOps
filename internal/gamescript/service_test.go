package gamescript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

// peer is a loopback stand-in for a game server with the script installed.
type peer struct {
	conn  net.PacketConn
	mu    sync.Mutex
	dvars map[string]string
	got   []string
	heard func(name, value string)
}

func (p *peer) run() {
	buffer := make([]byte, 8192)
	for {
		n, from, err := p.conn.ReadFrom(buffer)
		if err != nil {
			return
		}
		command := strings.TrimPrefix(string(buffer[:n]), "\xff\xff\xff\xffrcon\nfixture-password ")
		p.mu.Lock()
		p.got = append(p.got, command)
		reply := ""
		if value, ok := p.dvars[command]; ok {
			reply = fmt.Sprintf("\"%s\" is: \"%s^7\" default: \"^7\"\n", command, value)
		}
		heard := p.heard
		p.mu.Unlock()
		if name, value, ok := strings.Cut(strings.TrimPrefix(command, "set "), " "); ok && heard != nil {
			heard(name, value)
		}
		p.conn.WriteTo([]byte("\xff\xff\xff\xffprint\n"+reply), from)
	}
}
func (p *peer) set(name, value string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dvars[name] = value
}
func (p *peer) count(prefix string) (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, v := range p.got {
		if strings.HasPrefix(v, prefix) {
			n++
		}
	}
	return
}

type fixture struct {
	*Service
	t     *testing.T
	peer  *peer
	owner database.User
	seq   int
}

func id(guid string) string { return identity.ID("iw4x", guid) }

func setup(t *testing.T, shadow bool, change func(*Document)) *fixture {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: shadow, CredentialKey: make([]byte, 32), RCONInterval: time.Millisecond, RCONTimeout: 200 * time.Millisecond}
	store, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.DB.Close() })
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &peer{conn: conn, dvars: map[string]string{"hiveops_script": Version, "hiveops_radar_0": ""}}
	go p.run()
	t.Cleanup(func() { conn.Close() })
	for _, query := range []string{`INSERT INTO users VALUES ('owner','owner','unused','owner',1)`, fmt.Sprintf(`INSERT INTO game_servers VALUES ('a','Server a','127.0.0.1',%d,'iw4x',1),('b','Server b','127.0.0.1',9,'iw4x',2)`, conn.LocalAddr().(*net.UDPAddr).Port)} {
		if _, err = store.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.Source(ctx, "source-a", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(`INSERT INTO log_streams VALUES ('a','a','source-a','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := rcon.New(ctx, store, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	if err = engine.Configure(ctx, "a", "owner", rcon.ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, AllowControl: true}); err != nil {
		t.Fatal(err)
	}
	manager, err := moderation.New(ctx, store, engine, shadow, log)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, store, shadow, log)
	if err != nil {
		t.Fatal(err)
	}
	s.tick, s.check, s.radarEvery = 3*time.Millisecond, 700*time.Millisecond, 100*time.Millisecond
	s.Attach(engine, manager, func(string) bool { return true })
	f := &fixture{Service: s, t: t, peer: p, owner: database.User{ID: "owner", Username: "owner", Role: "owner"}}
	f.save(func(d *Document) { d.Servers[0].Enabled, d.Servers[0].Detection = true, true; change(d) })
	for slot, guid := range []string{"abc12345", "bcd12345", "bot00001"} {
		f.play(fmt.Sprintf("0:01 J;%s;%d;Name %s", guid, slot, guid))
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; engine.Close() })
	return f
}

func (f *fixture) save(change func(*Document)) {
	f.t.Helper()
	overview, err := f.Overview(context.Background())
	if err == nil {
		change(&overview.Settings)
		err = f.Save(context.Background(), "owner", overview.Settings)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) play(line string) {
	f.t.Helper()
	ctx := context.Background()
	cp, err := f.store.Source(ctx, "source-a", "a")
	if err != nil {
		f.t.Fatal(err)
	}
	f.seq++
	r, next, event, now := ingestion.Parse([]byte(line)), cp, fmt.Sprintf("event-%d", f.seq), time.Now().UnixMilli()
	next.Position++
	if err = f.store.AppendEvents(ctx, cp, next, []database.Event{{ID: event, ServerID: "a", SourceID: cp.SourceID, Position: cp.Position, Kind: r.Kind, Payload: r.JSON(), IngestedAt: now}}); err != nil {
		f.t.Fatal(err)
	}
	for guid, name := range identity.Observations(r.Kind, r.Fields) {
		if _, err = f.store.DB.Exec(`INSERT INTO player_observations VALUES (?,?,'a','iw4x',?,?,?,?)`, event, id(guid), guid, name, now, f.seq); err != nil {
			f.t.Fatal(err)
		}
	}
	for {
		if n, err := f.store.ProjectPlayerSessions(ctx); err != nil {
			f.t.Fatal(err)
		} else if n == 0 {
			return
		}
	}
}

// cheats reports hits that were all made without pressing the attack button.
func (f *fixture) cheats(server, guid string) {
	for n := range 3 {
		s := honest(n)
		s.attacker, s.pressed = guid, 0
		f.Live(ingestion.Line{ServerID: server, Kind: "script", Message: s.text(), Slot: -1})
	}
}

func (f *fixture) wait(what string, ok func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(3 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatal("waited too long: ", what)
		}
	}
}

func (f *fixture) detections() []database.Detection {
	f.t.Helper()
	page, err := f.store.Detections(context.Background(), f.owner, "", 1, 100)
	if err != nil {
		f.t.Fatal(err)
	}
	return page.Items
}

func (f *fixture) count(kind string) (n int) {
	f.t.Helper()
	if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM player_penalties WHERE kind=?`, kind).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return
}

// settled waits until everything reported so far was handled.
func (f *fixture) settled() {
	f.t.Helper()
	f.wait("reports", func() bool { return len(f.lines) == 0 })
	time.Sleep(30 * time.Millisecond)
}

func TestDetectionActions(t *testing.T) {
	for _, v := range []struct {
		action, state string
		shadow        bool
		bans, flags   int
	}{{"record", "recorded", false, 0, 0}, {"flag", "flagged", false, 0, 1}, {"ban", "banned", false, 1, 0}, {"ban", "shadow", true, 0, 0}} {
		t.Run(v.action+" "+v.state, func(t *testing.T) {
			f := setup(t, v.shadow, func(d *Document) { d.Action = v.action })
			f.cheats("b", "abc12345") // the script is not enabled there
			f.cheats("a", "bot00001")
			f.cheats("a", "abc12345")
			f.wait("a result", func() bool { return len(f.detections()) > 0 })
			f.cheats("a", "abc12345")
			f.settled()
			list := f.detections()
			if len(list) != 1 || list[0].State != v.state || list[0].Check != CheckButton || list[0].Verdict != VerdictBan || list[0].Name != "Name abc12345" || list[0].PlayerID != id("abc12345") {
				t.Fatalf("%+v", list)
			}
			var hits []evidence
			if err := json.Unmarshal(list[0].Evidence, &hits); err != nil || len(hits) != 1 || hits[0].Weapon != "ak47_mp" {
				t.Fatal(hits, err)
			}
			if f.count("ban") != v.bans || f.count("flag") != v.flags {
				t.Fatal("penalties", f.count("ban"), f.count("flag"))
			}
			// A new connection starts from nothing and may be reported again.
			f.Live(ingestion.Line{ServerID: "a", Kind: "quit", GUID: "ABC12345"})
			f.cheats("a", "abc12345")
			f.wait("a second result", func() bool { return len(f.detections()) == 2 })
			if got := f.detections()[0].State; !v.shadow && got != "recorded" {
				t.Fatal("already punished", got)
			}
		})
	}
}

func TestDetectionRespectsPeopleAndSettings(t *testing.T) {
	ctx := context.Background()
	f := setup(t, false, func(d *Document) { d.Action = "ban" })
	if err := f.store.SetRank(ctx, "owner", database.RankRequest{PlayerID: id("abc12345"), AllServers: true, Rank: database.RankTrusted}, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetExemption(ctx, f.owner, "a", id("bcd12345"), database.ExemptCheat, true, 1); err != nil {
		t.Fatal(err)
	}
	f.cheats("a", "bcd12345")
	f.cheats("a", "abc12345")
	f.wait("a result", func() bool { return len(f.detections()) > 0 })
	f.settled()
	if list := f.detections(); len(list) != 1 || list[0].State != "ranked" || f.count("ban")+f.count("flag") != 0 {
		t.Fatalf("%+v", list)
	}
	f.save(func(d *Document) { d.Checks[CheckButton] = false })
	f.cheats("a", "def12345")
	f.settled()
	f.save(func(d *Document) { d.Checks[CheckButton], d.Servers[0].Detection = true, false })
	f.cheats("a", "fed12345")
	f.settled()
	if len(f.detections()) != 1 {
		t.Fatal("something switched off still ran")
	}
}

func TestSettingsRules(t *testing.T) {
	ctx := context.Background()
	f := setup(t, false, func(*Document) {})
	base, err := f.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Document){
		func(d *Document) { d.Action = "kick" },
		func(d *Document) { d.Checks = map[string]bool{"wallhack": true} },
		func(d *Document) { d.Servers = []database.ScriptServer{{ServerID: "b", Detection: true}} },
		func(d *Document) { d.Servers = []database.ScriptServer{{ServerID: "zz"}} },
		func(d *Document) { d.Servers = []database.ScriptServer{{ServerID: "a"}, {ServerID: "a"}} },
	} {
		d := base.Settings
		change(&d)
		if err := f.Save(ctx, "owner", d); !errors.Is(err, ErrSettings) {
			t.Fatal(err)
		}
	}
	fresh, err := New(ctx, f.store, false, f.log)
	if err != nil || !fresh.Enabled("a") || fresh.Enabled("b") || fresh.current.Load().Action != "record" {
		t.Fatal("settings were not kept", err)
	}
}

func TestHealthAndLogDelay(t *testing.T) {
	f := setup(t, false, func(*Document) {})
	f.wait("a probe", func() bool { return f.peer.count("set hiveops_probe ") > 0 })
	f.Live(ingestion.Line{ServerID: "a", Kind: "script", Message: "P;00000000"})
	if f.LogDelay("a").MeasuredAt != 0 {
		t.Fatal("measured from an unknown line")
	}
	f.peer.mu.Lock()
	f.peer.heard = func(name, value string) {
		if name == "hiveops_probe" {
			time.Sleep(20 * time.Millisecond)
			f.Live(ingestion.Line{ServerID: "a", Kind: "script", Message: "P;" + value})
		}
	}
	f.peer.mu.Unlock()
	f.wait("a delay", func() bool { return f.LogDelay("a").MeasuredAt != 0 })
	if ms := f.LogDelay("a").MS; ms < 20 || ms > 2000 {
		t.Fatal(ms)
	}
	health := func() Health {
		v, err := f.Overview(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return v.Health["a"]
	}
	f.wait("health", func() bool { return health().Version == Version && health().Error == "" })
	f.peer.set("hiveops_script", "1")
	f.wait("another version", func() bool { return strings.Contains(health().Error, "another version") })
	f.peer.mu.Lock()
	delete(f.peer.dvars, "hiveops_script")
	f.peer.mu.Unlock()
	f.wait("no script", func() bool { return strings.Contains(health().Error, "did not answer") })
	f.save(func(d *Document) { d.Servers[0] = database.ScriptServer{ServerID: "a"} })
	if f.LogDelay("a").MeasuredAt != 0 || health().CheckedAt != 0 {
		t.Fatal("shown although it is off")
	}
}

func TestRadar(t *testing.T) {
	f := setup(t, false, func(*Document) {})
	if v := f.Radar("b"); v.State != "error" {
		t.Fatal(v)
	}
	time.Sleep(50 * time.Millisecond)
	if f.peer.count("hiveops_radar") != 0 || f.peer.count("set hiveops_radar") != 0 {
		t.Fatal("read without a viewer")
	}
	f.wait("waiting", func() bool { return f.Radar("a").State == "waiting" && f.peer.count("set hiveops_radar 30") > 0 })
	f.peer.set("hiveops_radar_1", "2|mp_rust|1000/2,bot0,axis,5,5,0,1,0,0,0,none")
	f.peer.set("hiveops_radar_0", "2|mp_rust|1000/0,ABC12345,allies,1,2,90,1,3,1,300,ak47_mp")
	f.wait("live", func() bool { return f.Radar("a").State == "live" })
	v := f.Radar("a")
	if v.Map != "mp_rust" || v.Area == nil || len(v.Players) != 2 || v.Players[0].Name != "Name abc12345" || v.Players[0].PlayerID != id("abc12345") || v.Players[1].Name != "Slot 2" {
		t.Fatalf("%+v", v)
	}
	text, _ := json.Marshal(v)
	if strings.Contains(strings.ToLower(string(text)), `abc12345"`) && !strings.Contains(string(text), "Name abc12345") || strings.Contains(string(text), "bot0") {
		t.Fatal("game identity shown", string(text))
	}
	f.mu.Lock()
	f.radars["a"].changed = time.Now().Add(-time.Minute)
	f.mu.Unlock()
	if got := f.Radar("a").State; got != "stale" {
		t.Fatal(got)
	}
	f.mu.Lock()
	f.radars["a"].changed = time.Now()
	f.mu.Unlock()
	f.peer.set("hiveops_radar_0", "nonsense")
	time.Sleep(700 * time.Millisecond)
	if len(f.Radar("a").Players) != 2 {
		t.Fatal("an unreadable answer emptied the page at once")
	}
	f.mu.Lock()
	f.radars["a"].changed = time.Now().Add(-time.Minute)
	f.mu.Unlock()
	f.wait("error", func() bool { return f.Radar("a").State == "error" })
	// Nothing is kept once nobody watches.
	f.mu.Lock()
	f.radars["a"].viewed = time.Now().Add(-time.Minute)
	f.mu.Unlock()
	f.wait("forgotten", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.radars["a"] == nil })
	var records int
	if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM rcon_commands`).Scan(&records); err != nil || records != 0 {
		t.Fatal(records, err)
	}
}

func TestShadowModeSendsNothing(t *testing.T) {
	f := setup(t, true, func(*Document) {})
	if v := f.Radar("a"); v.State != "error" || !strings.Contains(v.Detail, "Shadow mode") {
		t.Fatal(v)
	}
	time.Sleep(100 * time.Millisecond)
	if f.peer.count("") != 0 {
		t.Fatal("something was sent")
	}
	if v, err := f.Overview(context.Background()); err != nil || !v.Shadow || len(v.Health) != 0 {
		t.Fatal("called broken without being asked", v.Health, err)
	}
}
