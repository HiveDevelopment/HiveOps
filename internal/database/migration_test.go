package database

import (
	"context"
	"testing"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

func TestVersionTwoUpgradeBackfillsExistingEvents(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if _, err := s.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('server','Test','localhost',28960,'iw4x',1)`); err != nil {
		t.Fatal(err)
	}
	cp, err := s.Source(ctx, "source", "server")
	if err != nil {
		t.Fatal(err)
	}
	next := cp
	next.Position = 50
	next.Anchor = "test"
	if err := s.AppendEvents(ctx, cp, next, []Event{{ID: "legacy", ServerID: "server", SourceID: "source", Position: 0, Kind: "Unparsed", Payload: `{"raw_base64":"dGVzdA=="}`, IngestedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	// Reproduce the previous released schema with source events still present.
	for _, table := range []string{"server_publication", "player_observations", "player_history_progress", "population_maps", "community_activity", "server_population", "rcon_settings", "rcon_commands", "event_outbox", "player_aliases", "players", "log_streams", "pipeline_counters"} {
		if _, err := s.DB.Exec("DROP TABLE " + table); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec(`DELETE FROM schema_migrations WHERE version>=3`); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx); err != nil {
		t.Fatal("migration rerun", err)
	}
	events, err := s.Activity(ctx, 0)
	if err != nil || len(events) != 1 || events[0].ID != "legacy" || events[0].Payload != `{"raw_base64":"dGVzdA=="}` {
		t.Fatalf("legacy source was not preserved and queued: %+v %v", events, err)
	}
	summary, err := s.PipelineSummary(ctx)
	if err != nil || summary.Pending != 1 {
		t.Fatalf("backfilled work %+v %v", summary, err)
	}
}

func TestNewerSchemaIsRejected(t *testing.T) {
	path := t.TempDir()
	c := config.Config{Provider: "sqlite", DataDir: path}
	s, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES (99,1)`); err != nil {
		t.Fatal(err)
	}
	s.DB.Close()
	if newer, err := Open(context.Background(), c); err == nil {
		newer.DB.Close()
		t.Fatal("newer schema accepted")
	}
}
