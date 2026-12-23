package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/monitor"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

type row struct{ guid, name, address, ping string }

// peer is a loopback stand-in for one game server.
type peer struct {
	conn     net.PacketConn
	mu       sync.Mutex
	slots    map[int]row
	got      []string
	statuses int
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
		reply := ""
		if command == "status" {
			p.statuses++
			reply = "map: mp_rust\nnum score ping guid name lastmsg address qport rate\n"
			for slot, v := range p.slots {
				reply += fmt.Sprintf("%d 0 %s %s %s 0 %s 1 25000\n", slot, v.ping, v.guid, v.name, v.address)
			}
		} else {
			p.got = append(p.got, command)
		}
		p.mu.Unlock()
		p.conn.WriteTo([]byte("\xff\xff\xff\xffprint\n"+reply), from)
	}
}
func (p *peer) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.got...)
}
func (p *peer) put(slot int, v row) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if v.guid == "" {
		delete(p.slots, slot)
	} else {
		p.slots[slot] = v
	}
}

type fixture struct {
	*Service
	t      *testing.T
	peer   *peer
	owner  database.User
	seq    int
	states map[string]monitor.State
	unread string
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
	p := &peer{conn: conn, slots: map[int]row{}}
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
	s, err := New(ctx, store, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	s.tick, s.settle, s.again, s.watch, s.spacing, s.unit = 5*time.Millisecond, time.Millisecond, 20*time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond
	f := &fixture{Service: s, t: t, peer: p, owner: database.User{ID: "owner", Username: "owner", Role: "owner"}, states: map[string]monitor.State{}}
	s.Attach(engine, Options{
		Country: func(a string) string { return map[string]string{"203.0.113.5": "Norway"}[a] }, Unread: func(string) string { return f.unread },
		NextMap: func(*rcon.Console, string) (string, error) { return "Afghan", nil },
		States:  func() map[string]monitor.State { return f.states }, Following: func(string) bool { return true },
	})
	overview, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	overview.Settings.Servers[0].Enabled = true
	overview.Settings.Timed.Seconds = 86400
	change(&overview.Settings)
	if err = s.Save(ctx, "owner", overview.Settings); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.Run(ctx); close(done) }()
	f.t.Cleanup(func() { cancel(); <-done; f.engine.Close() })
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
			break
		}
	}
	live := ingestion.Line{ServerID: "a", GUID: r.Fields["guid"], Name: r.Fields["name"], ObservedAt: now}
	switch r.Kind {
	case "PlayerConnected":
		live.Kind = "join"
	case "PlayerDisconnected":
		live.Kind = "quit"
	case "PlayerKill":
		live.Kind, live.GUID, live.Victim = "kill", r.Fields["attacker_guid"], r.Fields["victim_guid"]
	case "MatchStarted":
		live.Kind = "match"
	default:
		return
	}
	f.Live(live)
}
func (f *fixture) joins(slot int, guid, name, address string) {
	f.t.Helper()
	f.peer.put(slot, row{guid, name, address + ":28960", "50"})
	f.play(fmt.Sprintf("0:01 J;%s;%d;%s", guid, slot, name))
}
func (f *fixture) leaves(slot int, guid, name string) {
	f.t.Helper()
	f.peer.put(slot, row{})
	f.play(fmt.Sprintf("0:01 Q;%s;%d;%s", guid, slot, name))
}
func (f *fixture) kill(attacker, victim string) {
	f.t.Helper()
	f.play(fmt.Sprintf("0:02 K;%s;2;axis;V;%s;1;allies;A;m4_mp;30;MOD_RIFLE_BULLET;torso", victim, attacker))
}

func (f *fixture) eventually(what string, done func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(8 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.t.Fatalf("no %s; sent %q health %v", what, f.peer.sent(), f.health)
		}
	}
}

// expect waits until exactly these lines, in any order, have been sent.
func (f *fixture) expect(want ...string) {
	f.t.Helper()
	slices.Sort(want)
	f.eventually(strings.Join(want, " | "), func() bool {
		got := f.peer.sent()
		slices.Sort(got)
		return slices.Equal(got, want)
	})
	f.peer.mu.Lock()
	f.peer.got = nil
	f.peer.mu.Unlock()
}
func (f *fixture) quiet() {
	f.t.Helper()
	time.Sleep(400 * time.Millisecond)
	if got := f.peer.sent(); len(got) != 0 {
		f.t.Fatalf("unexpected messages %q", got)
	}
}
func (f *fixture) rank(guid string, level, masked int) {
	f.t.Helper()
	if _, err := f.store.DB.Exec(`INSERT INTO player_ranks(player_id,server_id,rank_level,guid,name,masked,updated_by,updated_name,updated_at) VALUES (?,'a',?,?,'x',?,'x','x',1)`, id(guid), level, guid, masked); err != nil {
		f.t.Fatal(err)
	}
}

func TestWelcomeMessages(t *testing.T) {
	f := setup(t, false, func(d *Document) {
		d.Welcome = Welcome{Player: "Hi {{ClientName}}, your {{TimesConnected}} visit\nHave fun", Everyone: "{{clientname}} joined from {{CLIENTLOCATION}}", Staff: "{{ClientLevel}} {{ClientName}} is here", Flagged: true}
	})
	f.rank("aa11", database.RankAdmin, 0)
	f.rank("bb22", database.RankAdmin, 1)
	// Somebody who was already here when HiveOps started is not greeted.
	f.joins(9, "ee55", "Early", "198.51.100.1")
	for len(f.lines) > 0 {
		<-f.lines
	}
	f.start()
	time.Sleep(50 * time.Millisecond)
	f.play("0:01 J;ee55;9;Early")
	f.quiet()
	f.joins(1, "aa11", "Boss", "203.0.113.5")
	f.expect("tellraw 1 Hi Boss, your 1st visit", "tellraw 1 Have fun", "sayraw Administrator Boss is here")
	// A name cannot smuggle in a token or a second command.
	f.joins(2, "cc33", "{{ADMINS}}", "203.0.113.5")
	f.expect("tellraw 2 Hi {{ADMINS}}, your 1st visit", "tellraw 2 Have fun", "sayraw {{ADMINS}} joined from Norway")
	// The log repeats joins after a map change.
	f.play("0:00 ShutdownGame:")
	f.play("0:01 J;aa11;1;Boss")
	f.play("0:01 J;cc33;2;Joe")
	f.quiet()
	f.leaves(2, "cc33", "Joe")
	f.joins(2, "cc33", "Joe", "198.51.100.7")
	f.expect("tellraw 2 Hi Joe, your 2nd visit", "tellraw 2 Have fun", "sayraw Joe joined from an unknown location")
	// Hidden staff are greeted as ordinary players.
	f.joins(3, "bb22", "Sneaky", "203.0.113.5")
	f.expect("tellraw 3 Hi Sneaky, your 1st visit", "tellraw 3 Have fun", "sayraw Sneaky joined from Norway")
	// Flagged players are announced to staff only, and bots never.
	if _, _, err := f.store.CreatePenalty(context.Background(), f.owner, database.PenaltyRequest{PlayerID: id("cc33"), ServerID: "a", Kind: "flag", Reason: "Watch", Confirm: true}, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.leaves(2, "cc33", "Joe")
	f.joins(2, "cc33", "Joe", "203.0.113.5")
	f.expect("tellraw 2 Hi Joe, your 3rd visit", "tellraw 2 Have fun", "tellraw 1 Joe is flagged: Watch", "tellraw 3 Joe is flagged: Watch")
	f.joins(4, "bot1", "Bot", "203.0.113.5")
	f.quiet()
	// A player who is still loading is greeted once the download is over.
	f.peer.put(5, row{"dd44", "Slow", "203.0.113.5:1", "CNCT"})
	f.play("0:01 J;dd44;5;Slow")
	time.Sleep(100 * time.Millisecond)
	f.peer.put(5, row{"dd44", "Slow", "203.0.113.5:1", "50"})
	f.expect("tellraw 5 Hi Slow, your 1st visit", "tellraw 5 Have fun", "sayraw Slow joined from Norway")
}

func TestStreaks(t *testing.T) {
	f := setup(t, false, func(d *Document) {
		d.Streaks = Streaks{Kills: []Streak{{2, "Two kills"}, {4, "Four kills"}}, Deaths: []Streak{{3, "Three deaths"}}, Suicide: "Ouch"}
	})
	f.joins(1, "aa11", "A", "203.0.113.5")
	f.joins(2, "bb22", "B", "203.0.113.5")
	f.joins(3, "bot1", "Bot", "203.0.113.5")
	f.start()
	f.kill("aa11", "bb22")
	f.quiet()
	f.kill("aa11", "bb22")
	f.expect("tellraw 1 Two kills")
	f.kill("aa11", "bb22")
	f.expect("tellraw 2 Three deaths")
	f.kill("bb22", "bb22")
	f.expect("tellraw 2 Ouch")
	// A death and a new match both end a streak.
	f.kill("bb22", "aa11")
	f.kill("aa11", "bb22")
	f.quiet()
	f.play("0:00 InitGame: \\g_gametype\\war\\mapname\\mp_rust")
	f.kill("aa11", "bb22")
	f.quiet()
	f.kill("bot1", "aa11")
	f.kill("bot1", "aa11")
	f.quiet()
}

func TestTimedMessagesAndNews(t *testing.T) {
	answer := `<rss><channel><title>Site</title><item><title>First &lt;b&gt;big&lt;/b&gt; news</title></item><item><title><![CDATA[Second]]></title></item></channel></rss>`
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, answer) }))
	defer web.Close()
	f := setup(t, false, func(d *Document) {
		d.Timed = Timed{Seconds: 600, Messages: []string{"{{TOTALPLAYERS}} players, next {{NEXTMAP}}", "News: {{FEED}}", "  "}, FeedURL: web.URL}
		d.Servers[0].Messages = []string{"Staff: {{ADMINS}}\nv{{VERSION}}"}
	})
	f.start()
	f.quiet() // nobody is here
	// The guard refuses this test's own server, because it is not public.
	f.eventually("feed refusal", func() bool { v := f.feed.Load(); return v != nil && v.Error != "" })
	f.rank("aa11", database.RankModerator, 0)
	f.joins(1, "aa11", "Boss", "203.0.113.5")
	f.eventually("rotation", func() bool { return len(f.peer.sent()) >= 5 })
	got := strings.Join(f.peer.sent()[:5], "|")
	round := "sayraw Staff: Boss|sayraw v" + config.Version + "|sayraw 1 players, next Afghan|"
	if !strings.Contains(round+round, got[:strings.LastIndex(got, "|")]) {
		t.Fatal(got)
	}
	titles, err := headlines(context.Background(), http.DefaultClient, web.URL)
	if err != nil || !slices.Equal(titles, []string{"First big news", "Second"}) {
		t.Fatal(titles, err)
	}
	f.feed.Store(&feed{URL: web.URL, Titles: titles, Items: 2, FetchedAt: time.Now().UnixMilli()})
	f.eventually("news", func() bool {
		all := strings.Join(f.peer.sent(), "|")
		return strings.Contains(all, "sayraw News: First big news") && strings.Contains(all, "sayraw News: Second")
	})
	answer = `<feed xmlns="http://www.w3.org/2005/Atom"><title>x</title><entry><title>Atom entry</title></entry></feed>`
	if titles, err = headlines(context.Background(), http.DefaultClient, web.URL); err != nil || len(titles) != 1 || titles[0] != "Atom entry" {
		t.Fatal(titles, err)
	}
	answer = strings.Repeat("x", feedLimit+1)
	if _, err = headlines(context.Background(), http.DefaultClient, web.URL); err == nil {
		t.Fatal("oversized feed")
	}
	for _, address := range []string{"127.0.0.1:80", "10.0.0.1:80", "169.254.169.254:80", "[::1]:80", "[::ffff:192.168.0.1]:80", "100.64.0.1:80", "0.0.0.0:80", "[fc00::1]:80"} {
		if public("tcp", address, nil) == nil {
			t.Fatal("allowed", address)
		}
	}
	if err = public("tcp", "93.184.216.34:443", nil); err != nil {
		t.Fatal(err)
	}
}

func TestUnreadMessagesHint(t *testing.T) {
	f := setup(t, false, func(d *Document) { d.Servers[0].Enabled = false })
	f.unread = "!readmessage"
	f.rank("aa11", database.RankModerator, 0)
	f.joins(1, "aa11", "Boss", "203.0.113.5")
	if err := f.store.AddOfflineMessage(context.Background(), database.RankedActor{PlayerID: id("aa11"), Name: "Boss", Required: database.RankModerator}, "a", id("cc33"), "Joe", "Secret", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.joins(3, "dd44", "Other", "203.0.113.5")
	f.joins(2, "cc33", "Joe", "203.0.113.5")
	f.expect("tellraw 2 You have unread messages: 1. Type !readmessage to read them")
}

func TestShadowAndDisabledServersStaySilent(t *testing.T) {
	for _, shadow := range []bool{true, false} {
		f := setup(t, shadow, func(d *Document) {
			d.Servers[0].Enabled = shadow
			d.Timed.Seconds, d.Timed.Messages, d.Welcome.Player = 60, []string{"Hello"}, "Hi"
			d.Streaks.Suicide = "Ouch"
		})
		f.start()
		f.joins(1, "aa11", "A", "203.0.113.5")
		f.kill("aa11", "aa11")
		f.quiet()
		var commands int
		if err := f.store.DB.QueryRow(`SELECT COUNT(*) FROM rcon_commands`).Scan(&commands); err != nil || commands != 0 || f.peer.statuses != 0 {
			t.Fatal(commands, f.peer.statuses, err)
		}
	}
}

func TestAlertsAndDiscord(t *testing.T) {
	type message struct {
		Content  string `json:"content"`
		Mentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	var mu sync.Mutex
	posts, status := []message{}, []int{429}
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if len(status) > 0 {
			w.Header().Set("Retry-After", "0.01")
			w.WriteHeader(status[0])
			status = status[1:]
			return
		}
		var v message
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil || v.Mentions.Parse == nil {
			t.Error("payload", err)
		}
		posts = append(posts, v)
		w.WriteHeader(204)
	}))
	defer hook.Close()
	// Alerts send nothing to the game, so shadow mode allows them.
	f := setup(t, true, func(d *Document) { d.Alerts.FailedChecks = 2 })
	ctx := context.Background()
	f.discord, f.discordAddress = hook.Client(), func(string) string { return hook.URL }
	address := "https://discord.com/api/webhooks/123456789012345678/" + strings.Repeat("aB3_-", 13)
	for _, bad := range []string{"", "http" + address[5:], "https://discord.com.evil.test" + address[19:], "https://u:p@" + address[8:], address + "?x=1", "https://discord.com/api/webhooks/1/../../x", "https://127.0.0.1" + address[19:]} {
		if err := f.AddChannel(ctx, "owner", database.DiscordChannel{Name: "x", Topics: []string{"servers"}}, bad); !errors.Is(err, ErrSettings) {
			t.Fatal(bad, err)
		}
	}
	if err := f.AddChannel(ctx, "owner", database.DiscordChannel{Name: "Staff", ServerID: "a", Topics: []string{"servers", "reports", "penalties"}}, address); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := f.store.DB.QueryRow(`SELECT credential FROM discord_channels`).Scan(&stored); err != nil || strings.Contains(stored, "aB3_") {
		t.Fatal("webhook stored in the clear", err)
	}
	overview, err := f.Overview(ctx)
	shown, _ := json.Marshal(overview)
	if err != nil || strings.Contains(string(shown), "aB3_") || strings.Contains(string(shown), stored) {
		t.Fatal("webhook shown", err)
	}
	alerts := func() []database.ServerAlert {
		t.Helper()
		list, err := f.store.Alerts(ctx, "owner")
		if err != nil {
			t.Fatal(err)
		}
		return list.Items
	}
	look := func(now time.Time, state string) {
		t.Helper()
		f.states = map[string]monitor.State{"a": {Status: state, CheckedAt: now.Unix()}}
		// The same reading twice counts once.
		for range 2 {
			if err := f.look(ctx, f.current.Load(), now); err != nil {
				t.Fatal(err)
			}
		}
	}
	base := time.Now()
	at := func(d time.Duration) time.Time { return base.Add(d) }
	look(at(0), "online")
	look(at(30*time.Second), "unreachable")
	if len(alerts()) != 0 {
		t.Fatal("one failed check is not an alert")
	}
	look(at(60*time.Second), "unreachable")
	look(at(90*time.Second), "unreachable")
	if v := alerts(); len(v) != 1 || v[0].Kind != database.AlertLost || v[0].ResolvedAt != 0 {
		t.Fatal(v)
	}
	look(at(6*time.Minute), "online")
	if v := alerts(); len(v) != 2 || v[0].Kind != database.AlertRestored || v[0].Detail != "Answering again after 5 minutes" || v[1].ResolvedAt == 0 {
		t.Fatal(v)
	}
	// Silence matters only while somebody is connected.
	look(at(3*time.Hour), "online")
	if len(alerts()) != 2 {
		t.Fatal("an empty server is not frozen")
	}
	f.joins(1, "aa11", "A", "203.0.113.5")
	look(at(time.Hour), "online")
	if len(alerts()) != 2 {
		t.Fatal("too early")
	}
	look(at(3*time.Hour), "online")
	if v := alerts(); len(v) != 3 || v[0].Kind != database.AlertFrozen || v[0].Detail != "The server answers, but its log has been silent for 3 hours with 1 connected" && v[0].Detail != "The server answers, but its log has been silent for 2 hours with 1 connected" {
		t.Fatal(v)
	}
	if _, err = f.store.DB.Exec(`UPDATE events SET ingested_at=?`, at(4*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	look(at(4*time.Hour), "online")
	if v := alerts(); len(v) != 4 || v[0].Kind != database.AlertMoving {
		t.Fatal(v)
	}
	// Untrusted text stays plain, and other servers stay out of this channel.
	f.Report(database.Report{ServerID: "a", ServerName: "Server a", ReporterName: "@everyone", TargetName: "[x](https://evil.test)", Reason: "aim*bot*"})
	f.Report(database.Report{ServerID: "b", ServerName: "Server b", ReporterName: "x", TargetName: "y", Reason: "z"})
	f.Penalty(database.Penalty{ServerID: "a", Name: "Joe", Kind: "ban", ActorName: "Boss", Reason: "Cheating"})
	f.Penalty(database.Penalty{Name: "Joe", Kind: "ban", ActorName: "Boss", Reason: "Cheating"})
	f.start()
	f.eventually("Discord posts", func() bool { mu.Lock(); defer mu.Unlock(); return len(posts) >= 6 })
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(posts) != 6 || posts[0].Content != "**Server a**: The server stopped answering" || !strings.HasSuffix(posts[5].Content, `Joe was banned by Boss. Reason: Cheating`) {
		t.Fatal(posts)
	}
	if text := posts[4].Content; strings.Contains(text, "://") || !strings.Contains(text, `\@everyone reported \[x\]\(https`) || !strings.Contains(text, `aim\*bot\*`) {
		t.Fatal(text)
	}
	status = []int{404}
	mu.Unlock()
	if err = f.TestChannel(ctx, overview.Channels[0].ID); !errors.Is(err, ErrSettings) || strings.Contains(err.Error(), "aB3_") {
		t.Fatal(err)
	}
	if err = f.TestChannel(ctx, overview.Channels[0].ID); err != nil {
		t.Fatal(err)
	}
	if err = f.RemoveChannel(ctx, "owner", overview.Channels[0].ID); err != nil || len(*f.channels.Load()) != 0 {
		t.Fatal(err)
	}
}

func TestSettingsRules(t *testing.T) {
	bad := map[string]func(*Settings){
		"period":      func(s *Settings) { s.Timed.Seconds = 59 },
		"token":       func(s *Settings) { s.Timed.Messages = []string{"{{TOTALKILLS}}"} },
		"wrong place": func(s *Settings) { s.Welcome.Player = "{{NEXTMAP}}" },
		"long":        func(s *Settings) { s.Welcome.Player = strings.Repeat("x", 201) },
		"feed":        func(s *Settings) { s.Timed.Messages = []string{"{{FEED}}"} },
		"scheme":      func(s *Settings) { s.Timed.FeedURL = "file:///etc/passwd" },
		"password":    func(s *Settings) { s.Timed.FeedURL = "https://a:b@example.test/" },
		"twice":       func(s *Settings) { s.Streaks.Kills = []Streak{{5, "a"}, {5, "b"}} },
		"one":         func(s *Settings) { s.Streaks.Deaths = []Streak{{1, "a"}} },
		"frozen":      func(s *Settings) { s.Alerts.FrozenHours = -1 },
	}
	for name, change := range bad {
		v := defaults()
		change(&v)
		if _, err := compile(v, nil); !errors.Is(err, ErrSettings) {
			t.Fatal(name, err)
		}
	}
	for n, want := range map[int64]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 112: "112th"} {
		if ordinal(n) != want {
			t.Fatal(n, ordinal(n))
		}
	}
}
