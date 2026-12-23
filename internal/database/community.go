package database

import (
	"context"
	"errors"
	"regexp"
	"time"
)

func (s *Store) migrateCommunity(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS server_population (server_id VARCHAR(64) NOT NULL,bucket BIGINT NOT NULL,observed_at BIGINT NOT NULL,status VARCHAR(32) NOT NULL,clients INTEGER,capacity INTEGER,PRIMARY KEY(server_id,bucket),FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS community_activity (id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,kind VARCHAR(32) NOT NULL,player_id VARCHAR(64) NOT NULL,name VARCHAR(255) NOT NULL,message TEXT NOT NULL,observed_at BIGINT NOT NULL,UNIQUE(server_id,observed_at,id),FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("community schema migration failed")
		}
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 5, time.Now().Unix())
	return err
}

type PopulationSample struct {
	ObservedAt int64  `json:"observed_at"`
	Status     string `json:"status"`
	Clients    *int   `json:"clients"`
	Capacity   *int   `json:"capacity"`
	Map        string `json:"map,omitempty"`
}

var populationMapID = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func (s *Store) SavePopulation(ctx context.Context, server string, v PopulationSample) error {
	if v.ObservedAt <= 0 {
		return errors.New("invalid observation time")
	}
	if v.Status != "online" {
		v.Clients = nil
		v.Capacity = nil
		v.Map = ""
	}
	if v.Map != "" && !populationMapID.MatchString(v.Map) {
		return errors.New("invalid population map identifier")
	}
	valid := func(n *int) bool { return n == nil || (*n >= 0 && *n <= 1024) }
	if !valid(v.Clients) || !valid(v.Capacity) || (v.Clients != nil && v.Capacity != nil && *v.Clients > *v.Capacity) {
		return errors.New("invalid population observation")
	}
	bucket := v.ObservedAt / 60000 * 60000
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM server_population WHERE server_id=? AND (bucket=? OR bucket<?)`), server, bucket, v.ObservedAt-int64(24*time.Hour/time.Millisecond)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO server_population(server_id,bucket,observed_at,status,clients,capacity) VALUES (?,?,?,?,?,?)`), server, bucket, v.ObservedAt, v.Status, v.Clients, v.Capacity); err != nil {
		return err
	}
	if v.Map != "" {
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO population_maps(server_id,bucket,map_name) VALUES (?,?,?)`), server, bucket, v.Map); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) Population(ctx context.Context, server string, since int64) ([]PopulationSample, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.observed_at,p.status,p.clients,p.capacity,COALESCE(m.map_name,'') FROM server_population p LEFT JOIN population_maps m ON m.server_id=p.server_id AND m.bucket=p.bucket WHERE p.server_id=? AND p.bucket>=? ORDER BY p.bucket DESC LIMIT 1440`), server, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]PopulationSample, 0)
	for rows.Next() {
		var v PopulationSample
		if err = rows.Scan(&v.ObservedAt, &v.Status, &v.Clients, &v.Capacity, &v.Map); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result, rows.Err()
}

type CommunityEvent struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	Message    string `json:"message,omitempty"`
	ObservedAt int64  `json:"observed_at"`
}

func (s *Store) CommunityActivity(ctx context.Context, server string, chat bool) ([]CommunityEvent, error) {
	query := `SELECT id,kind,player_id,name,message,observed_at FROM community_activity WHERE server_id=?`
	if !chat {
		query += ` AND kind<>'chat'`
	}
	if s.currentRules().HideBots {
		query += ` AND NOT EXISTS (SELECT 1 FROM players b WHERE b.id=community_activity.player_id AND LOWER(b.guid) LIKE 'bot%')`
	}
	query += ` ORDER BY observed_at DESC,id DESC LIMIT 50`
	rows, err := s.DB.QueryContext(ctx, s.Bind(query), server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]CommunityEvent, 0)
	for rows.Next() {
		var v CommunityEvent
		if err = rows.Scan(&v.ID, &v.Kind, &v.PlayerID, &v.Name, &v.Message, &v.ObservedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
