package chat

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/moderation"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

// peer is a loopback stand-in that records commands and answers status and dvars.
type peer struct {
	conn   net.PacketConn
	mu     sync.Mutex
	slots  map[int][2]string
	dvars  map[string]string
	got    []string
	silent string
	script func(verb, slot, guid, argument string) string
}

var asked = regexp.MustCompile(`^set hiveops_command "([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)\|([^|"]*)"$`)
var kicked = regexp.MustCompile(`^clientkick (\d+) `)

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
		if command == "status" {
			reply = "map: mp_rust\nnum score ping guid name lastmsg address qport rate\n"
			for slot, v := range p.slots {
				reply += fmt.Sprintf("%d 0 50 %s %s 0 192.0.2.1:28960 1 25000\n", slot, v[0], v[1])
			}
		} else if value, ok := p.dvars[command]; ok {
			reply = fmt.Sprintf("\"%s\" is: \"%s^7\" default: \"^7\"\n", command, value)
		} else if m := asked.FindStringSubmatch(command); m != nil && p.script != nil {
			p.dvars["hiveops_result"] = m[1] + "|" + p.script(m[2], m[3], m[4], m[5])
		} else if m := kicked.FindStringSubmatch(command); m != nil {
			slot, _ := strconv.Atoi(m[1])
			delete(p.slots, slot)
		}
		answer := p.silent == "" || !strings.HasPrefix(command, p.silent)
		p.mu.Unlock()
		if answer {
			p.conn.WriteTo([]byte("\xff\xff\xff\xffprint\n"+reply), from)
		}
	}
}

func (p *peer) take() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	kept := []string{}
	for _, v := range p.got {
		if v != "status" {
			kept = append(kept, v)
		}
	}
	p.got = nil
	return strings.Join(kept, "|")
}

type fixture struct {
	*Service
	t      *testing.T
	peer   *peer
	seq    int
	owner  database.User
	stops  chan bool
	engine *rcon.Engine
}

func id(guid string) string { return identity.ID("iw4x", guid) }

func setup(t *testing.T, shadow bool) *fixture {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: shadow, CredentialKey: make([]byte, 32), RCONInterval: 2 * time.Millisecond, RCONTimeout: 200 * time.Millisecond}
	store, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.DB.Close() })
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &peer{conn: conn, slots: map[int][2]string{1: {"a1", "Owner"}, 2: {"b2", "Admin"}, 3: {"c3", "Alice"}, 4: {"d4", "Alison"}, 5: {"e5", "Trusty"}}, dvars: map[string]string{"sv_maprotation": "gametype war map mp_rust map mp_terminal", "sv_maprotationcurrent": "", "g_gametype": "war"}}
	go p.run()
	t.Cleanup(func() { conn.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := store.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users VALUES ('owner','owner','unused','owner',1),('staff','staff','hash','moderator',1)`)
	for i, server := range []string{"a", "b"} {
		exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, server, "Server "+server, []int{conn.LocalAddr().(*net.UDPAddr).Port, 9}[i])
		if _, err = store.Source(ctx, "source-"+server, server); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO log_streams VALUES (?,?,?,'fixture',1)`, server, server, "source-"+server)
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
	service, err := New(ctx, store, shadow, log)
	if err != nil {
		t.Fatal(err)
	}
	service.mapDelay = time.Millisecond
	f := &fixture{Service: service, t: t, peer: p, owner: database.User{ID: "owner", Username: "owner", Role: "owner"}, stops: make(chan bool, 1), engine: engine}
	service.Attach(engine, manager, func(restart bool) { f.stops <- restart })
	f.save(func(d *Document) {
		for i := range d.Servers {
			d.Servers[i].Enabled = d.Servers[i].ServerID == "a"
		}
	})
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { service.Run(runCtx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; engine.Close() })
	for slot, v := range p.slots {
		f.play(fmt.Sprintf("0:01 J;%s;%d;%s", v[0], slot, v[1]))
	}
	for guid, rank := range map[string]int{"a1": database.RankOwner, "b2": database.RankSeniorAdmin, "e5": database.RankTrusted} {
		if err = store.SetRank(ctx, "owner", database.RankRequest{PlayerID: id(guid), AllServers: true, Rank: rank}, now()); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fixture) save(change func(*Document)) {
	f.t.Helper()
	d, err := f.Settings(context.Background())
	if err == nil {
		change(&d)
		err = f.Save(context.Background(), "owner", d)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) play(line string) string {
	f.t.Helper()
	ctx := context.Background()
	cp, err := f.store.Source(ctx, "source-a", "a")
	if err != nil {
		f.t.Fatal(err)
	}
	f.seq++
	r, next, event := ingestion.Parse([]byte(line)), cp, fmt.Sprintf("event-%d", f.seq)
	next.Position++
	if err = f.store.AppendEvents(ctx, cp, next, []database.Event{{ID: event, ServerID: "a", SourceID: cp.SourceID, Position: cp.Position, Kind: r.Kind, Payload: r.JSON(), IngestedAt: now()}}); err != nil {
		f.t.Fatal(err)
	}
	for guid, name := range identity.Observations(r.Kind, r.Fields) {
		if _, err = f.store.DB.Exec(`INSERT INTO player_observations VALUES (?,?,'a','iw4x',?,?,?,?)`, event, id(guid), guid, name, now(), f.seq); err != nil {
			f.t.Fatal(err)
		}
	}
	for {
		if n, err := f.store.ProjectPlayerSessions(ctx); err != nil {
			f.t.Fatal(err)
		} else if n == 0 {
			return event
		}
	}
}

// says types one line as the player in a slot and waits for the recorded result.
func (f *fixture) says(slot int, message string) (string, string) {
	f.t.Helper()
	f.peer.mu.Lock()
	who := f.peer.slots[slot]
	f.peer.mu.Unlock()
	f.mu.Lock()
	clear(f.budgets)
	f.mu.Unlock()
	f.peer.take()
	event := f.play(fmt.Sprintf("0:02 say;%s;%d;%s;%s", who[0], slot, who[1], message))
	f.Live(ingestion.Line{EventID: event, ServerID: "a", Kind: "chat", GUID: who[0], Name: who[1], Slot: slot, Message: message, ObservedAt: now()})
	deadline := time.Now().Add(5 * time.Second)
	for {
		page, err := f.store.ChatCommands(context.Background(), f.owner, "", 1, 100)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, v := range page.Items {
			if v.EventID == event && v.State != "running" {
				return v.State + ": " + v.Detail, f.peer.take()
			}
		}
		if time.Now().After(deadline) {
			f.t.Fatal("no result for ", message, page.Items)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (f *fixture) expect(slot int, message, state, sent string) {
	f.t.Helper()
	gotState, gotSent := f.says(slot, message)
	if !strings.HasPrefix(gotState, state) || !strings.Contains(gotSent, sent) || sent == "" && gotSent != "" {
		f.t.Fatalf("%s\n got %q %q\nwant %q %q", message, gotState, gotSent, state, sent)
	}
}

func (f *fixture) eventually(want string) {
	f.t.Helper()
	seen := ""
	for range 1000 {
		seen += f.peer.take() + "|"
		if strings.Contains(seen, want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.t.Fatalf("%q never sent, got %q", want, seen)
}

func TestInformationCommandsAndRanks(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	f.expect(3, "!whoami", "done", "tellraw 3 You are Alice, @c3, number 3, rank User")
	f.expect(3, "!WHO", "done", "rank User")
	f.expect(3, "!ping owner", "done", "tellraw 3 Owner has a ping of 50")
	f.expect(3, "!nope", "refused", "There is no command called nope")
	f.expect(3, "!kick 4 reason", "refused", "tellraw 3 The kick command needs the Moderator rank")
	f.expect(3, "!help kick", "refused", "No command matches kick")
	f.expect(2, "!help kick", "done", "tellraw 2 !kick <player> <reason>|tellraw 2 Kick a player")
	f.expect(3, "!admins", "done", "Owner (Owner)")
	f.expect(3, "!rules", "done", "has not set any rules")
	f.save(func(d *Document) {
		d.Rules = []string{"Be kind", " "}
		d.Servers[0].Rules = []string{"Rust only"}
		d.Prefix = "."
		d.Commands = map[string]Override{"whoami": {Name: "me", Rank: 0}, "ping": {Name: "ping", Alias: "pi", Disabled: true}}
	})
	f.expect(3, "@rules", "done", "sayraw - Be kind|sayraw - Rust only")
	f.expect(3, ".me", "done", "You are Alice")
	f.expect(3, ".ping", "refused", "no command called ping")
	if !f.Hidden(".me") || f.Hidden("hello") {
		t.Fatal("prefix is not hidden from public chat")
	}
	f.expect(2, ".mask", "done", "hidden")
	if _, sent := f.says(3, ".admins"); strings.Contains(sent, "Admin (") {
		t.Fatal("masked staff listed", sent)
	}
	f.expect(2, ".runas alice me", "done", "tellraw 2 You are Alice")
	f.expect(2, ".runas alice report owner spam", "refused", "Only information commands")
	f.expect(2, ".runas owner me", "refused", "higher rank than Owner")
	f.expect(2, ".list", "done", "#3 Alice")
	f.expect(2, ".alias alice", "done", "Alice used: Alice")
	f.expect(2, ".find ali", "done", "Alison, @d4")
	f.expect(3, ".nextmap", "done", "The next map is Terminal with Team Deathmatch")
	f.expect(2, ".uptime", "done", "HiveOps has been running for 1 minute")
	f.expect(2, ".usage", "done", "MB of memory")
}

func TestStaffCommandsActAndRespectRank(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	ctx := context.Background()
	f.expect(2, "!kick ali spam", "refused", "Several players match")
	f.expect(2, "!kick alice", "refused", "Usage: !kick <player> <reason>")
	f.expect(2, "!kick owner spam", "refused", "higher rank than Owner")
	f.expect(2, "!kick admin spam", "refused", "on yourself")
	f.expect(2, "!kick zed spam", "refused", "No player here matches zed")
	f.expect(2, "!flag alice odd aim", "done", "Flagged Alice: odd aim")
	f.expect(2, "!flag alice again", "refused", "already flagged")
	f.expect(2, "!flagged", "done", "Flagged: #3 Alice (odd aim)")
	f.expect(2, "!unflag alice", "done", "Unflagged Alice")
	f.expect(2, "!mute alice shouting", "done", "Muting Alice")
	f.expect(3, "!pm alison hi", "refused", "while you are muted")
	f.expect(2, "!muteinfo alice", "done", "Alice is muted until it is lifted by Admin: shouting")
	f.expect(2, "!unmute alice", "done", "Unmuting Alice")
	f.expect(2, "!unmute alice", "refused", "is not muted here")
	f.expect(3, "!pm alison hi there", "done", "tellraw 4 Private message from Alice: hi there|tellraw 3 Message sent")
	f.expect(2, "!warn alice language", "done", "Warned Alice")
	f.expect(5, "!warnclear alice", "done", "Withdrew the warnings of Alice")
	f.expect(2, "!tempban alice 45d x", "refused", "30 days")
	if state, _ := f.says(2, "!tempban alice 2h cheating"); state != "done: Banning Alice for 2 hours" {
		t.Fatal(state)
	}
	f.eventually(`clientkick 3 "You are temporarily banned`)
	f.expect(2, "!baninfo alice", "done", "Alice is banned for another 2 hours by Admin: cheating")
	f.expect(2, "!unban @c3 appealed", "done", "Unbanned Alice")
	f.expect(2, "!setlevel alison moderator", "refused", "needs the Owner rank")
	f.expect(1, "!setlevel alison owner", "refused", "only be given on the website")
	f.expect(1, "!setlevel alison moderator", "done", "Alison is now Moderator on all servers")
	if held, err := f.store.PlayerRank(ctx, "b", id("d4")); err != nil || held.Level != database.RankModerator {
		t.Fatal(held, err)
	}
	f.expect(4, "!kick trusty spam", "done", "Kicking Trusty")
	f.expect(4, "!kick admin spam", "refused", "higher rank than Admin")
	f.expect(1, "!prune", "done", "Removed 0 ranks")
	if _, err := f.store.DB.Exec(`UPDATE player_observations SET observed_at=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DB.Exec(`UPDATE player_ranks SET updated_at=1`); err != nil {
		t.Fatal(err)
	}
	f.expect(1, "!prune 7", "done", "Removed")
	if held, _ := f.store.PlayerRank(ctx, "a", id("e5")); held.Level != 0 {
		t.Fatal("inactive rank kept", held)
	}
	if held, _ := f.store.PlayerRank(ctx, "a", id("b2")); held.Level != database.RankSeniorAdmin {
		t.Fatal("senior rank pruned", held)
	}
}

func TestOfflineMessages(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	reported := make(chan database.Report, 1)
	f.onReport = func(v database.Report) { reported <- v }
	f.expect(3, "!om zed hi", "refused", "needs the Moderator rank")
	f.expect(2, "!om alice hi", "refused", "Alice is here now. Use !privatemessage")
	f.expect(3, "!rm", "done", "no unread messages")
	f.peer.mu.Lock()
	delete(f.peer.slots, 3)
	f.peer.mu.Unlock()
	f.play("0:03 Q;c3;3;Alice")
	long := strings.TrimSpace(strings.Repeat("word ", 80))
	f.expect(2, "!om @c3 Match on Friday", "done", "tellraw 2 Alice can read your message")
	f.expect(2, "!om @c3 "+long, "done", "can read your message")
	page, err := f.store.ChatCommands(context.Background(), f.owner, "", 1, 100)
	if err != nil || strings.Contains(fmt.Sprint(page.Items), "Friday") {
		t.Fatal("message text in the command record", err)
	}
	f.peer.mu.Lock()
	f.peer.slots[3] = [2]string{"c3", "Alice"}
	f.peer.mu.Unlock()
	f.play("0:04 J;c3;3;Alice")
	_, sent := f.says(3, "!rm")
	if !strings.Contains(sent, "Message 1 of 2 from Admin") || !strings.Contains(sent, "tellraw 3 Match on Friday") || strings.Count(sent, "word") != 80 {
		t.Fatal(sent)
	}
	f.expect(3, "!rm", "done", "no unread messages")
	f.expect(3, "!report alison spam", "done", "Thank you")
	if v := <-reported; v.ServerID != "a" || v.TargetName != "Alison" || v.Reason != "spam" {
		t.Fatal(v)
	}
	for _, text := range []string{"", "short", long, strings.Repeat("é", 300), "a " + strings.Repeat("x", 500) + " b"} {
		got := ""
		for _, line := range wrap(text) {
			if len(line) > lineLimit || !utf8.ValidString(line) {
				t.Fatal(line)
			}
			got += line
		}
		if strings.ReplaceAll(got, " ", "") != strings.ReplaceAll(text, " ", "") {
			t.Fatal("text lost", text)
		}
	}
}

func TestServerCommands(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	f.expect(2, "!fr", "done", "sayraw Admin is restarting the map|fast_restart")
	f.expect(2, "!maprotate", "done", "sayraw The map is about to change|map_rotate")
	f.expect(2, "!map term", "done", "Changing the map to Terminal|map mp_terminal")
	f.expect(2, "!map mp_custom_1", "done", "map mp_custom_1")
	f.expect(2, "!map crash; quit", "refused", "Unknown map")
	f.expect(2, "!map tropical", "refused", "Several match")
	f.expect(2, `!mag "Scrapyard" "free for all"`, "done", "set g_gametype dm|map mp_boneyard")
	f.expect(2, `!say hi "all"; quit`, "done", "sayraw Admin: hi all quit")
	f.expect(2, "!sayall hello", "done: Announced here and on 0", "sayraw Admin: hello")
	f.expect(2, "!pma hello", "done", "tellraw 1 Staff message from Admin: hello")
	f.expect(2, "!quit", "refused", "needs the Owner rank")
	f.expect(1, "!restart", "done", "HiveOps is restarting")
	if restart := <-f.stops; !restart {
		t.Fatal("restart asked to stop")
	}
	f.peer.mu.Lock()
	f.peer.silent = "fast_restart"
	f.peer.mu.Unlock()
	f.expect(2, "!fr", "uncertain", "fast_restart")
	// A slot that now holds somebody else must not lend them the issuer's rank.
	f.peer.mu.Lock()
	f.peer.silent, f.peer.slots[6] = "", [2]string{"c3", "Alice"}
	delete(f.peer.slots, 3)
	f.peer.mu.Unlock()
	f.Live(ingestion.Line{EventID: "stale", ServerID: "a", Kind: "chat", GUID: "a1", Name: "Owner", Slot: 6, Message: "!quit", ObservedAt: now()})
	for range 200 {
		time.Sleep(5 * time.Millisecond)
		page, _ := f.store.ChatCommands(context.Background(), f.owner, "a", 1, 1)
		if page.Items[0].EventID == "stale" && page.Items[0].State != "running" {
			if page.Items[0].State != "failed" {
				t.Fatal(page.Items[0])
			}
			break
		}
	}
	if len(f.stops) != 0 {
		t.Fatal("stale slot stopped HiveOps")
	}
}

func TestReportsAndAutomaticBan(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	ctx := context.Background()
	f.expect(3, "!report alison camping again", "refused", "Camping")
	f.expect(3, "!report alice me", "refused", "yourself")
	f.expect(3, "!report alison aimbot", "done", "Report: Alice reported Alison for aimbot")
	f.expect(3, "!report alison aimbot", "refused", "already reported")
	f.expect(2, "!reports", "done", "tellraw 2 Alice reported Alison for aimbot")
	page, err := f.store.Reports(ctx, f.owner, "a", true, 1, 10)
	if err != nil || page.Total != 1 || !page.Items[0].CanClear {
		t.Fatal(page, err)
	}
	if _, err = f.store.Reports(ctx, database.User{ID: "staff", Role: "moderator"}, "", true, 1, 10); err != nil {
		t.Fatal(err)
	}
	if err = f.store.ClearReport(ctx, database.User{ID: "staff", Username: "staff", Role: "moderator"}, page.Items[0].ID, now()); err == nil {
		t.Fatal("cleared without access")
	}
	f.expect(2, "!reports clear", "done", "Cleared 1 reports")
	f.save(func(d *Document) { d.Reports = ReportRule{true, "tempban", 2, 60} })
	f.expect(3, "!report alison aimbot", "done: Reported Alison", "Thank you")
	f.expect(5, "!report alison aimbot", "done: Reported Alison, who was then banned", "Thank you")
	f.eventually(`clientkick 4 "You are temporarily banned`)
	if _, total, _ := f.store.OpenReports(ctx, "a", 5); total != 0 {
		t.Fatal("reports left open", total)
	}
	f.expect(3, "!report owner x", "done", "Thank you")
	f.expect(5, "!report owner x", "done: Reported Owner", "Thank you")
	if _, banned, _ := f.store.StandingPenalty(ctx, "a", id("a1"), "ban", now()); banned {
		t.Fatal("staff banned by the report rule")
	}
}

func TestLoginCodes(t *testing.T) {
	t.Parallel()
	f := setup(t, false)
	ctx := context.Background()
	f.save(func(d *Document) { d.RequireLogin, d.WebsiteCodes = true, true })
	f.expect(2, "!list", "refused", "Log in first")
	f.expect(2, "!whoami", "done", "Senior Admin")
	if _, _, err := f.GameCode(ctx, "staff"); err != ErrNotLinked {
		t.Fatal(err)
	}
	if err := f.store.LinkAccount(ctx, "staff", "staff", id("b2"), now()); err == nil {
		t.Fatal("staff linked themselves")
	}
	if err := f.store.LinkAccount(ctx, "owner", "staff", id("b2"), now()); err != nil {
		t.Fatal(err)
	}
	value, _, err := f.GameCode(ctx, "staff")
	if err != nil {
		t.Fatal(err)
	}
	f.expect(5, "!login "+value, "refused", "wrong or has expired")
	f.expect(2, "!login nope", "refused", "wrong or has expired")
	f.expect(2, "!login "+strings.ToLower(value), "done", "You are logged in")
	f.expect(2, "!list", "done", "Players:")
	f.expect(2, "!rt", "done", "Sign in as staff with the code ")
	_, sent := f.says(2, "!requesttoken")
	code := regexp.MustCompile(`code ([A-Z0-9]{8})\.`).FindStringSubmatch(sent)[1]
	staff, err := f.store.LinkedUser(ctx, id("b2"))
	if err != nil {
		t.Fatal(err)
	}
	if f.RedeemWebsiteCode(database.User{ID: "owner", Role: "owner"}, code) || f.RedeemWebsiteCode(staff, "WRONG") || !f.RedeemWebsiteCode(staff, code) || f.RedeemWebsiteCode(staff, code) {
		t.Fatal("website code rules")
	}
	page, err := f.store.ChatCommands(ctx, f.owner, "", 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range page.Items {
		if strings.Contains(v.Arguments+v.Detail, value) || strings.Contains(v.Arguments+v.Detail, code) {
			t.Fatal("a code was stored", v)
		}
	}
	f.Live(ingestion.Line{ServerID: "a", Kind: "quit", GUID: "B2", Slot: 2})
	f.expect(2, "!list", "refused", "Log in first")
	f.logIn("a", "b2")
	f.Gap("a")
	f.expect(2, "!list", "refused", "Log in first")
}

func TestShadowOffAndRepeats(t *testing.T) {
	t.Parallel()
	f := setup(t, true)
	state, sent := f.says(1, "!quit")
	if !strings.HasPrefix(state, "shadow") || sent != "" || len(f.stops) != 0 {
		t.Fatal(state, sent)
	}
	f = setup(t, false)
	line := ingestion.Line{EventID: "same", ServerID: "a", Kind: "chat", GUID: "c3", Name: "Alice", Slot: 3, Message: "!whoami", ObservedAt: now()}
	f.Live(line)
	f.eventually("You are Alice")
	f.Live(line)
	time.Sleep(50 * time.Millisecond)
	if again := f.peer.take(); again != "" {
		t.Fatal("one line ran twice", again)
	}
	for i := range 20 {
		line.EventID = fmt.Sprint("flood-", i)
		f.Live(line)
	}
	time.Sleep(200 * time.Millisecond)
	page, err := f.store.ChatCommands(context.Background(), f.owner, "", 1, 100)
	if err != nil || page.Total > burst+1 {
		t.Fatal("flood accepted", page.Total, err)
	}
	f.save(func(d *Document) { d.Servers[0].Enabled = false })
	line.EventID = "off"
	f.Live(line)
	time.Sleep(50 * time.Millisecond)
	if len(f.lines) != 0 || f.peer.take() != "" && page.Total == 0 {
		t.Fatal("disabled server answered")
	}
}

func TestSettingsRules(t *testing.T) {
	t.Parallel()
	servers := []database.ChatServer{{ServerID: "a"}}
	for name, change := range map[string]func(*Settings){
		"letters":   func(s *Settings) { s.Prefix = "a" },
		"overlap":   func(s *Settings) { s.BroadcastPrefix = "!!" },
		"injection": func(s *Settings) { s.Prefix = ";" },
		"clash":     func(s *Settings) { s.Commands["kick"] = Override{Name: "ban", Rank: 3} },
		"fixed":     func(s *Settings) { s.Commands["quit"] = Override{Name: "quit", Rank: 0} },
		"unknown":   func(s *Settings) { s.Commands["nope"] = Override{Name: "x"} },
		"rank":      func(s *Settings) { s.Commands["kick"] = Override{Name: "kick", Rank: 1} },
		"threshold": func(s *Settings) { s.Reports.Threshold = 1 },
		"rule":      func(s *Settings) { s.Rules = []string{"a\nb"} },
	} {
		v := defaults()
		change(&v)
		if _, err := compile(v, servers); err == nil {
			t.Fatal(name, "accepted")
		}
	}
	if _, err := compile(defaults(), servers); err != nil {
		t.Fatal(err)
	}
}
