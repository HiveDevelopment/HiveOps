package database

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/identity"
	"github.com/HiveSoftware/HiveOps/internal/security"
)

// Some IW4x servers write chat to their log but no joins or quits. For those,
// connections are opened and closed from the server's own player list.

// SilentSource is a followed log that has never recorded a join.
type SilentSource struct{ ServerID, SourceID string }

// SilentSources lists such logs on servers HiveOps may control.
func (s *Store) SilentSources(ctx context.Context) ([]SilentSource, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT l.server_id,l.source_id FROM log_streams l JOIN rcon_settings r ON r.server_id=l.server_id WHERE r.allow_control=1 AND NOT EXISTS(SELECT 1 FROM player_sessions p WHERE p.source_id=l.source_id AND p.start_kind='join') ORDER BY l.server_id,l.source_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SilentSource{}
	for rows.Next() {
		var v SilentSource
		if err = rows.Scan(&v.ServerID, &v.SourceID); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

// SeenPlayer is one row of a player list.
type SeenPlayer struct {
	GUID, Name string
	Slot       int
}

// SyncConnections opens a connection for each listed player who has none and
// closes those of players known to have gone. It shares the journal projection's
// lock and does nothing while log lines are still waiting to be projected.
func (s *Store) SyncConnections(ctx context.Context, source SilentSource, seen []SeenPlayer, gone []string, now int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE player_session_progress SET cursor_sequence=cursor_sequence WHERE id=1`); err != nil {
		return err
	}
	var cursor, through int64
	if err = tx.QueryRowContext(ctx, `SELECT p.cursor_sequence,(SELECT COALESCE(MAX(sequence),0) FROM event_outbox) FROM player_session_progress p WHERE p.id=1`).Scan(&cursor, &through); err != nil {
		return err
	}
	if cursor < through {
		return nil
	}
	var game string
	err = tx.QueryRowContext(ctx, s.Bind(`SELECT g.game FROM log_streams l JOIN game_servers g ON g.id=l.server_id WHERE l.server_id=? AND l.source_id=?`), source.ServerID, source.SourceID).Scan(&game)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // the log was rotated or removed meanwhile
	} else if err != nil {
		return err
	}
	if err = s.sessionSource(ctx, tx, source.ServerID, source.SourceID); err != nil {
		return err
	}
	for _, guid := range gone {
		if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET ended_at=last_observed_at,end_reason='left' WHERE source_id=? AND LOWER(guid)=? AND end_reason=''`), source.SourceID, strings.ToLower(guid)); err != nil {
			return err
		}
	}
	var match, mapName string
	var active int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT match_id,map_name,match_active FROM player_session_sources WHERE source_id=?`), source.SourceID).Scan(&match, &mapName, &active); err != nil {
		return err
	}
	for _, v := range seen {
		if !RealIdentity(v.GUID) || len(v.GUID) > 128 {
			continue
		}
		player, slot := identity.ID(game, v.GUID), strconv.Itoa(v.Slot)
		if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET ended_at=last_observed_at,end_reason='slot_reused' WHERE source_id=? AND end_reason='' AND ((slot=? AND player_id<>?) OR (player_id=? AND slot<>?))`), source.SourceID, slot, player, player, slot); err != nil {
			return err
		}
		var session string
		err = tx.QueryRowContext(ctx, s.Bind(`SELECT id FROM player_sessions WHERE source_id=? AND player_id=? AND end_reason=''`), source.SourceID, player).Scan(&session)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			session = security.Token()
			_, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO player_sessions(id,server_id,source_id,player_id,guid,name,slot,start_kind,started_at,last_observed_at,ended_at,end_reason,duration_seconds) VALUES (?,?,?,?,?,?,?,'status',?,?,0,'',0)`), session, source.ServerID, source.SourceID, player, v.GUID, identity.Name(v.Name, v.GUID), slot, now, now)
		case err == nil:
			_, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET last_observed_at=? WHERE id=?`), now, session)
		}
		if err != nil {
			return err
		}
		if active == 1 {
			if err = s.addMatchPresence(ctx, tx, session, match, mapName, now); err != nil {
				return err
			}
		}
	}
	if len(seen) > 0 {
		if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_session_sources SET last_observed_at=? WHERE source_id=?`), now, source.SourceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
