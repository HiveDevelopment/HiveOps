package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

var ErrSessionHistoryPending = errors.New("connection history is being prepared; retry shortly")

func (s *Store) migratePlayerSessions(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS player_sessions(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,source_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,guid VARCHAR(128) NOT NULL,name VARCHAR(255) NOT NULL,slot VARCHAR(16) NOT NULL,start_kind VARCHAR(16) NOT NULL,started_at BIGINT NOT NULL,last_observed_at BIGINT NOT NULL,ended_at BIGINT NOT NULL,end_reason VARCHAR(32) NOT NULL,duration_seconds BIGINT NOT NULL,UNIQUE(source_id,end_reason,id),UNIQUE(server_id,player_id,id),UNIQUE(player_id,server_id,id),FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS player_session_sources(source_id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,previous_source_id VARCHAR(64) NOT NULL,clock_seconds BIGINT NOT NULL,last_observed_at BIGINT NOT NULL,match_id VARCHAR(64) NOT NULL,map_name VARCHAR(64) NOT NULL,match_active INTEGER NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS player_session_live_sources(source_id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS player_match_presence(session_id VARCHAR(64) NOT NULL,match_id VARCHAR(64) NOT NULL,map_name VARCHAR(64) NOT NULL,team VARCHAR(64) NOT NULL,first_observed_at BIGINT NOT NULL,last_observed_at BIGINT NOT NULL,duration_seconds BIGINT NOT NULL,PRIMARY KEY(session_id,match_id),FOREIGN KEY(session_id) REFERENCES player_sessions(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS player_session_progress(id INTEGER PRIMARY KEY,cursor_sequence BIGINT NOT NULL)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("player sessions migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO player_session_progress(id,cursor_sequence) SELECT 1,0 WHERE NOT EXISTS(SELECT 1 FROM player_session_progress WHERE id=1)`); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 11, time.Now().Unix())
	return err
}

// Classification propagates only through internally recorded rotation links on
// the same server. Standalone imports never enter the live playtime aggregate.
const liveSessionCandidate = `(EXISTS(SELECT 1 FROM log_streams l WHERE l.source_id=x.source_id AND l.server_id=x.server_id) OR EXISTS(SELECT 1 FROM player_session_live_sources k WHERE k.source_id=x.previous_source_id AND k.server_id=x.server_id) OR EXISTS(SELECT 1 FROM player_session_sources n JOIN player_session_live_sources k ON k.source_id=n.source_id AND k.server_id=n.server_id WHERE n.previous_source_id=x.source_id AND n.server_id=x.server_id))`

func (s *Store) SessionHistoryReady(ctx context.Context) (bool, error) {
	var cursor, through, unresolved int64
	if err := s.DB.QueryRowContext(ctx, `SELECT p.cursor_sequence,(SELECT COALESCE(MAX(sequence),0) FROM event_outbox) FROM player_session_progress p WHERE p.id=1`).Scan(&cursor, &through); err != nil {
		return false, err
	}
	if cursor < through {
		return false, nil
	}
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_session_sources x WHERE NOT EXISTS(SELECT 1 FROM player_session_live_sources k WHERE k.source_id=x.source_id) AND `+liveSessionCandidate).Scan(&unresolved)
	return unresolved == 0, err
}

// ProjectPlayerSessions is a separate, resumable journal projection. Historical
// preparation and live arrivals share the same ordered cursor/transaction. Raw
// records, processing acknowledgements and existing player statistics are untouched.
func (s *Store) ProjectPlayerSessions(ctx context.Context) (int, error) {
	// Avoid taking the projection write lock on every idle poll. Pending source
	// classification counts as work even when the journal cursor is caught up.
	if ready, err := s.SessionHistoryReady(ctx); err != nil || ready {
		return 0, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE player_session_progress SET cursor_sequence=cursor_sequence WHERE id=1`); err != nil {
		return 0, err
	}
	var cursor int64
	if err = tx.QueryRowContext(ctx, `SELECT cursor_sequence FROM player_session_progress WHERE id=1`).Scan(&cursor); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT o.sequence,e.id,e.server_id,e.source_id,e.kind,SUBSTR(e.payload,1,262145),e.ingested_at,g.game FROM event_outbox o JOIN events e ON e.id=o.event_id JOIN game_servers g ON g.id=e.server_id WHERE o.sequence>? ORDER BY o.sequence LIMIT 128`), cursor)
	if err != nil {
		return 0, err
	}
	type event struct {
		seq, at                                 int64
		id, server, source, kind, payload, game string
	}
	batch := make([]event, 0, 128)
	for rows.Next() {
		var e event
		if err = rows.Scan(&e.seq, &e.id, &e.server, &e.source, &e.kind, &e.payload, &e.at, &e.game); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	for _, e := range batch {
		if len(e.payload) > 262144 {
			return 0, errors.New("oversized session journal payload; original retained")
		}
		var record struct {
			Seconds  *int64            `json:"game_seconds"`
			Fields   map[string]string `json:"fields"`
			Previous string            `json:"previous_source_id"`
		}
		if json.Unmarshal([]byte(e.payload), &record) != nil {
			return 0, errors.New("invalid session journal payload")
		}
		if err = s.projectSessionEvent(ctx, tx, e.id, e.server, e.source, e.kind, e.game, e.at, record.Seconds, record.Fields, record.Previous); err != nil {
			return 0, err
		}
		cursor = e.seq
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_session_progress SET cursor_sequence=? WHERE id=1`), cursor); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO player_session_live_sources(source_id,server_id) SELECT x.source_id,x.server_id FROM player_session_sources x WHERE NOT EXISTS(SELECT 1 FROM player_session_live_sources k WHERE k.source_id=x.source_id) AND `+liveSessionCandidate)
	if err != nil {
		return 0, err
	}
	classified, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(batch) + int(classified), nil
}

func (s *Store) sessionSource(ctx context.Context, tx *sql.Tx, server, source string) error {
	_, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO player_session_sources(source_id,server_id,previous_source_id,clock_seconds,last_observed_at,match_id,map_name,match_active) SELECT ?,?,'',-1,0,'','',0 WHERE NOT EXISTS(SELECT 1 FROM player_session_sources WHERE source_id=?)`), source, server, source)
	return err
}

func (s *Store) projectSessionEvent(ctx context.Context, tx *sql.Tx, id, server, source, kind, game string, at int64, seconds *int64, f map[string]string, previous string) error {
	if err := s.sessionSource(ctx, tx, server, source); err != nil {
		return err
	}
	closeSource := func(src, reason string) error {
		_, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET ended_at=last_observed_at,end_reason=? WHERE source_id=? AND server_id=? AND end_reason=''`), reason, src, server)
		return err
	}
	if kind == "LogStreamReset" {
		var valid int
		if err := tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM ingestion_sources WHERE id=? AND server_id=?`), previous, server).Scan(&valid); err != nil {
			return err
		}
		if valid == 1 && previous != source {
			if err := s.sessionSource(ctx, tx, server, previous); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_session_sources SET previous_source_id=? WHERE source_id=?`), previous, source); err != nil {
				return err
			}
			if err := closeSource(previous, "source_boundary"); err != nil {
				return err
			}
		}
		return nil
	}
	if seconds == nil || *seconds < 0 {
		return nil
	}
	var clock int64
	var matchID, mapName string
	var active int
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT clock_seconds,match_id,map_name,match_active FROM player_session_sources WHERE source_id=?`), source).Scan(&clock, &matchID, &mapName, &active); err != nil {
		return err
	}
	delta := int64(0)
	if kind != "MatchStarted" && clock >= 0 {
		delta = *seconds - clock
		if delta < 0 || delta > 86400 {
			reason := "clock_reset"
			if delta > 86400 {
				reason = "clock_gap"
			}
			if err := closeSource(source, reason); err != nil {
				return err
			}
			active = 0
			delta = 0
		}
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET duration_seconds=duration_seconds+?,last_observed_at=? WHERE source_id=? AND end_reason='' AND start_kind<>'status'`), delta, at, source); err != nil {
		return err
	}
	// A connection found in the player list can begin while the log is silent, so
	// it never gets more time than has passed since then.
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET duration_seconds=CASE WHEN (duration_seconds+?)*1000>?-started_at THEN (?-started_at)/1000 ELSE duration_seconds+? END,last_observed_at=? WHERE source_id=? AND end_reason='' AND start_kind='status' AND started_at<=?`), delta, at, at, delta, at, source, at); err != nil {
		return err
	}
	if active == 1 {
		if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_match_presence SET duration_seconds=duration_seconds+?,last_observed_at=? WHERE match_id=? AND session_id IN(SELECT id FROM player_sessions WHERE source_id=? AND end_reason='' AND start_kind<>'status')`), delta, at, matchID, source); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_match_presence SET duration_seconds=CASE WHEN (duration_seconds+?)*1000>?-first_observed_at THEN (?-first_observed_at)/1000 ELSE duration_seconds+? END,last_observed_at=? WHERE match_id=? AND first_observed_at<=? AND session_id IN(SELECT id FROM player_sessions WHERE source_id=? AND end_reason='' AND start_kind='status')`), delta, at, at, delta, at, matchID, at, source); err != nil {
			return err
		}
	}
	if kind == "MatchStarted" {
		matchID = id
		mapName = f["map"]
		if len(mapName) > 64 {
			mapName = ""
		}
		active = 1
	}
	if kind == "MatchEnded" || kind == "GameShutdown" {
		active = 0
	}
	if kind == "GameShutdown" {
		if err := closeSource(source, "shutdown"); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_session_sources SET clock_seconds=?,last_observed_at=?,match_id=?,map_name=?,match_active=? WHERE source_id=?`), *seconds, at, matchID, mapName, active, source); err != nil {
		return err
	}
	guid, slot := f["guid"], f["slot"]
	if len(guid) > 0 && len(guid) <= 128 && (kind == "PlayerConnected" || kind == "PlayerDisconnected" || kind == "PlayerTeamChanged" || kind == "ChatMessage") {
		number, err := strconv.ParseUint(slot, 10, 16)
		if err != nil {
			return nil
		}
		slot = strconv.FormatUint(number, 10)
		player := identity.ID(game, guid)
		// A quit never proves who occupies a slot now: a late quit from an earlier
		// occupant must not close the connection that replaced it.
		if kind != "PlayerDisconnected" {
			if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET ended_at=last_observed_at,end_reason='slot_reused' WHERE source_id=? AND end_reason='' AND ((slot=? AND player_id<>?) OR (player_id=? AND slot<>?))`), source, slot, player, player, slot); err != nil {
				return err
			}
		}
		var session string
		err = tx.QueryRowContext(ctx, s.Bind(`SELECT id FROM player_sessions WHERE source_id=? AND player_id=? AND slot=? AND end_reason=''`), source, player, slot).Scan(&session)
		if errors.Is(err, sql.ErrNoRows) {
			startKind := "observed"
			endReason := ""
			ended := int64(0)
			if kind == "PlayerConnected" {
				startKind = "join"
			}
			if kind == "PlayerDisconnected" {
				startKind = "quit_only"
				endReason = "quit"
				ended = at
			}
			session = id
			if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO player_sessions(id,server_id,source_id,player_id,guid,name,slot,start_kind,started_at,last_observed_at,ended_at,end_reason,duration_seconds) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,0)`), id, server, source, player, guid, identity.Name(f["name"], guid), slot, startKind, at, at, ended, endReason); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET name=?,last_observed_at=? WHERE id=?`), identity.Name(f["name"], guid), at, session); err != nil {
				return err
			}
			if kind == "PlayerDisconnected" {
				if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_sessions SET ended_at=?,end_reason='quit' WHERE id=?`), at, session); err != nil {
					return err
				}
			}
		}
		if active == 1 && kind != "PlayerDisconnected" {
			if err := s.addMatchPresence(ctx, tx, session, matchID, mapName, at); err != nil {
				return err
			}
			if kind == "PlayerTeamChanged" && len(f["team"]) <= 64 {
				if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_match_presence SET team=? WHERE session_id=? AND match_id=?`), f["team"], session, matchID); err != nil {
					return err
				}
			}
		}
	}
	if kind == "MatchStarted" {
		_, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO player_match_presence(session_id,match_id,map_name,team,first_observed_at,last_observed_at,duration_seconds) SELECT p.id,?,?,'',?,?,0 FROM player_sessions p WHERE p.source_id=? AND p.end_reason='' AND NOT EXISTS(SELECT 1 FROM player_match_presence m WHERE m.session_id=p.id AND m.match_id=?)`), matchID, mapName, at, at, source, matchID)
		return err
	}
	return nil
}

func (s *Store) addMatchPresence(ctx context.Context, tx *sql.Tx, session, match, mapName string, at int64) error {
	_, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO player_match_presence(session_id,match_id,map_name,team,first_observed_at,last_observed_at,duration_seconds) SELECT ?,?,?,'',?,?,0 WHERE NOT EXISTS(SELECT 1 FROM player_match_presence WHERE session_id=? AND match_id=?)`), session, match, mapName, at, at, session, match)
	return err
}
