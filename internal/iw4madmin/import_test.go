package iw4madmin

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
)

var now = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func stamp(ago time.Duration) string {
	return now.Add(-ago).Format("2006-01-02 15:04:05.0000000")
}

const day = 24 * time.Hour

// Column names and types follow the inspected IW4MAdmin SQLite migrations; every
// person and value is made up.
func fixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Database.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	exec(`CREATE TABLE EFClients(ClientId INTEGER PRIMARY KEY,NetworkId INTEGER,AliasLinkId INTEGER,CurrentAliasId INTEGER,GameName INTEGER,Level INTEGER,Masked INTEGER,LastConnection TEXT,Password TEXT,PasswordSalt TEXT)`)
	exec(`CREATE TABLE EFAlias(AliasId INTEGER PRIMARY KEY,LinkId INTEGER,Name TEXT,IPAddress INTEGER,DateAdded TEXT)`)
	exec(`CREATE TABLE EFPenalties(PenaltyId INTEGER PRIMARY KEY,OffenderId INTEGER,PunisherId INTEGER,LinkId INTEGER,Type INTEGER,Active INTEGER,"When" TEXT,Expires TEXT,Offense TEXT,AutomatedOffense TEXT)`)
	exec(`CREATE TABLE EFPenaltyIdentifiers(PenaltyIdentifierId INTEGER PRIMARY KEY,PenaltyId INTEGER,IPv4Address INTEGER,NetworkId INTEGER)`)
	exec(`CREATE TABLE EFClientMessages(MessageId INTEGER PRIMARY KEY,ClientId INTEGER,ServerId INTEGER,TimeSent TEXT,Message TEXT)`)
	exec(`CREATE TABLE EFServers(ServerId INTEGER PRIMARY KEY,EndPoint TEXT,HostName TEXT,GameName INTEGER,Port INTEGER)`)
	exec(`CREATE TABLE EFMeta(MetaId INTEGER PRIMARY KEY,ClientId INTEGER,"Key" TEXT,Value TEXT)`)
	exec(`CREATE TABLE EFClientConnectionHistory(ClientConnectionId INTEGER PRIMARY KEY,ClientId INTEGER,ServerId INTEGER,CreatedDateTime TEXT)`)
	exec(`INSERT INTO EFServers VALUES(10,'10.0.0.1:28960','One',2,28960),(20,'127.0.0.1:28961','^1T^:wo',2,28961)`)
	real := int64(0x1122334455667700)
	for _, c := range []struct {
		id, network, link, game, level int64
		name                           string
	}{
		{1, 0, 1, 0, 8, "IW4MAdmin"},
		{2, 0x0022334455667700, 2, 2, 6, "Boss"},
		{3, real + 3, 3, 2, -1, "Cheater"},
		{4, real + 4, 4, 2, 0, "Reformed"},
		{5, real + 5, 5, 2, 3, "Mod"},
		{6, real + 6, 3, 2, -1, "Second account"},
		{7, 123456, 7, 2, 0, "Robot"},
		{8, real + 8, 8, 1, 0, "Other game"},
		{9, real + 9, 9, 2, -1, "Marked"},
		{11, real + 11, 11, 2, 0, "Muted"},
	} {
		exec(`INSERT INTO EFClients VALUES(?,?,?,?,?,?,0,?,'secret-hash','secret-salt')`, c.id, c.network, c.link, c.id, c.game, c.level, stamp(day))
		exec(`INSERT INTO EFAlias VALUES(?,?,?,?,?)`, c.id, c.link, c.name, 1000+c.id, stamp(100*day))
		exec(`INSERT INTO EFClientConnectionHistory(ClientId,ServerId,CreatedDateTime) VALUES(?,10,?)`, c.id, stamp(day))
	}
	// An older name used twice, from two addresses.
	exec(`INSERT INTO EFAlias VALUES(50,4,'Old name',1,?),(51,4,'Old name',2,?)`, stamp(200*day), stamp(150*day))
	return db, path
}

func addPenalty(t *testing.T, db *sql.DB, id, offender, punisher, kind, active int, when string, expires any, reason string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO EFPenalties VALUES(?,?,?,0,?,?,?,?,?,NULL)`, id, offender, punisher, kind, active, when, expires, reason); err != nil {
		t.Fatal(err)
	}
}

func destination(t *testing.T) *database.Store {
	t.Helper()
	c := config.Config{Provider: "sqlite", DataDir: t.TempDir()}
	if _, err := database.OpenExisting(context.Background(), c); err == nil {
		t.Fatal("a missing database was opened")
	}
	if list, _ := os.ReadDir(c.DataDir); len(list) != 0 {
		t.Fatal("a preview created a database")
	}
	s, err := database.Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	if _, err = s.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('one','One','10.0.0.1',28960,'iw4x',1),('two','Second','10.0.0.1',28961,'iw4x',1)`); err != nil {
		t.Fatal(err)
	}
	return s
}

func load(t *testing.T, s *database.Store, path string, chosen Mapping) (database.ImportPlan, Leftovers) {
	t.Helper()
	snapshot, err := ReadFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	servers, err := s.Servers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pairs, _, err := snapshot.Match(servers, chosen)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot.Plan(pairs, now.UnixMilli())
}

func find(t *testing.T, plan database.ImportPlan, reason string) database.ImportedPenalty {
	t.Helper()
	for _, p := range plan.Penalties {
		if p.Reason == reason {
			return p
		}
	}
	t.Fatal("missing penalty", reason)
	return database.ImportedPenalty{}
}

func TestPlanFollowsIW4MAdminRules(t *testing.T) {
	db, path := fixture(t)
	addPenalty(t, db, 1, 3, 2, 5, 1, stamp(10*day), nil, "standing ban")
	addPenalty(t, db, 2, 4, 1, 5, 0, stamp(9*day), stamp(8*day), "lifted ban")
	addPenalty(t, db, 3, 4, 5, 6, 1, stamp(8*day-time.Second), stamp(8*day), "said sorry")
	addPenalty(t, db, 4, 4, 5, 4, 1, stamp(7*day), stamp(6*day), "ran out")
	addPenalty(t, db, 5, 11, 5, 9, 1, stamp(5*day), stamp(4*day), "unmuted")
	addPenalty(t, db, 6, 11, 5, 5, 0, stamp(5*day), nil, "end not recorded")
	addPenalty(t, db, 7, 3, 2, 4, 1, stamp(2*day), stamp(-2*day), "covered by the ban")
	addPenalty(t, db, 8, 7, 1, 5, 1, stamp(day), nil, "bot ban")
	addPenalty(t, db, 9, 4, 2, 0, 1, stamp(day), stamp(day), "a report")
	addPenalty(t, db, 10, 4, 2, 1, 1, stamp(day), stamp(day), "two\nlines "+strings.Repeat("x", 300))
	addPenalty(t, db, 11, 4, 2, 2, 1, stamp(9*day), stamp(2*day), "old flag")
	if _, err := db.Exec(`INSERT INTO EFMeta(ClientId,"Key",Value) VALUES(4,'ClientNotes',?),(5,'ClientNotes','{"Note":"","OriginEntityId":2,"ModifiedDate":"2026-01-02T03:04:05Z"}'),(5,'Other','x')`, `{"Note":"`+strings.Repeat("é", 600)+`","OriginEntityId":2,"ModifiedDate":"2026-01-02T03:04:05.1234567Z"}`); err != nil {
		t.Fatal(err)
	}
	s := destination(t)
	plan, left := load(t, s, path, Mapping{20: "two"})

	if p := find(t, plan, "standing ban"); !p.Standing(now.UnixMilli()) || p.ExpiresAt != 0 || p.ActorName != "Boss" || p.Automatic {
		t.Fatal("standing ban", p)
	}
	if p := find(t, plan, "lifted ban"); p.LiftedAt != now.Add(-8*day).UnixMilli() || p.LiftedName != "Mod" || p.LiftReason != "said sorry" || !p.Automatic || p.ActorID != database.ImportActor {
		t.Fatal("lifted ban", p)
	}
	for _, reason := range []string{"ran out", "old flag"} {
		if p := find(t, plan, reason); p.LiftedAt != 0 || p.ExpiresAt == 0 || p.Standing(now.UnixMilli()) {
			t.Fatal("expired", p)
		}
	}
	if p := find(t, plan, "unmuted"); p.LiftedAt != now.Add(-4*day).UnixMilli() || p.ExpiresAt != 0 {
		t.Fatal("unmuted", p)
	}
	if p := find(t, plan, "end not recorded"); p.LiftedAt != now.UnixMilli() || left.LiftTimeUnknown != 1 {
		t.Fatal("unknown end", p)
	}
	if p := find(t, plan, "covered by the ban"); p.Standing(now.UnixMilli()) || left.Covered != 1 {
		t.Fatal("covered", p)
	}
	if len(plan.Penalties) != 8 || left.PenaltiesWithoutPlayer != 1 || left.Reports != 1 || left.Removals != 1 || left.Shortened != 1 {
		t.Fatal("counts", len(plan.Penalties), left)
	}
	if left.Generated != 1 || left.OtherGames != 1 || left.Linked != 0 || left.LinkedFree != 0 || fmt.Sprint(left.MarkedOnly) != "[Second account Marked]" {
		t.Fatal("left out", left)
	}
	if len(plan.Notes) != 2 || len([]rune(plan.Notes[0].Note)) != 500 || len([]rune(plan.Notes[1].Note)) != 100 || plan.Notes[0].AuthorName != "Boss" {
		t.Fatal("notes", len(plan.Notes))
	}
	for _, p := range plan.Players {
		switch p.Name {
		case "Boss":
			if p.GUID != "0022334455667700" || p.Rank != database.RankOwner {
				t.Fatal("boss", p)
			}
		case "Reformed":
			got := []string{}
			for _, n := range p.Names {
				got = append(got, n.ServerID+":"+n.Name)
			}
			if fmt.Sprint(got) != "[one:Old name one:Reformed one:Reformed]" {
				t.Fatal("names", got)
			}
		case "Second account":
			if len(p.Names) != 1 {
				t.Fatal("names of a shared link were guessed", p.Names)
			}
		}
	}
}

func TestChatKeepsPlayersOfUnpairedServers(t *testing.T) {
	db, path := fixture(t)
	for i, m := range []struct {
		client, server int
		text           string
	}{{4, 10, "^1hello"}, {4, 20, "elsewhere"}, {4, 10, "!login 1234"}, {7, 10, "a bot"}, {4, 10, ""}} {
		if _, err := db.Exec(`INSERT INTO EFClientMessages VALUES(?,?,?,?,?)`, i+1, m.client, m.server, stamp(time.Hour), m.text); err != nil {
			t.Fatal(err)
		}
	}
	s := destination(t)
	plan, left := load(t, s, path, nil)
	if len(plan.Chat) != 2 || left.ChatCommands != 2 || left.ChatSkipped != 1 || left.ChatNoServer != 1 {
		t.Fatal(plan.Chat, left)
	}
	if a, b := plan.Chat[0], plan.Chat[1]; a.Message != "hello" || a.ServerID != "one" || a.At != now.Add(-time.Hour).UnixMilli() || b.ServerID != "iw4madmin:20" || plan.Servers[1].Name != "Two" || b.GUID != a.GUID {
		t.Fatal(plan.Chat)
	}
	if report, err := s.ImportIW4MAdmin(context.Background(), plan, false, now.UnixMilli()); err != nil || report.Chat != 2 || count(t, s, "imported_chat")+count(t, s, "imported_players")+count(t, s, "imported_servers") != 0 {
		t.Fatal("preview", report, err)
	}
	if report, err := s.ImportIW4MAdmin(context.Background(), plan, true, now.UnixMilli()); err != nil || report.Chat != 2 || count(t, s, "imported_chat") != 2 {
		t.Fatal(report, err)
	}
	// The second server is paired by a later import.
	plan, _ = load(t, s, path, Mapping{20: "two"})
	if report, err := s.ImportIW4MAdmin(context.Background(), plan, true, now.UnixMilli()); err != nil || report.Chat != 0 || report.ChatKnown != 2 || report.ChatMoved != 1 {
		t.Fatal(report, err)
	}
}

func count(t *testing.T, s *database.Store, table string) (n int) {
	t.Helper()
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPreviewWritesNothingAndRepeatsAreSafe(t *testing.T) {
	db, path := fixture(t)
	ctx := context.Background()
	addPenalty(t, db, 1, 3, 2, 5, 1, stamp(10*day), nil, "first")
	addPenalty(t, db, 2, 4, 2, 5, 1, stamp(10*day), nil, "second")
	s := destination(t)
	tables := []string{"events", "event_outbox", "ingestion_sources", "player_penalties", "player_ranks", "player_notes", "audit_log"}
	plan, _ := load(t, s, path, nil)
	preview, err := s.ImportIW4MAdmin(ctx, plan, false, now.UnixMilli())
	if err != nil || !preview.Changes() {
		t.Fatal(preview, err)
	}
	for _, table := range tables {
		if n := count(t, s, table); n != 0 {
			t.Fatal("preview wrote to", table, n)
		}
	}
	applied, err := s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli())
	if err != nil || fmt.Sprint(applied) != fmt.Sprint(preview) || len(applied.Standing) != 2 || len(applied.Ranks) != 2 {
		t.Fatal("the import differs from its preview", applied, preview, err)
	}
	before := map[string]int{}
	for _, table := range tables {
		before[table] = count(t, s, table)
	}
	// Staff lift one ban and change one rank in HiveOps.
	if _, err = s.DB.Exec(`UPDATE player_penalties SET lifted_at=5,lifted_by='staff' WHERE reason='second'`); err != nil {
		t.Fatal(err)
	}
	mod := identity.ID("iw4x", "1122334455667705")
	if _, err = s.DB.Exec(`UPDATE player_ranks SET rank_level=0,updated_by='staff' WHERE player_id=?`, mod); err != nil {
		t.Fatal(err)
	}
	again, err := s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli())
	if err != nil || again.Changes() || again.KeptLifted != 1 || len(again.RanksKept) != 1 {
		t.Fatal("second run", again, err)
	}
	for _, table := range tables {
		if n := count(t, s, table); n != before[table] {
			t.Fatal("second run changed", table, before[table], n)
		}
	}
	// A later copy, where IW4MAdmin has lifted the other ban and demoted the owner.
	if _, err = db.Exec(`UPDATE EFPenalties SET Active=0,Expires=? WHERE PenaltyId=1`, stamp(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE EFClients SET Level=0 WHERE ClientId=2`); err != nil {
		t.Fatal(err)
	}
	plan, _ = load(t, s, path, nil)
	later, err := s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli())
	if err != nil || later.Lifted != 1 || len(later.Ranks) != 1 || later.Ranks[0].To != 0 {
		t.Fatal("later copy", later, err)
	}
	var lifted int64
	if err = s.DB.QueryRow(`SELECT lifted_at FROM player_penalties WHERE reason='first'`).Scan(&lifted); err != nil || lifted != now.Add(-time.Hour).UnixMilli() {
		t.Fatal(lifted, err)
	}
}

func TestExistingBanIsNotDoubled(t *testing.T) {
	db, path := fixture(t)
	addPenalty(t, db, 1, 3, 2, 5, 1, stamp(10*day), nil, "imported")
	s := destination(t)
	player := identity.ID("iw4x", "1122334455667703")
	if _, err := s.DB.Exec(`INSERT INTO player_penalties(id,server_id,player_id,guid,name,kind,reason,automatic,actor_id,actor_name,created_at,expires_at,lifted_at,lifted_by,lifted_name,lift_reason) VALUES ('own','',?,'1122334455667703','x','ban','own',0,'a','a',1,0,0,'','','')`, player); err != nil {
		t.Fatal(err)
	}
	plan, _ := load(t, s, path, nil)
	report, err := s.ImportIW4MAdmin(context.Background(), plan, true, now.UnixMilli())
	if err != nil || report.AlreadyCovered != 1 || len(report.Standing) != 0 || report.Penalties["ban"] != 1 {
		t.Fatal(report, err)
	}
}

func TestServersArePairedOnlyWhenCertain(t *testing.T) {
	_, path := fixture(t)
	s := destination(t)
	snapshot, err := ReadFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := s.Servers(context.Background())
	pairs, _, err := snapshot.Match(servers, nil)
	if err != nil || len(pairs) != 1 || pairs[10] != "one" {
		t.Fatal("a loopback address was guessed", pairs, err)
	}
	for _, wrong := range []Mapping{{99: "one"}, {20: "nowhere"}} {
		if _, _, err = snapshot.Match(servers, wrong); err == nil {
			t.Fatal("accepted", wrong)
		}
	}
}

// IW4MAdmin leaves its newest changes in a -wal file, also in a copied folder.
func TestReadsWALCopyWithoutTouchingIt(t *testing.T) {
	db, path := fixture(t)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}
	addPenalty(t, db, 1, 3, 2, 5, 1, stamp(10*day), nil, "only in the wal")
	folder := t.TempDir()
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil || len(data) == 0 {
			t.Fatal(suffix, err)
		}
		if err = os.WriteFile(filepath.Join(folder, "Database.db"+suffix), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := ReadFile(context.Background(), folder)
	if err != nil || len(snapshot.penalties) != 1 {
		t.Fatal(err)
	}
	if list, _ := os.ReadDir(folder); len(list) != 2 {
		t.Fatal("files were added beside the copy", list)
	}
}

func TestRefusesOtherFiles(t *testing.T) {
	folder := t.TempDir()
	if _, err := ReadFile(context.Background(), folder); err == nil {
		t.Fatal("empty folder accepted")
	}
	path := filepath.Join(folder, "Database.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE something(id INTEGER)`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ReadFile(context.Background(), path); err == nil || !strings.Contains(err.Error(), "not an IW4MAdmin database") {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(strings.Repeat("not a database ", 500)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ReadFile(context.Background(), path); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestLinkedBansFollowIW4MAdmin(t *testing.T) {
	db, path := fixture(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(query, err)
		}
	}
	base := int64(0x1122334455667700)
	for _, c := range []struct {
		id, link, level, address int64
		name                     string
	}{
		{20, 3, 0, 2020, "Same link"},
		{21, 21, 0, 2021, "Named by ID"},
		{22, 22, -1, 1003, "Marked on address"},
		{23, 23, 0, 1003, "Housemate"},
		{24, 24, 0, 2020, "Shared address"},
		{25, 3, 1, 2025, "Flagged by ID"},
		{26, 26, -1, 1011, "Marked on temporary"},
	} {
		exec(`INSERT INTO EFClients VALUES(?,?,?,?,2,?,0,?,'','')`, c.id, base+c.id, c.link, c.id, c.level, stamp(day))
		exec(`INSERT INTO EFAlias VALUES(?,?,?,?,?)`, c.id, c.link, c.name, c.address, stamp(100*day))
	}
	addPenalty(t, db, 1, 3, 2, 5, 1, stamp(10*day), nil, "cheating")
	addPenalty(t, db, 2, 25, 2, 2, 1, stamp(10*day), nil, "watch")
	addPenalty(t, db, 3, 11, 2, 4, 1, stamp(day), stamp(-day), "short")
	exec(`INSERT INTO EFPenaltyIdentifiers(PenaltyId,IPv4Address,NetworkId) VALUES(1,1003,?),(1,NULL,?),(2,NULL,?),(3,1011,?)`, base+3, base+21, base+25, base+11)
	standing := func(plan database.ImportPlan) string {
		names := []string{}
		for _, p := range plan.Penalties {
			if p.Linked && p.Standing(now.UnixMilli()) {
				names = append(names, p.Name)
				if p.Reason != "cheating (linked account)" || p.ActorName != "Boss" || p.ExpiresAt != 0 {
					t.Fatal(p)
				}
			}
		}
		slices.Sort(names)
		return strings.Join(names, ", ")
	}
	s := destination(t)
	ctx := context.Background()

	// Without a link on the ban, only its identifiers reach other accounts.
	plan, left := load(t, s, path, nil)
	if got := standing(plan); got != "Marked on address, Named by ID, Second account" || left.Linked != 3 {
		t.Fatal(got, left)
	}
	report, err := s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli())
	if err != nil || len(report.Standing) != 6 {
		t.Fatal(report, err)
	}
	// IW4MAdmin has let one account back in since.
	exec(`UPDATE EFClients SET Level=0 WHERE ClientId=22`)
	plan, _ = load(t, s, path, nil)
	if report, err = s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli()); err != nil || report.Lifted != 1 {
		t.Fatal("let back in", report, err)
	}

	// An older ban with a link also reaches accounts on that link and on its addresses.
	s = destination(t)
	exec(`UPDATE EFPenalties SET LinkId=3 WHERE PenaltyId=1`)
	plan, left = load(t, s, path, nil)
	const all = "Housemate, Marked on address, Named by ID, Same link, Second account, Shared address"
	if got := standing(plan); got != all || left.Linked != 6 || left.LinkedFree != 1 || fmt.Sprint(left.MarkedOnly) != "[Marked Marked on temporary]" {
		t.Fatal(got, left)
	}
	if report, err = s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli()); err != nil || report.Penalties["ban"] != 7 || count(t, s, "player_penalties") != 9 {
		t.Fatal(report, err)
	}
	if report, err = s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli()); err != nil || report.Changes() {
		t.Fatal("repeat", report, err)
	}
	// Lifting the ban itself ends the rest.
	exec(`UPDATE EFPenalties SET Active=0,Expires=? WHERE PenaltyId=1`, stamp(time.Hour))
	plan, _ = load(t, s, path, nil)
	if report, err = s.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli()); err != nil || report.Lifted != 7 {
		t.Fatal("unban", report, err)
	}
	// Ended linked bans are not written as somebody's history.
	fresh := destination(t)
	if _, err = fresh.ImportIW4MAdmin(ctx, plan, true, now.UnixMilli()); err != nil || count(t, fresh, "player_penalties") != 3 {
		t.Fatal("history", err)
	}
}
