package database

import (
	"context"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"testing"
)

func TestVersionSixHistoryPreservesUnknownMaps(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, sql := range []string{`DROP TABLE population_maps`, `DELETE FROM schema_migrations WHERE version>=7`, `INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('s','Fixture','localhost',1,'iw4x',1)`, `INSERT INTO server_population(server_id,bucket,observed_at,status,clients,capacity) VALUES ('s',60000,61000,'online',0,18)`} {
		if _, err = s.DB.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	history, err := s.Population(ctx, "s", 0)
	if err != nil || len(history) != 1 || history[0].Map != "" || *history[0].Clients != 0 {
		t.Fatal("legacy history relabelled or lost", history, err)
	}
	count := 15
	if err = s.SavePopulation(ctx, "s", PopulationSample{ObservedAt: 121000, Status: "online", Clients: &count, Map: "mp_terminal"}); err != nil {
		t.Fatal(err)
	}
	if err = s.SavePopulation(ctx, "s", PopulationSample{ObservedAt: 181000, Status: "online", Clients: &count, Map: "mp_boneyard"}); err != nil {
		t.Fatal(err)
	}
	history, err = s.Population(ctx, "s", 0)
	if err != nil || len(history) != 3 || history[1].Map != "mp_terminal" || history[2].Map != "mp_boneyard" {
		t.Fatal(history, err)
	}
	if err = s.SavePopulation(ctx, "s", PopulationSample{ObservedAt: 182000, Status: "unreachable"}); err != nil {
		t.Fatal(err)
	}
	history, err = s.Population(ctx, "s", 0)
	if err != nil || history[2].Map != "" {
		t.Fatal("stale map retained on failure", history, err)
	}
}
