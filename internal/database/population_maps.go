package database

import (
	"context"
	"errors"
	"time"
)

func (s *Store) migratePopulationMaps(ctx context.Context) error {
	ddl := `CREATE TABLE IF NOT EXISTS population_maps (server_id VARCHAR(64) NOT NULL,bucket BIGINT NOT NULL,map_name VARCHAR(64) NOT NULL,PRIMARY KEY(server_id,bucket),FOREIGN KEY(server_id,bucket) REFERENCES server_population(server_id,bucket) ON DELETE CASCADE)`
	if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
		return errors.New("population map migration failed")
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 7, time.Now().Unix()); err != nil {
		return errors.New("record population map migration failed")
	}
	return nil
}
