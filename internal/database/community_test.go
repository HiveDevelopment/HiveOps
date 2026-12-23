package database

import (
	"context"
	"github.com/HiveSoftware/HiveOps/internal/config"
	"testing"
	"time"
)

func TestPopulationRetentionAndUnknownGaps(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if _, err = s.DB.Exec(`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('s','Fixture','localhost',1,'iw4x',1)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Minute).UnixMilli()
	zero, capacity := 0, 18
	for _, v := range []PopulationSample{{ObservedAt: now - int64(25*time.Hour/time.Millisecond), Status: "online", Clients: &zero, Capacity: &capacity}, {ObservedAt: now - 60000, Status: "online", Clients: &zero, Capacity: &capacity}, {ObservedAt: now, Status: "unreachable", Clients: &zero}} {
		if err = s.SavePopulation(ctx, "s", v); err != nil {
			t.Fatal(err)
		}
	}
	values, err := s.Population(ctx, "s", 0)
	if err != nil || len(values) != 2 || values[0].Clients == nil || *values[0].Clients != 0 || values[1].Clients != nil {
		t.Fatal(values, err)
	}
	if err = s.SavePopulation(ctx, "s", PopulationSample{ObservedAt: now + 1000, Status: "online", Clients: &zero}); err != nil {
		t.Fatal(err)
	}
	values, err = s.Population(ctx, "s", 0)
	if err != nil || len(values) != 2 || values[1].ObservedAt != now+1000 {
		t.Fatal("minute replacement", values, err)
	}
}

func TestVersionFourUpgradePreservesRCONRecords(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, config.Config{Provider: "sqlite", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, query := range []string{
		`INSERT INTO game_servers(id,name,address,port,game,created_at) VALUES ('s','Fixture','localhost',1,'iw4x',1)`,
		`INSERT INTO rcon_settings(server_id,transport,bound_host,bound_port,peer_ip,credential,fingerprint,allow_control,revision,updated_at) VALUES ('s','legacy','localhost',1,'127.0.0.1','opaque-envelope','',0,'revision',1)`,
		`DROP TABLE community_activity`, `DROP TABLE server_population`, `DELETE FROM schema_migrations WHERE version>=5`,
	} {
		if _, err = s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	saved, err := s.RCONSettings(ctx, "s")
	if err != nil || saved.Credential != "opaque-envelope" || saved.Revision != "revision" {
		t.Fatal("credential changed during upgrade", saved, err)
	}
	history, err := s.Population(ctx, "s", 0)
	if err != nil || len(history) != 0 {
		t.Fatal("history was fabricated", history, err)
	}
}
