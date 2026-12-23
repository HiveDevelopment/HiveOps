package ingestion

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/database"
)

func testStore(t *testing.T) *database.Store {
	t.Helper()
	s, err := database.Open(context.Background(), config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	if _, err = s.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('server','Test','localhost',28960,'iw4x',1)`); err != nil {
		t.Fatal(err)
	}
	return s
}
func TestResumePartialLineAndChangedSource(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "games.log")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	text := "  0:01 J;player;0;Name\r\n  0:02 K;victim;1;axis;Victim;player;0;allies;Name;ak47_mp;100;MOD_RIFLE_BULLET;head\nunknown record\npartial"
	write(text)
	report, err := Import(ctx, s, "server", path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Imported != 3 || report.Unparsed != 1 || !report.PartialLine {
		t.Fatalf("bad report %+v", report)
	}
	report, err = Import(ctx, s, "server", path)
	if err != nil || report.Imported != 0 {
		t.Fatalf("replay duplicated %+v %v", report, err)
	}
	write(text + " completed\n")
	report, err = Import(ctx, s, "server", path)
	if err != nil || report.Imported != 1 {
		t.Fatalf("partial resume %+v %v", report, err)
	}
	events, err := s.Events(ctx, "server")
	if err != nil || len(events) != 4 {
		t.Fatalf("event count %d: %v", len(events), err)
	}
	write("replacement log\n")
	if _, err = Import(ctx, s, "server", path); err == nil {
		t.Fatal("truncation not detected")
	}
	write(strings.Repeat("x", len(text)+40))
	if _, err = Import(ctx, s, "server", path); err == nil {
		t.Fatal("changed checkpoint not detected")
	}
}
func TestBatchRollbackOnOversizeAndCancellation(t *testing.T) {
	s := testStore(t)
	path := filepath.Join(t.TempDir(), "large.log")
	if err := os.WriteFile(path, []byte("0:01 J;p;0;Name\n"+strings.Repeat("x", MaxLineBytes+1)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(context.Background(), s, "server", path); err == nil {
		t.Fatal("oversize line accepted")
	}
	events, err := s.Events(context.Background(), "server")
	if err != nil || len(events) != 0 {
		t.Fatal("pending batch committed on failure")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Import(ctx, s, "server", path); err == nil {
		t.Fatal("cancel ignored")
	}
}
func TestCheckpointConflictRollsBackEvents(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	cp, err := s.Source(ctx, "source", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 10
	next.Anchor = "anchor"
	if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: "event", ServerID: "server", SourceID: "source", Kind: "Unparsed", Payload: "{}", IngestedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendEvents(ctx, cp, next, []database.Event{{ID: "duplicate", ServerID: "server", SourceID: "source", Kind: "Unparsed", Payload: "{}", IngestedAt: 1}}); err == nil {
		t.Fatal("stale checkpoint accepted")
	}
	events, err := s.Events(ctx, "server")
	if err != nil || len(events) != 1 {
		t.Fatalf("conflict changed events %v %v", events, err)
	}
}
func TestParser(t *testing.T) {
	cases := []struct{ line, kind string }{
		{" 0:01 J;guid;0;Name", "PlayerConnected"}, {"0:02 Q;guid;0;Name", "PlayerDisconnected"}, {"0:02 JT;guid;0;axis;Name", "PlayerTeamChanged"},
		{"0:03 InitGame: \\mapname\\mp_rust", "MatchStarted"}, {"  0:00 InitGame", "MatchStarted"}, {"0:03 InitGameX", "Unparsed"}, {"InitGame", "Unparsed"}, {"0:04 ExitLevel: executed", "MatchEnded"},
		{"BWDIAG|1|4000|heartbeat|active=4", "BotDiagnosticReceived"}, {"BWPERF|astar|calls=12|empty=0", "BotDiagnosticReceived"},
		{"BWDIAG|bad|4000|heartbeat|active=4", "Unparsed"}, {"BWNAV|unknown", "Unparsed"}, {"BWNAV|failed_edge|map=mp_rust;from=1;to=2;time=4000", "BotDiagnosticReceived"}, {"0:03 K;short", "Unparsed"}, {"not a log record", "Unparsed"},
		{" 0:05 HIVEOPS;P;0a1b2c3d", "ScriptReport"}, {"HIVEOPS;P;0a1b2c3d", "Unparsed"}, {"0:05 say;a;1;Al;HIVEOPS;P;0a1b2c3d", "ChatMessage"},
	}
	for _, v := range cases {
		if got := Parse([]byte(v.line)); got.Kind != v.kind {
			t.Errorf("%q got %s want %s", v.line, got.Kind, v.kind)
		}
	}
}
func FuzzParse(f *testing.F) {
	f.Add([]byte("0:01 K;v;1;axis;Victim;a;0;allies;Attacker;ak47_mp;100;MOD_RIFLE_BULLET;head"))
	f.Add([]byte{0xff, 0x00})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > MaxLineBytes {
			return
		}
		r := Parse(b)
		if r.JSON() == "" {
			t.Fatal("empty JSON")
		}
	})
}
func BenchmarkParseKill(b *testing.B) {
	raw := []byte("0:01 K;v;1;axis;Victim;a;0;allies;Attacker;ak47_mp;100;MOD_RIFLE_BULLET;head")
	b.ReportAllocs()
	for b.Loop() {
		_ = Parse(raw)
	}
}
