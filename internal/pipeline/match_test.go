package pipeline

import (
	"context"
	"fmt"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"testing"
)

func TestMatchCountsResetGapsSuicidesAndReplay(t *testing.T) {
	s, p := setup(t)
	ctx := context.Background()
	cp, err := s.Source(ctx, "match-source", "server")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO log_streams(id,server_id,source_id,file_identity,generation) VALUES ('stream','server','match-source','fixture',1)`); err != nil {
		t.Fatal(err)
	}
	sequence := 0
	appendLines := func(lines ...string) {
		t.Helper()
		next := cp
		next.Position += int64(100 * len(lines))
		events := []database.Event{}
		for i, line := range lines {
			r := ingestion.Parse([]byte(line))
			events = append(events, database.Event{ID: fmt.Sprint("event", sequence), ServerID: "server", SourceID: cp.SourceID, Position: cp.Position + int64(i*100), Kind: r.Kind, Payload: r.JSON(), IngestedAt: int64(sequence + 1)})
			sequence++
		}
		if err = s.AppendEvents(ctx, cp, next, events); err != nil {
			t.Fatal(err)
		}
		cp = next
		if _, err = p.ProcessBatch(ctx); err != nil {
			t.Fatal(err)
		}
	}
	kill := "0:02 K;victim;1;axis;Victim;attacker;0;allies;Attacker;ak47_mp;100;MOD_RIFLE_BULLET;head"
	appendLines(kill)
	id, counts, err := s.MatchCounts(ctx, "server", "mp_rust")
	if err != nil || id != "" || counts != nil {
		t.Fatal("mid-match baseline fabricated", id, counts, err)
	}
	appendLines(`0:01 InitGame: \mapname\mp_rust`, kill, "0:03 K;victim;1;axis;Victim;victim;1;axis;Victim;none;100;MOD_SUICIDE;none")
	id, counts, err = s.MatchCounts(ctx, "server", "mp_rust")
	if err != nil || id == "" || counts["attacker"].Kills != 1 || counts["victim"].Kills != 0 || counts["victim"].Deaths != 2 {
		t.Fatal(id, counts, err)
	}
	if n, err := p.ProcessBatch(ctx); err != nil || n != 0 {
		t.Fatal("replay", n, err)
	}
	appendLines("0:04 ExitLevel:")
	id, _, _ = s.MatchCounts(ctx, "server", "mp_rust")
	if id != "" {
		t.Fatal("ended match exposed")
	}
	appendLines(`0:01 InitGame: \mapname\mp_rust`)
	_, counts, err = s.MatchCounts(ctx, "server", "mp_rust")
	if err != nil || len(counts) != 0 {
		t.Fatal("same-map restart did not reset", counts, err)
	}
	if _, err = s.DB.Exec(`UPDATE current_matches SET active=0 WHERE server_id='server'`); err != nil {
		t.Fatal(err)
	}
	id, _, _ = s.MatchCounts(ctx, "server", "mp_rust")
	if id != "" {
		t.Fatal("gap was not withheld")
	}
	appendLines("  0:00 InitGame", kill)
	id, counts, err = s.MatchCounts(ctx, "server", "mp_terminal")
	if err != nil || id == "" || counts["attacker"].Kills != 1 {
		t.Fatal("match without a map name was not counted", id, counts, err)
	}
}
