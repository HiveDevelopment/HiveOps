package pipeline

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
)

func TestConnectionSessionsClockMatchesReplayAndSourceBoundaries(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	s.DB.Exec(`INSERT INTO users VALUES ('owner','owner','unused','owner',1)`)
	cp, err := s.Source(ctx, "live", "server")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO log_streams VALUES ('stream','server','live','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	index := 0
	appendLines := func(lines ...string) {
		t.Helper()
		next := cp
		events := []database.Event{}
		for _, line := range lines {
			r := ingestion.Parse([]byte(line))
			events = append(events, database.Event{ID: fmt.Sprintf("session-event-%03d", index), ServerID: "server", SourceID: cp.SourceID, Position: next.Position, Kind: r.Kind, Payload: r.JSON(), IngestedAt: now + int64(index)})
			index++
			next.Position++
		}
		if err := s.AppendEvents(ctx, cp, next, events); err != nil {
			t.Fatal(err)
		}
		cp = next
		for {
			n, err := s.ProjectPlayerSessions(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
		}
	}
	page := func(player string) database.SessionPage {
		t.Helper()
		p, err := s.PlayerSessions(ctx, "owner", "server", identity.ID("iw4x", player), false, 1, 25, now+1000)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	appendLines(`0:00 InitGame: \mapname\mp_rust`, "0:10 J;alice;0;Alice", "0:11 J;alice;0;Alice", "0:20 JT;alice;0;allies;Alice", "0:40 say;alice;0;Alice;hello")
	p := page("alice")
	if p.Total != 1 || p.Items[0].DurationSeconds != 30 || p.Items[0].State != "observed" || p.Items[0].CurrentMap != "mp_rust" || p.Servers[0].Seconds == nil || *p.Servers[0].Seconds != 30 {
		t.Fatalf("initial session %+v", p)
	}
	m, _, err := s.SessionMatches(ctx, "owner", p.Items[0].ID)
	if err != nil || len(m) != 1 || m[0].DurationSeconds != 30 || m[0].Team != "allies" {
		t.Fatal("presence", m, err)
	}
	appendLines("0:50 ExitLevel:", `0:00 InitGame: \mapname\mp_terminal`, "0:15 Q;alice;0;Alice")
	p = page("alice")
	if p.Total != 1 || p.Items[0].DurationSeconds != 55 || p.Items[0].EndReason != "quit" || p.Items[0].MatchCount != 2 {
		t.Fatalf("match transition %+v", p)
	}
	m, _, _ = s.SessionMatches(ctx, "owner", p.Items[0].ID)
	if len(m) != 2 || m[0].DurationSeconds+m[1].DurationSeconds != 55 {
		t.Fatal("match duration", m)
	}
	appendLines("0:20 J;alice;0;Alice", "0:25 J;bob;0;Bob", "0:30 say;bob;0;Bob;hello")
	p = page("alice")
	if p.Total != 2 || p.Items[0].EndReason != "slot_reused" || p.Items[0].DurationSeconds != 5 {
		t.Fatal("slot reuse", p)
	}
	appendLines("0:01 say;bob;0;Bob;clock reset")
	bob := page("bob")
	if bob.Total != 2 || bob.Items[1].EndReason != "clock_reset" || bob.Items[0].StartKind != "observed" {
		t.Fatal("clock reset", bob)
	}
	appendLines("0:05 ShutdownGame:")
	bob = page("bob")
	if bob.Items[0].EndReason != "shutdown" || bob.Items[0].DurationSeconds != 4 {
		t.Fatal("shutdown", bob)
	}
	// Re-running preparation never changes totals or creates another connection.
	if n, err := s.ProjectPlayerSessions(ctx); err != nil || n != 0 {
		t.Fatal("replay", n, err)
	}
	// A standalone snapshot can contain measured history, never live playtime.
	importCP, err := s.Source(ctx, "import", "server")
	if err != nil {
		t.Fatal(err)
	}
	line := ingestion.Parse([]byte("1:00 J;alice;2;Imported Alice"))
	next := importCP
	next.Position = 1
	if err = s.AppendEvents(ctx, importCP, next, []database.Event{{ID: "imported-join", ServerID: "server", SourceID: "import", Kind: line.Kind, Payload: line.JSON(), IngestedAt: now}}); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := s.ProjectPlayerSessions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	p = page("alice")
	if *p.Servers[0].Seconds != 60 {
		t.Fatal("import changed tracked total", p.Servers)
	}
	// Ambiguous parallel live sources withhold the aggregate.
	if _, err = s.DB.Exec(`INSERT INTO log_streams VALUES ('parallel','server','import','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := s.ProjectPlayerSessions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	p = page("alice")
	if p.Servers[0].Seconds != nil {
		t.Fatal("parallel streams double-counted", p.Servers)
	}
}

func TestSessionProjectionAtomicRollbackAndHistoricalCatchup(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	cp, _ := s.Source(ctx, "historical", "server")
	next := cp
	next.Position = 2
	events := []database.Event{}
	for i, line := range []string{"0:01 J;guid;1;Name", "0:11 Q;guid;1;Name"} {
		r := ingestion.Parse([]byte(line))
		events = append(events, database.Event{ID: fmt.Sprint("history", i), ServerID: "server", SourceID: cp.SourceID, Position: int64(i), Kind: r.Kind, Payload: r.JSON(), IngestedAt: 1})
	}
	if err := s.AppendEvents(ctx, cp, next, events); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER stop_session_cursor BEFORE UPDATE ON player_session_progress BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProjectPlayerSessions(ctx); err == nil {
		t.Fatal("cursor failure accepted")
	}
	var count int
	s.DB.QueryRow(`SELECT COUNT(*) FROM player_sessions`).Scan(&count)
	if count != 0 {
		t.Fatal("partial session committed")
	}
	s.DB.Exec(`DROP TRIGGER stop_session_cursor`)
	if _, err := s.ProjectPlayerSessions(ctx); err != nil {
		t.Fatal(err)
	}
	s.DB.QueryRow(`SELECT COUNT(*) FROM player_sessions`).Scan(&count)
	if count != 1 {
		t.Fatal("history not projected")
	}
	var duration int64
	s.DB.QueryRow(`SELECT duration_seconds FROM player_sessions`).Scan(&duration)
	if duration != 10 {
		t.Fatal("duration", duration)
	}
	if n, err := s.ProjectPlayerSessions(ctx); err != nil || n != 0 {
		t.Fatal("historical replay", n, err)
	}
}

func TestSessionLiveLineageRotationAndRestoreUncertainty(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	at := time.Now().UnixMilli()
	s.DB.Exec(`INSERT INTO users VALUES ('owner','owner','unused','owner',1)`)
	for _, source := range []string{"a", "b", "c"} {
		if _, err := s.Source(ctx, source, "server"); err != nil {
			t.Fatal(err)
		}
	}
	s.DB.Exec(`INSERT INTO log_streams VALUES ('stream','server','c','fixture',3)`)
	appendSource := func(source, previous string, lines ...string) {
		t.Helper()
		cp, _ := s.Source(ctx, source, "server")
		next := cp
		rows := []database.Event{}
		if previous != "" {
			rows = append(rows, database.Event{ID: "boundary-" + source, ServerID: "server", SourceID: source, Position: -1, Kind: "LogStreamReset", Payload: `{"previous_source_id":"` + previous + `"}`, IngestedAt: at})
		}
		for i, line := range lines {
			r := ingestion.Parse([]byte(line))
			rows = append(rows, database.Event{ID: fmt.Sprintf("lineage-%s-%d", source, i), ServerID: "server", SourceID: source, Position: next.Position, Kind: r.Kind, Payload: r.JSON(), IngestedAt: at})
			next.Position++
		}
		if err := s.AppendEvents(ctx, cp, next, rows); err != nil {
			t.Fatal(err)
		}
	}
	appendSource("a", "", "0:10 J;guid;0;Name", "0:30 say;guid;0;Name;hello")
	appendSource("b", "a", "0:01 J;guid;0;Name", "0:06 say;guid;0;Name;hello")
	appendSource("c", "b", "0:01 J;guid;0;Name", "0:06 say;guid;0;Name;hello")
	for i := 0; i < 8; i++ {
		n, err := s.ProjectPlayerSessions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	page, err := s.PlayerSessions(ctx, "owner", "server", identity.ID("iw4x", "guid"), false, 1, 25, at)
	if err != nil || page.Total != 3 || page.Servers[0].Seconds == nil || *page.Servers[0].Seconds != 30 || page.Items[1].EndReason != "source_boundary" || page.Items[2].EndReason != "source_boundary" {
		t.Fatal("rotation/source closure", page, err)
	}
	if _, err := s.ReconcileRestoredCopy(ctx, database.CurrentSchemaVersion, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	var open int
	s.DB.QueryRow(`SELECT COUNT(*) FROM player_sessions WHERE end_reason=''`).Scan(&open)
	if open != 0 {
		t.Fatal("restore revived open connections")
	}
	var clocks int
	s.DB.QueryRow(`SELECT COUNT(*) FROM player_session_sources WHERE clock_seconds<>-1 OR match_active<>0`).Scan(&clocks)
	if clocks != 0 {
		t.Fatal("restore retained live match/clock")
	}
}

func TestLateQuitKeepsCurrentOccupantAndOtherSlots(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	s.DB.Exec(`INSERT INTO users VALUES ('owner','owner','unused','owner',1)`)
	cp, err := s.Source(ctx, "live", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	events := []database.Event{}
	for i, line := range []string{
		"0:10 J;alice;0;Alice",
		"0:20 J;bob;0;Bob",
		"0:25 Q;alice;0;Alice", // late quit from the slot's previous occupant
		"0:30 J;alice;3;Alice",
		"0:35 Q;alice;0;Alice", // late quit for a slot this player already left
		"0:50 say;bob;0;Bob;still here",
	} {
		r := ingestion.Parse([]byte(line))
		events = append(events, database.Event{ID: fmt.Sprint("late", i), ServerID: "server", SourceID: cp.SourceID, Position: int64(i), Kind: r.Kind, Payload: r.JSON(), IngestedAt: int64(100 + i)})
		next.Position++
	}
	if err = s.AppendEvents(ctx, cp, next, events); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProjectPlayerSessions(ctx); err != nil {
		t.Fatal(err)
	}
	bob, err := s.PlayerSessions(ctx, "owner", "server", identity.ID("iw4x", "bob"), false, 1, 25, 200)
	if err != nil || bob.Total != 1 || bob.Items[0].EndReason != "" || bob.Items[0].DurationSeconds != 30 {
		t.Fatalf("late quit closed the current occupant: %+v %v", bob, err)
	}
	alice, err := s.PlayerSessions(ctx, "owner", "server", identity.ID("iw4x", "alice"), true, 1, 25, 200)
	if err != nil || alice.Total != 1 || alice.Items[0].Slot != "3" || alice.Items[0].DurationSeconds != 20 {
		t.Fatalf("late quit closed the player's newer connection: %+v %v", alice, err)
	}
	var total int64
	s.DB.QueryRow(`SELECT SUM(duration_seconds) FROM player_sessions WHERE guid='alice'`).Scan(&total)
	if total != 30 {
		t.Fatal("late quits changed measured time", total)
	}
}

func TestIdleSessionProjectionDoesNotWriteButClassifiesSources(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	cp, err := s.Source(ctx, "later-live", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 1
	r := ingestion.Parse([]byte("0:01 J;guid;1;Name"))
	if err = s.AppendEvents(ctx, cp, next, []database.Event{{ID: "idle", ServerID: "server", SourceID: cp.SourceID, Kind: r.Kind, Payload: r.JSON(), IngestedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ProjectPlayerSessions(ctx); err != nil || n != 1 {
		t.Fatal("initial projection", n, err)
	}
	if _, err = s.DB.Exec(`CREATE TRIGGER no_idle_write BEFORE UPDATE ON player_session_progress BEGIN SELECT RAISE(ABORT,'idle write'); END`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ProjectPlayerSessions(ctx); err != nil || n != 0 {
		t.Fatal("caught-up projection wrote", n, err)
	}
	if _, err = s.DB.Exec(`DROP TRIGGER no_idle_write`); err != nil {
		t.Fatal(err)
	}
	// Following a known source later is pending work without any new record.
	if _, err = s.DB.Exec(`INSERT INTO log_streams VALUES ('stream','server','later-live','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ProjectPlayerSessions(ctx); err != nil || n != 1 {
		t.Fatal("pending source classification skipped", n, err)
	}
	if ready, err := s.SessionHistoryReady(ctx); err != nil || !ready {
		t.Fatal("classification incomplete", ready, err)
	}
}
