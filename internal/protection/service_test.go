package protection

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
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

type row struct{ guid, name, address string }

// peer is a loopback stand-in for one game server.
type peer struct {
	conn  net.PacketConn
	mu    sync.Mutex
	slots map[int]row
	got   []string
}

var kicked = regexp.MustCompile(`^clientkick (\d+) "([^"]*)"$`)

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
			reply = "map: mp_rust\nnum score ping guid name lastmsg address qport rate\n"
			for slot, v := range p.slots {
				reply += fmt.Sprintf("%d 0 50 %s %s 0 %s 1 25000\n", slot, v.guid, v.name, v.address)
			}
		} else {
			p.got = append(p.got, command)
			if m := kicked.FindStringSubmatch(command); m != nil {
				slot, _ := strconv.Atoi(m[1])
				delete(p.slots, slot)
			}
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

type fixture struct {
	*Service
	t       *testing.T
	peer    *peer
	manager *moderation.Manager
	owner   database.User
	seq     int
	slots   int
}

func id(guid string) string { return identity.ID("iw4x", guid) }

// setup starts a service whose settings the test chose beforehand.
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
	manager, err := moderation.New(ctx, store, engine, shadow, log)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, store, shadow, log)
	if err != nil {
		t.Fatal(err)
	}
	s.tick, s.poll, s.settle, s.retry = 5*time.Millisecond, 60*time.Millisecond, time.Millisecond, time.Second
	f := &fixture{Service: s, t: t, peer: p, manager: manager, owner: database.User{ID: "owner", Username: "owner", Role: "owner"}, slots: 18}
	s.Attach(engine, manager, Options{MaxClients: func(string) int { return f.slots }, Command: func(m string) bool { return strings.HasPrefix(m, "!") }})
	overview, err := s.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	overview.Settings.Servers[0].Enabled = true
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
	if kind, guid := map[string]string{"PlayerConnected": "join", "PlayerDisconnected": "quit"}[r.Kind], r.Fields["guid"]; kind != "" {
		f.Live(ingestion.Line{ServerID: "a", Kind: kind, GUID: guid, Name: r.Fields["name"]})
	}
}

// joins puts a player on the server first and then into the log.
func (f *fixture) joins(slot int, guid, name, address string) {
	f.t.Helper()
	f.peer.mu.Lock()
	f.peer.slots[slot] = row{guid, name, address + ":28960"}
	f.peer.mu.Unlock()
	f.play(fmt.Sprintf("0:01 J;%s;%d;%s", guid, slot, name))
}
func (f *fixture) leaves(slot int, guid, name string) {
	f.t.Helper()
	f.peer.mu.Lock()
	delete(f.peer.slots, slot)
	f.peer.mu.Unlock()
	f.play(fmt.Sprintf("0:01 Q;%s;%d;%s", guid, slot, name))
}

func (f *fixture) events() []database.ProtectionEvent {
	f.t.Helper()
	page, err := f.store.ProtectionEvents(context.Background(), f.owner, "", 1, 100)
	if err != nil {
		f.t.Fatal(err)
	}
	return page.Items
}

// expect waits for one finished record and returns it.
func (f *fixture) expect(guid, rule, state string) database.ProtectionEvent {
	f.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		for _, v := range f.events() {
			if v.PlayerID == id(guid) && v.Rule == rule && v.State == state {
				return v
			}
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("no %s/%s for %s: %+v sent %q health %+v", rule, state, guid, f.events(), f.peer.sent(), f.health)
		}
	}
}

// quiet waits for several complete polls and requires that nothing new happened.
func (f *fixture) quiet(events int) {
	f.t.Helper()
	time.Sleep(6 * f.poll)
	if got := f.events(); len(got) != events {
		f.t.Fatalf("unexpected activity: %+v sent %q", got, f.peer.sent())
	}
}
func (f *fixture) ban(guid, server string) database.Penalty {
	f.t.Helper()
	p, _, err := f.store.CreatePenalty(context.Background(), f.owner, database.PenaltyRequest{PlayerID: id(guid), ServerID: server, AllServers: server == "", Kind: "ban", Reason: "Fixture", Confirm: true}, time.Now().UnixMilli())
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func TestEvasionLinksAndUnlinking(t *testing.T) {
	f := setup(t, false, func(d *Document) { d.Addresses.Record, d.Evasion.Enabled = true, true })
	f.start()
	ctx := context.Background()
	f.joins(1, "aa11", "Banned", "203.0.113.5")
	f.joins(2, "cc33", "Bystander", "198.51.100.7")
	f.joins(6, "dd44", "Lan", "192.168.1.9")
	f.joins(7, "dd45", "LanToo", "192.168.1.9")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		v, err := f.store.PlayerConnections(ctx, f.owner, id("aa11"), time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Addresses) == 1 && v.Addresses[0].Address == "203.0.113.5" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("address not recorded", v)
		}
	}
	time.Sleep(3 * f.poll)
	f.leaves(1, "aa11", "Banned")
	f.ban("aa11", "a")
	lan := f.ban("dd44", "a")
	// A second identity from the same address is removed with the ban's own text.
	f.joins(3, "bb22", "Again", "203.0.113.5")
	event := f.expect("bb22", RuleEvasion, "confirmed")
	if !strings.Contains(event.Detail, "Banned") || !slices.Contains(f.peer.sent(), `clientkick 3 "You are permanently banned. Reason: Fixture"`) {
		t.Fatal(event, f.peer.sent())
	}
	// It stays covered from a new address. Private addresses never link anybody.
	f.play("0:02 Q;bb22;3;Again")
	f.joins(4, "bb22", "Again", "198.51.100.200")
	for deadline := time.Now().Add(5 * time.Second); len(f.events()) < 2 || f.events()[0].State == "pending"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("linked identity came back", f.events())
		}
	}
	v, err := f.store.PlayerConnections(ctx, f.owner, id("bb22"), time.Now().UnixMilli())
	if err != nil || len(v.Bans) != 1 || len(v.Related) != 1 || v.Related[0].Name != "Banned" {
		t.Fatal(v, err)
	}
	if other, err := f.store.PlayerConnections(ctx, f.owner, id("dd45"), time.Now().UnixMilli()); err != nil || len(other.Bans) != 0 || lan.ID == "" {
		t.Fatal("private address linked", other, err)
	}
	// Unlinking lets the player in; the original ban stands.
	if err = f.store.SetExemption(ctx, f.owner, "a", id("bb22"), database.ExemptLink, true, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.play("0:03 Q;bb22;4;Again")
	f.joins(5, "bb22", "Again", "203.0.113.5")
	f.quiet(2)
	if _, banned, err := f.store.StandingPenalty(ctx, "a", id("aa11"), "ban", time.Now().UnixMilli()); err != nil || !banned {
		t.Fatal("unlinking lifted the real ban", err)
	}
	// Addresses never reach command history or events.
	var n int
	if err = f.store.DB.QueryRow(`SELECT COUNT(*) FROM rcon_commands WHERE detail LIKE '%203.0%' OR detail LIKE '%198.51%'`).Scan(&n); err != nil || n != 0 {
		t.Fatal("address in command history", n, err)
	}
}

func TestAllServerBanHidesNameAndOldAddressesExpire(t *testing.T) {
	f := setup(t, false, func(d *Document) {
		d.Addresses.Record, d.Evasion.Enabled, d.Evasion.MatchDays = true, true, 7
	})
	ctx, now := context.Background(), time.Now()
	f.play("0:01 J;aa11;1;Banned")
	f.play("0:01 Q;aa11;1;Banned")
	f.play("0:01 J;ee55;2;Former")
	f.play("0:01 Q;ee55;2;Former")
	for guid, v := range map[string]struct {
		address string
		at      time.Time
	}{"aa11": {"203.0.113.5", now}, "ee55": {"203.0.113.77", now.AddDate(0, 0, -8)}} {
		if err := f.store.RecordAddresses(ctx, "b", map[string]netip.Addr{id(guid): netip.MustParseAddr(v.address)}, v.at.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		f.ban(guid, "")
	}
	f.start()
	f.joins(3, "bb22", "New", "203.0.113.5")
	f.joins(4, "cc33", "NextCustomer", "203.0.113.77")
	if event := f.expect("bb22", RuleEvasion, "confirmed"); strings.Contains(event.Detail, "aa11") || strings.Contains(event.Detail, "Banned") {
		t.Fatal("all-server identity leaked", event)
	}
	f.quiet(1)
}

func TestNamesRangesAndTrust(t *testing.T) {
	f := setup(t, false, func(d *Document) { d.Names.Enabled = true })
	ctx := context.Background()
	if err := f.store.AddAddressBan(ctx, f.owner, "a", "198.51.100.77/24", "Fixture", 1); err != nil {
		t.Fatal(err)
	}
	f.play("0:01 J;ff66;9;xx")
	if err := f.store.SetRank(ctx, "owner", database.RankRequest{PlayerID: id("ff66"), ServerID: "a", Rank: database.RankTrusted}, 1); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.joins(9, "ff66", "xx", "198.51.100.1")
	f.joins(1, "aa11", "a^1 b", "203.0.113.5")
	f.joins(2, "bb22", "unknown soldier", "203.0.113.6")
	f.joins(3, "cc33", "Fine", "198.51.100.200")
	f.joins(4, "dd44", "Welcome", "198.51.101.1")
	f.joins(5, "ee55", "bad\x02name", "198.51.101.2")
	for guid, rule := range map[string]string{"aa11": RuleName, "bb22": RuleName, "cc33": RuleRange, "ee55": RuleName} {
		f.expect(guid, rule, "confirmed")
	}
	f.quiet(4)
	bans, err := f.store.AddressBans(ctx, f.owner)
	if err != nil || len(bans) != 1 || bans[0].Network != "198.51.100.0/24" {
		t.Fatal(bans, err)
	}
}

func TestReservedSlotsKeepExistingPlayers(t *testing.T) {
	f := setup(t, false, func(d *Document) { d.Servers[0].ReservedSlots = 2 })
	f.slots = 5
	for i, guid := range []string{"a001", "a002", "a003", "a004"} {
		f.joins(i, guid, "Player"+guid, "203.0.113.5")
	}
	// They were here before this HiveOps start, so they keep their places.
	f.started = time.Now().Add(time.Hour).UnixMilli()
	f.joins(16, "bot1", "Robot", "203.0.113.5")
	f.start()
	time.Sleep(3 * f.poll)
	f.quiet(0)
	f.joins(8, "a005", "Newcomer", "203.0.113.5")
	f.expect("a005", RuleReserved, "confirmed")
	f.quiet(1)
	f.leaves(3, "a004", "Playera004")
	f.leaves(2, "a003", "Playera003")
	f.play("0:02 Q;a005;8;Newcomer")
	f.joins(9, "a005", "Newcomer", "203.0.113.5")
	f.quiet(1)
}

func TestVPNListAndService(t *testing.T) {
	var asked sync.Map
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := r.URL.Query().Get("ip")
		if agent := r.Header.Get("User-Agent"); agent != "HiveOps" || r.Header.Get("Referer") != "" || r.Header.Get("From") != "" || len(r.URL.Query()) != 1 {
			t.Errorf("the request says more than it should: %q %v", r.URL.RawQuery, r.Header)
		}
		n, _ := asked.LoadOrStore(ip, new(int))
		*n.(*int)++
		switch ip {
		case "203.0.113.5", "203.0.113.6":
			io.WriteString(w, `{"success":true,"proxy":true}`)
		case "203.0.113.9":
			w.WriteHeader(500)
		default:
			io.WriteString(w, `{"success":true,"proxy":false}`)
		}
	}))
	defer service.Close()
	f := setup(t, false, func(d *Document) { d.VPN = VPNXDefcon })
	f.lookup = xdefcon(service.Client(), service.URL)
	f.quota.tokens = lookupBurst
	f.play("0:01 J;bb22;2;Allowed")
	if err := f.store.SetExemption(context.Background(), f.owner, "a", id("bb22"), database.ExemptVPN, true, 1); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.joins(1, "aa11", "Hidden", "203.0.113.5")
	f.joins(2, "bb22", "Allowed", "203.0.113.6")
	f.joins(3, "cc33", "Broken", "203.0.113.9")
	f.joins(4, "dd44", "Local", "10.0.0.4")
	f.expect("aa11", RuleVPN, "confirmed")
	f.quiet(1)
	asked.Range(func(ip, n any) bool {
		if *n.(*int) != 1 || ip == "10.0.0.4" {
			t.Errorf("%v was looked up %d times", ip, *n.(*int))
		}
		return true
	})
	// Errors must not carry the address.
	dead := xdefcon(&http.Client{Timeout: time.Second}, "http://127.0.0.1:1/")
	if _, err := dead(context.Background(), netip.MustParseAddr("203.0.113.5")); err == nil || strings.Contains(err.Error(), "203") {
		t.Fatal(err)
	}
	list, err := readRanges(strings.NewReader("\ufeff# list\n203.0.113.0/25 ; provider\n203.0.113.64/26\n198.51.100.9\n2001:db8::/32\n0.0.0.0/8\n255.255.255.0/24\n"))
	if err != nil || len(list.spans) != 4 {
		t.Fatal(list, err)
	}
	for ip, want := range map[string]bool{"203.0.113.127": true, "203.0.113.128": false, "198.51.100.9": true, "198.51.100.10": false, "0.1.2.3": true, "1.0.0.0": false, "255.255.255.255": true} {
		if list.Contains(netip.MustParseAddr(ip)) != want {
			t.Fatal(ip, !want)
		}
	}
	if _, err = readRanges(strings.NewReader("203.0.113.0/24\nnonsense")); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatal(err)
	}
}

func TestLanguageWarnsThenKicks(t *testing.T) {
	f := setup(t, false, func(d *Document) { d.Language.Enabled, d.Language.Words = true, []string{`b[a4]dword`} })
	f.start()
	f.joins(1, "aa11", "Talker", "203.0.113.5")
	say := func(text string) {
		f.Live(ingestion.Line{ServerID: "a", Kind: "chat", GUID: "aa11", Name: "Talker", Message: text})
	}
	say("hello")
	say("!report x badword")
	say("B^14dword")
	say("badword")
	f.expect("aa11", RuleLanguage, "recorded")
	say("badword")
	for deadline := time.Now().Add(5 * time.Second); !slices.ContainsFunc(f.peer.sent(), func(v string) bool { return strings.HasPrefix(v, "clientkick 1 ") }); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(f.events(), f.peer.sent())
		}
	}
	page, err := f.store.Penalties(context.Background(), f.owner, "a", id("aa11"), "", false, 1, 10, time.Now().UnixMilli())
	if err != nil || page.Total != 3 || page.Items[0].Kind != "kick" || !page.Items[0].Automatic {
		t.Fatal(page, err)
	}
	// The count starts again with a new connection, and names are checked too.
	f.play("0:02 Q;aa11;1;Talker")
	f.joins(2, "aa11", "Talker", "203.0.113.5")
	say("badword")
	f.joins(3, "bb22", "xBadWordx", "203.0.113.6")
	f.expect("bb22", RuleLanguage, "confirmed")
	f.quiet(5)
	if got := f.events(); got[0].State == "failed" || got[1].State == "failed" {
		t.Fatal(got)
	}
}

func TestShadowOnlyRecords(t *testing.T) {
	f := setup(t, true, func(d *Document) {
		d.Names.Enabled, d.Addresses.Record, d.Evasion.Enabled, d.AnnounceBans = true, true, true, true
		d.Language.Enabled, d.Language.Words = true, []string{"badword"}
	})
	f.start()
	f.joins(1, "aa11", "xx", "203.0.113.5")
	f.expect("aa11", RuleName, "shadow")
	f.Live(ingestion.Line{ServerID: "a", Kind: "chat", GUID: "aa11", Name: "xx", Message: "badword"})
	f.expect("aa11", RuleLanguage, "shadow")
	if _, err := f.manager.Issue(context.Background(), f.owner, database.PenaltyRequest{PlayerID: id("aa11"), ServerID: "a", Kind: "ban", Reason: "Fixture", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	f.quiet(2)
	if got := f.peer.sent(); len(got) != 0 {
		t.Fatal("shadow mode sent commands", got)
	}
	page, err := f.store.Penalties(context.Background(), f.owner, "a", id("aa11"), "", false, 1, 10, time.Now().UnixMilli())
	if err != nil || page.Total != 1 {
		t.Fatal("shadow mode recorded automatic penalties", page, err)
	}
}

func TestBanAnnouncement(t *testing.T) {
	f := setup(t, false, func(d *Document) { d.AnnounceBans = true })
	f.start()
	f.joins(1, "aa11", "^1Red;quit", "203.0.113.5")
	for _, kind := range []string{"tempban", "ban"} {
		v := database.PenaltyRequest{PlayerID: id("aa11"), ServerID: "a", Kind: kind, Reason: "Fixture", Confirm: true}
		if kind == "tempban" {
			v.DurationMinutes = 5
		}
		if _, err := f.manager.Issue(context.Background(), f.owner, v); err != nil {
			t.Fatal(err)
		}
	}
	says := func() (n int) {
		for _, v := range f.peer.sent() {
			if strings.HasPrefix(v, "sayraw ") {
				if v != "sayraw Redquit has been banned" && v != "sayraw Red has been banned" {
					t.Fatal(v)
				}
				n++
			}
		}
		return n
	}
	for deadline := time.Now().Add(5 * time.Second); says() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no announcement", f.peer.sent())
		}
	}
	time.Sleep(50 * time.Millisecond)
	if says() != 1 {
		t.Fatal("temporary ban announced", f.peer.sent())
	}
}

func TestSettingsAreChecked(t *testing.T) {
	f := setup(t, true, func(*Document) {})
	defer f.engine.Close()
	fresh, err := decode("")
	if err != nil || fresh.Addresses.Record || fresh.Evasion.Enabled || fresh.Names.Enabled || fresh.Language.Enabled || fresh.VPN != VPNOff || fresh.AnnounceBans {
		t.Fatal("something is on by default", fresh, err)
	}
	for name, change := range map[string]func(*Document){
		"evasion without history": func(d *Document) { d.Evasion.Enabled = true },
		"match beyond retention":  func(d *Document) { d.Evasion.MatchDays = 91 },
		"empty word list":         func(d *Document) { d.Language.Enabled = true },
		"match-all pattern":       func(d *Document) { d.Names.Blocked = []string{".*"} },
		"broken pattern":          func(d *Document) { d.Names.Blocked = []string{"("} },
		"unknown vpn mode":        func(d *Document) { d.VPN = "other" },
		"list without file":       func(d *Document) { d.VPN = VPNList },
		"too many slots":          func(d *Document) { d.Servers[0].ReservedSlots = 33 },
		"unknown server":          func(d *Document) { d.Servers[0].ServerID = "zz" },
	} {
		v, err := f.Overview(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		change(&v.Settings)
		if err = f.Save(context.Background(), "owner", v.Settings); !errors.Is(err, ErrSettings) {
			t.Error(name, err)
		}
	}
	v, _ := f.Overview(context.Background())
	if err = f.Save(context.Background(), "nobody", v.Settings); !errors.Is(err, database.ErrAccessDenied) {
		t.Fatal(err)
	}
}
