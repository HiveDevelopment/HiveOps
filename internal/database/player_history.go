package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

var ErrPlayerHistoryPending = errors.New("Player history is being prepared; retry shortly. An owner can check diagnostics if this persists.")

func (s *Store) migratePlayerHistory(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS player_observations(event_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,game VARCHAR(32) NOT NULL,guid VARCHAR(128) NOT NULL,name VARCHAR(255) NOT NULL,observed_at BIGINT NOT NULL,sequence BIGINT NOT NULL,PRIMARY KEY(event_id,player_id),UNIQUE(server_id,player_id,sequence,event_id),UNIQUE(player_id,observed_at,sequence,event_id),FOREIGN KEY(event_id) REFERENCES events(id),FOREIGN KEY(server_id) REFERENCES game_servers(id))`,
		`CREATE TABLE IF NOT EXISTS player_history_progress(id INTEGER PRIMARY KEY,cursor_sequence BIGINT NOT NULL,through_sequence BIGINT NOT NULL)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("player history migration failed")
		}
	}
	var count int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_history_progress WHERE id=1`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO player_history_progress(id,cursor_sequence,through_sequence) SELECT 1,0,COALESCE(MAX(sequence),0) FROM event_outbox`); err != nil {
			return err
		}
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 9, time.Now().Unix())
	return err
}

// The common lock serializes the backfill with live observation insertion.
func (s *Store) LockPlayerHistory(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE player_history_progress SET cursor_sequence=cursor_sequence WHERE id=1`)
	return err
}
func (s *Store) PlayerHistoryReady(ctx context.Context) (bool, error) {
	var cursor, through int64
	err := s.DB.QueryRowContext(ctx, `SELECT cursor_sequence,through_sequence FROM player_history_progress WHERE id=1`).Scan(&cursor, &through)
	return cursor >= through, err
}
func (s *Store) RecordPlayerObservations(ctx context.Context, tx *sql.Tx, eventID, server, game, kind string, fields map[string]string, at, sequence int64) error {
	for guid, name := range identity.Observations(kind, fields) {
		id := identity.ID(game, guid)
		var exists int
		if err := tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_observations WHERE event_id=? AND player_id=?`), eventID, id).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO player_observations(event_id,player_id,server_id,game,guid,name,observed_at,sequence) VALUES (?,?,?,?,?,?,?,?)`), eventID, id, server, game, guid, identity.Name(name, guid), at, sequence); err != nil {
			return err
		}
	}
	return nil
}

// BackfillPlayerHistory attributes only processed records, preserving their
// payloads, acknowledgements and global projections. Pending records are covered
// by normal processing. Cursor movement and new facts commit together.
func (s *Store) BackfillPlayerHistory(ctx context.Context) (int, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if err := s.LockPlayerHistory(ctx, tx); err != nil {
		return 0, false, err
	}
	var cursor, through int64
	if err := tx.QueryRowContext(ctx, `SELECT cursor_sequence,through_sequence FROM player_history_progress WHERE id=1`).Scan(&cursor, &through); err != nil {
		return 0, false, err
	}
	if cursor >= through {
		return 0, true, nil
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT o.sequence,o.processed,e.id,e.server_id,g.game,e.kind,e.payload,e.ingested_at FROM event_outbox o JOIN events e ON e.id=o.event_id JOIN game_servers g ON g.id=e.server_id WHERE o.sequence>? AND o.sequence<=? ORDER BY o.sequence LIMIT 128`), cursor, through)
	if err != nil {
		return 0, false, err
	}
	type event struct {
		sequence, at                    int64
		processed                       int
		id, server, game, kind, payload string
	}
	batch := make([]event, 0, 128)
	for rows.Next() {
		var v event
		if err := rows.Scan(&v.sequence, &v.processed, &v.id, &v.server, &v.game, &v.kind, &v.payload, &v.at); err != nil {
			rows.Close()
			return 0, false, err
		}
		batch = append(batch, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, false, err
	}
	for _, v := range batch {
		if v.processed == 1 {
			var record struct {
				Fields map[string]string `json:"fields"`
			}
			if err := json.Unmarshal([]byte(v.payload), &record); err != nil {
				return 0, false, errors.New("invalid historical event payload")
			}
			if err := s.RecordPlayerObservations(ctx, tx, v.id, v.server, v.game, v.kind, record.Fields, v.at, v.sequence); err != nil {
				return 0, false, err
			}
		}
		cursor = v.sequence
	}
	if len(batch) < 128 {
		cursor = through
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_history_progress SET cursor_sequence=? WHERE id=1`), cursor); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return len(batch), cursor >= through, nil
}
