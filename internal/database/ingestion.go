package database

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Event keeps raw bytes inside its JSON payload as base64. Unknown log records
// remain durable so future parsers can replay them without losing source data.
type Event struct {
	ID         string `json:"id"`
	ServerID   string `json:"server_id"`
	SourceID   string `json:"source_id"`
	Position   int64  `json:"position"`
	Kind       string `json:"kind"`
	Payload    string `json:"payload"`
	IngestedAt int64  `json:"ingested_at"`
}
type Checkpoint struct {
	SourceID string
	ServerID string
	Position int64
	Anchor   string
}

func (s *Store) migrateIngestion(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS ingestion_sources (id VARCHAR(64) PRIMARY KEY, server_id VARCHAR(64) NOT NULL, position BIGINT NOT NULL, anchor VARCHAR(64) NOT NULL, FOREIGN KEY(server_id) REFERENCES game_servers(id))`,
		`CREATE TABLE IF NOT EXISTS events (id VARCHAR(64) PRIMARY KEY, server_id VARCHAR(64) NOT NULL, source_id VARCHAR(64) NOT NULL, position BIGINT NOT NULL, kind VARCHAR(64) NOT NULL, payload TEXT NOT NULL, ingested_at BIGINT NOT NULL, UNIQUE(source_id,position), UNIQUE(server_id,ingested_at,source_id,position), FOREIGN KEY(source_id) REFERENCES ingestion_sources(id))`,
	}
	for _, stmt := range statements {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(stmt)); err != nil {
			return errors.New("ingestion migration failed")
		}
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 2, time.Now().Unix())
	if err != nil {
		return errors.New("record ingestion migration failed")
	}
	return nil
}
func (s *Store) Source(ctx context.Context, id, serverID string) (Checkpoint, error) {
	cp := Checkpoint{SourceID: id, ServerID: serverID}
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT server_id,position,anchor FROM ingestion_sources WHERE id=?`), id).Scan(&cp.ServerID, &cp.Position, &cp.Anchor)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO ingestion_sources(id,server_id,position,anchor) VALUES (?,?,?,?)`), id, serverID, 0, "")
		cp.Position = 0
	}
	if err == nil && cp.ServerID != serverID {
		return cp, errors.New("log source is already assigned to another server")
	}
	return cp, err
}
func (s *Store) AppendEvents(ctx context.Context, old, next Checkpoint, events []Event) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`UPDATE ingestion_sources SET position=?,anchor=? WHERE id=? AND position=? AND anchor=?`), next.Position, next.Anchor, old.SourceID, old.Position, old.Anchor)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("checkpoint conflict: another importer advanced this source")
	}
	if err := s.insertEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Events(ctx context.Context, serverID string) ([]Event, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT id,server_id,source_id,position,kind,payload,ingested_at FROM events WHERE server_id=? AND kind NOT IN ('ScriptReport','StatsStreamReset','ImportedPlayerName') ORDER BY ingested_at DESC,source_id DESC,position DESC LIMIT 100`), serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Event, 0)
	for rows.Next() {
		var v Event
		if err := rows.Scan(&v.ID, &v.ServerID, &v.SourceID, &v.Position, &v.Kind, &v.Payload, &v.IngestedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
