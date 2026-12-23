package database

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) migrateRoster(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS roster_subscriptions (server_id VARCHAR(64) PRIMARY KEY,actor_id VARCHAR(64) NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS current_matches (server_id VARCHAR(64) PRIMARY KEY,match_id VARCHAR(64) NOT NULL,map_name VARCHAR(64) NOT NULL,source_id VARCHAR(64) NOT NULL,active INTEGER NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS match_counts (server_id VARCHAR(64) NOT NULL,guid VARCHAR(128) NOT NULL,kills INTEGER NOT NULL,deaths INTEGER NOT NULL,PRIMARY KEY(server_id,guid),FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("roster schema migration failed")
		}
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 6, time.Now().Unix())
	if err != nil {
		return errors.New("record roster migration failed")
	}
	return nil
}

type RosterSubscription struct{ ServerID, ActorID string }

func (s *Store) RosterSubscriptions(ctx context.Context) ([]RosterSubscription, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT server_id,actor_id FROM roster_subscriptions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]RosterSubscription, 0)
	for rows.Next() {
		var v RosterSubscription
		if err = rows.Scan(&v.ServerID, &v.ActorID); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

type MatchCount struct{ Kills, Deaths int }

// MatchCounts returns the active match. Some servers log no map name when a match
// starts; the caller then relies on the match being the same before and after.
func (s *Store) MatchCounts(ctx context.Context, server, mapName string) (string, map[string]MatchCount, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT m.match_id,c.guid,c.kills,c.deaths FROM current_matches m JOIN log_streams l ON l.server_id=m.server_id AND l.source_id=m.source_id LEFT JOIN match_counts c ON c.server_id=m.server_id WHERE m.server_id=? AND m.active=1 AND (m.map_name=? OR m.map_name='')`), server, mapName)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var id string
	counts := map[string]MatchCount(nil)
	for rows.Next() {
		var guid sql.NullString
		var kills, deaths sql.NullInt64
		if err = rows.Scan(&id, &guid, &kills, &deaths); err != nil {
			return "", nil, err
		}
		if counts == nil {
			counts = make(map[string]MatchCount)
		}
		if guid.Valid {
			counts[guid.String] = MatchCount{int(kills.Int64), int(deaths.Int64)}
		}
	}
	return id, counts, rows.Err()
}
