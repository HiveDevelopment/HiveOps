package moderation

import (
	"context"
	"errors"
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

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

const header = "map: mp_rust\nnum score ping guid name lastmsg address qport rate\n"

// peer is a loopback game server that understands only the commands under test.
type peer struct {
	conn   net.PacketConn
	mu     sync.Mutex
	slots  map[int]string
	got    []string
	ignore bool
	silent bool
}

var kickPattern = regexp.MustCompile(`^clientkick (\d+) "([^"]*)"$`)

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
			reply = header
			for slot, guid := range p.slots {
				reply += fmt.Sprintf("%d 0 50 %s Somebody 0 192.0.2.1:28960 1 25000\n", slot, guid)
			}
			// Two bots sharing one identifier must not prevent moderation.
			reply += "16 0 0 0000000000000000 Bot 0 loopback 1 25000\n17 0 0 0000000000000000 Bot 0 loopback 1 25000\n"
		} else if m := kickPattern.FindStringSubmatch(command); m != nil && !p.ignore {
			slot, _ := strconv.Atoi(m[1])
			delete(p.slots, slot)
		}
		answer := !(p.silent && command == "status" && len(p.got) > 1)
		p.mu.Unlock()
		if answer {
			p.conn.WriteTo([]byte("\xff\xff\xff\xffprint\n"+reply), from)
		}
	}
}
func (p *peer) set(slots map[int]string) { p.mu.Lock(); p.slots = slots; p.got = nil; p.mu.Unlock() }
func (p *peer) commands() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.got...)
}

type fixture struct {
	*Manager
	store  *database.Store
	engine *rcon.Engine
	peer   *peer
	owner  database.User
	seq    int
}

func setup(t *testing.T, shadow bool) *fixture {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{Provider: "sqlite", DataDir: t.TempDir(), Shadow: shadow, CredentialKey: make([]byte, 32), RCONInterval: 5 * time.Millisecond, RCONTimeout: 300 * time.Millisecond}
	s, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &peer{conn: conn, slots: map[int]string{}}
	go p.run()
	t.Cleanup(func() { conn.Close() })
	for _, role := range []string{"owner", "admin", "moderator", "viewer"} {
		if _, err = s.DB.Exec(`INSERT INTO users VALUES (?,?,'unused',?,1)`, role, role, role); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{"a", "b"} {
		port := conn.LocalAddr().(*net.UDPAddr).Port
		if i > 0 {
			port = 9
		}
		if _, err = s.DB.Exec(`INSERT INTO game_servers VALUES (?,?,'127.0.0.1',?,'iw4x',1)`, id, "Server "+id, port); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Source(ctx, "source-"+id, id); err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.Exec(`INSERT INTO log_streams VALUES (?,?,?,'fixture',1)`, id, id, "source-"+id); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e, err := rcon.New(ctx, s, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	if err = e.Configure(ctx, "a", "owner", rcon.ConfigureRequest{Transport: "legacy", Secret: "fixture-password", AcceptLegacy: true, AllowControl: true}); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, s, e, shadow, log)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{Manager: m, store: s, engine: e, peer: p, owner: database.User{ID: "owner", Username: "owner", Role: "owner"}}
}

// play collects log lines through the real parser, journal and projections.
func (f *fixture) play(t *testing.T, server string, lines ...string) {
	t.Helper()
	ctx := context.Background()
	cp, err := f.store.Source(ctx, "source-"+server, server)
	if err != nil {
		t.Fatal(err)
	}
	next, events := cp, []database.Event{}
	for _, line := range lines {
		r := ingestion.Parse([]byte(line))
		f.seq++
		id, at := fmt.Sprintf("event-%d", f.seq), time.Now().UnixMilli()
		events = append(events, database.Event{ID: id, ServerID: server, SourceID: cp.SourceID, Position: next.Position, Kind: r.Kind, Payload: r.JSON(), IngestedAt: at})
		next.Position++
	}
	if err = f.store.AppendEvents(ctx, cp, next, events); err != nil {
		t.Fatal(err)
	}
	for i, line := range lines {
		for guid, name := range identity.Observations(events[i].Kind, ingestion.Parse([]byte(line)).Fields) {
			if _, err = f.store.DB.Exec(`INSERT INTO player_observations VALUES (?,?,?,'iw4x',?,?,?,?)`, events[i].ID, identity.ID("iw4x", guid), server, guid, name, events[i].IngestedAt, f.seq-len(lines)+i); err != nil {
				t.Fatal(err)
			}
		}
	}
	for {
		n, err := f.store.ProjectPlayerSessions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}
func (f *fixture) issue(t *testing.T, kind, guid, server string) {
	t.Helper()
	request := database.PenaltyRequest{PlayerID: identity.ID("iw4x", guid), ServerID: server, AllServers: server == "", Kind: kind, Reason: `Fixture "reason"; quit`, Confirm: true}
	if kind == "tempban" {
		request.DurationMinutes = 90
	}
	if _, err := f.Issue(context.Background(), f.owner, request); err != nil {
		t.Fatal(kind, err)
	}
}
func (f *fixture) latest(t *testing.T, guid string) database.Penalty {
	t.Helper()
	page, err := f.store.Penalties(context.Background(), f.owner, "", identity.ID("iw4x", guid), "", false, 1, 100, time.Now().UnixMilli())
	if err != nil || len(page.Items) == 0 {
		t.Fatal("no penalty", err)
	}
	return page.Items[0]
}
func (f *fixture) settled(t *testing.T, guid, state string) database.Penalty {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p := f.latest(t, guid)
		if p.Delivery.State == state {
			return p
		}
		if time.Now().After(deadline) || p.Delivery.State != "pending" && p.Delivery.State != "none" {
			t.Fatalf("delivery is %q (%s), want %q; sent %q", p.Delivery.State, p.Delivery.Detail, state, f.peer.commands())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestKickUsesCurrentSlotAndConfirmsRemoval(t *testing.T) {
	f := setup(t, false)
	f.play(t, "a", `0:00 InitGame: \mapname\mp_rust`, "0:01 J;abc12345;0;Alice")
	// The log said slot 0; the server now says slot 7. Only status is trusted.
	f.peer.set(map[int]string{0: "def67890", 7: "ABC12345"})
	f.issue(t, "kick", "abc12345", "a")
	f.settled(t, "abc12345", "confirmed")
	got := f.peer.commands()
	if len(got) != 3 || got[0] != "status" || got[2] != "status" || got[1] != `clientkick 7 "You were kicked. Reason: Fixture reason quit"` {
		t.Fatalf("%q", got)
	}
	f.peer.set(map[int]string{0: "def67890"})
	f.issue(t, "kick", "abc12345", "a")
	f.settled(t, "abc12345", "not_connected")
	if got = f.peer.commands(); len(got) != 1 {
		t.Fatalf("absent player was acted on: %q", got)
	}
	f.peer.mu.Lock()
	f.peer.ignore = true
	f.peer.mu.Unlock()
	f.peer.set(map[int]string{3: "abc12345"})
	f.issue(t, "kick", "abc12345", "a")
	f.settled(t, "abc12345", "failed")
	f.peer.mu.Lock()
	f.peer.silent = true
	f.peer.mu.Unlock()
	f.peer.set(map[int]string{3: "abc12345"})
	f.issue(t, "kick", "abc12345", "a")
	f.settled(t, "abc12345", "uncertain")
}

func TestShadowRecordsWithoutSending(t *testing.T) {
	f := setup(t, true)
	f.play(t, "a", `0:00 InitGame: \mapname\mp_rust`, "0:01 J;abc12345;0;Alice")
	f.peer.set(map[int]string{0: "abc12345"})
	for _, kind := range []string{"warn", "kick", "tempban", "ban"} {
		f.issue(t, kind, "abc12345", "a")
		if p := f.latest(t, "abc12345"); p.Kind != kind || p.Delivery.State != "shadow" {
			t.Fatal(p)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	f.Run(ctx)
	if got := f.peer.commands(); len(got) != 0 {
		t.Fatalf("shadow mode sent %q", got)
	}
}

func TestBansAreEnforcedOnReturnUntilLifted(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	f.play(t, "a", `0:00 InitGame: \mapname\mp_rust`, "0:01 J;abc12345;0;Alice", "0:05 Q;abc12345;0;Alice")
	f.peer.set(map[int]string{})
	f.issue(t, "tempban", "abc12345", "a")
	f.settled(t, "abc12345", "not_connected")
	if err := f.enforce(ctx); err != nil || len(f.peer.commands()) != 1 {
		t.Fatal("acted without a connection", err)
	}
	f.peer.set(map[int]string{2: "abc12345"})
	f.play(t, "a", "0:10 J;abc12345;2;Alice", "0:11 J;def67890;3;Bystander")
	if err := f.enforce(ctx); err != nil {
		t.Fatal(err)
	}
	f.settled(t, "abc12345", "confirmed")
	if got := f.peer.commands(); len(got) != 3 || !strings.HasPrefix(got[1], `clientkick 2 "You are temporarily banned for another 90 minutes.`) {
		t.Fatalf("%q", got)
	}
	// Without a recorded quit the connection is rechecked, but nobody is kicked
	// and the confirmed removal is not downgraded.
	if _, err := f.store.DB.Exec(`UPDATE penalty_deliveries SET next_attempt_at=0`); err != nil {
		t.Fatal(err)
	}
	if err := f.enforce(ctx); err != nil {
		t.Fatal(err)
	}
	f.settled(t, "abc12345", "confirmed")
	if got := f.peer.commands(); len(got) != 4 || got[3] != "status" {
		t.Fatalf("%q", got)
	}
	// Lifting stops enforcement of the next connection.
	if err := f.store.LiftPenalty(ctx, f.owner, f.latest(t, "abc12345").ID, "Appeal", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.peer.set(map[int]string{2: "abc12345"})
	f.play(t, "a", "0:12 Q;abc12345;2;Alice", "0:20 J;abc12345;2;Alice")
	if err := f.enforce(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := f.peer.commands(); len(got) != 0 {
		t.Fatalf("lifted ban enforced: %q", got)
	}
	// An all-server ban issued now reaches the server where the player is.
	f.issue(t, "ban", "abc12345", "")
	if err := f.enforce(ctx); err != nil {
		t.Fatal(err)
	}
	if p := f.settled(t, "abc12345", "confirmed"); !p.AllServers || !p.Active || p.ExpiresAt != 0 {
		t.Fatal(p)
	}
}

func TestExpiredBanIsNotEnforced(t *testing.T) {
	f := setup(t, false)
	f.play(t, "a", `0:00 InitGame: \mapname\mp_rust`, "0:01 J;abc12345;0;Alice")
	f.issue(t, "tempban", "abc12345", "a")
	f.settled(t, "abc12345", "not_connected")
	if _, err := f.store.DB.Exec(`UPDATE player_penalties SET expires_at=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DB.Exec(`UPDATE penalty_deliveries SET next_attempt_at=0`); err != nil {
		t.Fatal(err)
	}
	f.peer.set(map[int]string{0: "abc12345"})
	if err := f.enforce(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := f.peer.commands(); len(got) != 0 || f.latest(t, "abc12345").Active {
		t.Fatalf("expired ban enforced: %q", got)
	}
}

func TestFourthWarningInOneConnectionKicks(t *testing.T) {
	f := setup(t, false)
	f.play(t, "a", `0:00 InitGame: \mapname\mp_rust`, "0:01 J;abc12345;0;Alice")
	f.peer.set(map[int]string{0: "abc12345"})
	for range 3 {
		f.issue(t, "warn", "abc12345", "a")
		f.settled(t, "abc12345", "sent")
	}
	if got := f.peer.commands(); len(got) != 3 || got[2] != "sayraw Warning (3 of 4) for Alice: Fixture reason quit" {
		t.Fatalf("%q", got)
	}
	// A withdrawn warning no longer counts.
	if err := f.store.LiftPenalty(context.Background(), f.owner, f.latest(t, "abc12345").ID, "Mistake", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.issue(t, "warn", "abc12345", "a")
	f.settled(t, "abc12345", "sent")
	f.issue(t, "warn", "abc12345", "a")
	deadline := time.Now().Add(5 * time.Second)
	for f.peerHas("abc12345") {
		if time.Now().After(deadline) {
			t.Fatalf("limit did not kick: %q", f.peer.commands())
		}
		time.Sleep(5 * time.Millisecond)
	}
	page, err := f.store.Penalties(context.Background(), f.owner, "a", "", "", false, 1, 100, time.Now().UnixMilli())
	if err != nil || page.Total != 6 {
		t.Fatal(page, err)
	}
	automatic := 0
	for _, p := range page.Items {
		if p.Automatic {
			automatic++
			if p.Kind != "kick" || p.ActorName != "HiveOps" {
				t.Fatal(p)
			}
		}
	}
	if automatic != 1 {
		t.Fatal("automatic kicks", automatic)
	}
}
func (f *fixture) peerHas(guid string) bool {
	f.peer.mu.Lock()
	defer f.peer.mu.Unlock()
	for _, v := range f.peer.slots {
		if v == guid {
			return true
		}
	}
	return false
}

func TestRolesGrantsAndUnsafeTargets(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	f.play(t, "a", `0:00 InitGame: \mapname\mp_rust`, "0:01 J;abc12345;0;Alice", "0:02 J;bot3;1;Bot", "0:03 J;0000000000000000;2;Placeholder")
	f.play(t, "b", `0:00 InitGame: \mapname\mp_rust`, "0:01 J;abc12345;0;Secret Alias", "0:01 J;fff00000;1;Hidden")
	if err := f.store.ReplaceServerAccess(ctx, "owner", "viewer", []database.ServerAccess{{ServerID: "a", Moderate: true}}); !errors.Is(err, database.ErrAccessInput) {
		t.Fatal("viewer accepted as moderator", err)
	}
	for _, id := range []string{"moderator", "admin"} {
		if err := f.store.ReplaceServerAccess(ctx, "owner", id, []database.ServerAccess{{ServerID: "a"}}); err != nil {
			t.Fatal(err)
		}
	}
	try := func(role, kind, guid, server string) error {
		request := database.PenaltyRequest{PlayerID: identity.ID("iw4x", guid), ServerID: server, AllServers: server == "", Kind: kind, Reason: "Fixture", Confirm: true}
		_, err := f.Issue(ctx, database.User{ID: role, Username: role, Role: role}, request)
		return err
	}
	if err := try("admin", "warn", "abc12345", "a"); !errors.Is(err, database.ErrAccessDenied) {
		t.Fatal("view access alone allowed moderation", err)
	}
	for _, id := range []string{"moderator", "admin"} {
		if err := f.store.ReplaceServerAccess(ctx, "owner", id, []database.ServerAccess{{ServerID: "a", Moderate: true}}); err != nil {
			t.Fatal(err)
		}
	}
	denied := []struct{ role, kind, server string }{{"moderator", "ban", "a"}, {"moderator", "kick", "b"}, {"admin", "ban", "b"}, {"admin", "ban", ""}, {"viewer", "warn", "a"}}
	for _, v := range denied {
		if err := try(v.role, v.kind, "abc12345", v.server); !errors.Is(err, database.ErrAccessDenied) {
			t.Fatal(v, err)
		}
	}
	for _, guid := range []string{"bot3", "0000000000000000"} {
		if err := try("owner", "ban", guid, "a"); !errors.Is(err, database.ErrPenaltyInput) {
			t.Fatal(guid, err)
		}
	}
	if err := try("moderator", "kick", "fff00000", "a"); err == nil {
		t.Fatal("penalised a player never seen on that server")
	}
	if err := try("moderator", "kick", "abc12345", "a"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct{ guid, server string }{{"abc12345", ""}, {"fff00000", ""}, {"abc12345", "b"}} {
		if err := try("owner", "ban", v.guid, v.server); err != nil {
			t.Fatal(err)
		}
	}
	moderator := database.User{ID: "moderator", Username: "moderator", Role: "moderator"}
	page, err := f.store.Penalties(ctx, moderator, "", "", "", false, 1, 100, time.Now().UnixMilli())
	if err != nil || page.Total != 2 {
		t.Fatal("visible penalties", page, err)
	}
	for _, p := range page.Items {
		if p.Name == "Secret Alias" || p.ServerID == "b" || p.GUID == "fff00000" || p.CanLift {
			t.Fatal("hidden data or permission exposed", p)
		}
		if p.AllServers {
			if err = f.store.LiftPenalty(ctx, moderator, p.ID, "Try", time.Now().UnixMilli()); !errors.Is(err, database.ErrAccessDenied) {
				t.Fatal("moderator lifted an all-server ban", err)
			}
		}
	}
}
