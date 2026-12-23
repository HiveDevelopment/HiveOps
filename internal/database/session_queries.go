package database

import (
	"context"
	"database/sql"
)

type PlayerSession struct {
	ID              string `json:"id"`
	ServerID        string `json:"server_id"`
	ServerName      string `json:"server_name"`
	SourceID        string `json:"source_id"`
	PlayerID        string `json:"player_id"`
	GUID            string `json:"guid"`
	Name            string `json:"name"`
	Slot            string `json:"slot"`
	StartKind       string `json:"start_kind"`
	StartedAt       int64  `json:"started_at"`
	LastObservedAt  int64  `json:"last_observed_at"`
	EndedAt         int64  `json:"ended_at"`
	EndReason       string `json:"end_reason"`
	DurationSeconds int64  `json:"duration_seconds"`
	LiveSource      bool   `json:"live_source"`
	State           string `json:"state"`
	CurrentMatchID  string `json:"current_match_id"`
	CurrentMap      string `json:"current_map"`
	MatchCount      int64  `json:"match_count"`
	MatchSeconds    int64  `json:"match_seconds"`
}
type PlayerPlaytime struct {
	ServerID     string `json:"server_id"`
	ServerName   string `json:"server_name"`
	SessionCount int64  `json:"session_count"`
	Seconds      *int64 `json:"seconds"`
	Reason       string `json:"reason,omitempty"`
}
type SessionPage struct {
	DirectoryPage[PlayerSession]
	Servers        []PlayerPlaytime `json:"servers"`
	ServersLimited bool             `json:"servers_limited"`
}
type MatchPresence struct {
	MatchID         string `json:"match_id"`
	MapName         string `json:"map_name"`
	Team            string `json:"team"`
	FirstObservedAt int64  `json:"first_observed_at"`
	LastObservedAt  int64  `json:"last_observed_at"`
	DurationSeconds int64  `json:"duration_seconds"`
}

func (s *Store) sessionVisibility(actor, server, player string, open bool) (string, []any) {
	where := AccessPredicate("p.server_id") + s.withoutBots("p.guid")
	args := []any{actor}
	if server != "" {
		where += " AND p.server_id=?"
		args = append(args, server)
	}
	if player != "" {
		where += " AND p.player_id=?"
		args = append(args, player)
	}
	if open {
		where += " AND p.end_reason=''"
	}
	return where, args
}

// All row selection and aggregates apply the current server grants first. No
// global player/name table or public publication policy participates here.
func (s *Store) PlayerSessions(ctx context.Context, actor, server, player string, open bool, page, size int, now int64) (SessionPage, error) {
	base, err := directoryPage[PlayerSession](page, size, 100)
	result := SessionPage{DirectoryPage: base, Servers: []PlayerPlaytime{}}
	if err != nil {
		return result, err
	}
	if actor == "" {
		return result, ErrAccessDenied
	}
	ready, err := s.SessionHistoryReady(ctx)
	if err != nil {
		return result, err
	}
	if !ready {
		return result, ErrSessionHistoryPending
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	where, args := s.sessionVisibility(actor, server, player, open)
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_sessions p WHERE `+where), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	if player != "" && result.Total == 0 {
		// An empty open-only page is legitimate when visible history exists.
		visible, visibleArgs := s.sessionVisibility(actor, server, player, false)
		var n int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_sessions p WHERE `+visible), visibleArgs...).Scan(&n); err != nil {
			return result, err
		}
		if n == 0 {
			return result, sql.ErrNoRows
		}
	}
	query := `SELECT p.id,p.server_id,g.name,p.source_id,p.player_id,p.guid,p.name,p.slot,p.start_kind,p.started_at,p.last_observed_at,p.ended_at,p.end_reason,p.duration_seconds,CASE WHEN k.source_id IS NULL THEN 0 ELSE 1 END,x.match_id,x.map_name,x.match_active,x.last_observed_at,(SELECT COUNT(*) FROM log_streams l WHERE l.server_id=p.server_id),(SELECT COUNT(*) FROM log_streams l WHERE l.server_id=p.server_id AND l.source_id=p.source_id),(SELECT COUNT(*) FROM player_match_presence m WHERE m.session_id=p.id),(SELECT COALESCE(SUM(m.duration_seconds),0) FROM player_match_presence m WHERE m.session_id=p.id) FROM player_sessions p JOIN game_servers g ON g.id=p.server_id JOIN player_session_sources x ON x.source_id=p.source_id LEFT JOIN player_session_live_sources k ON k.source_id=p.source_id AND k.server_id=p.server_id WHERE ` + where + ` ORDER BY p.started_at DESC,CASE WHEN p.ended_at=0 THEN 0 ELSE 1 END,p.id DESC LIMIT ? OFFSET ?`
	pageArgs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := tx.QueryContext(ctx, s.Bind(query), pageArgs...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v PlayerSession
		var live, active, streams, current int
		var match, mapName string
		var at int64
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.SourceID, &v.PlayerID, &v.GUID, &v.Name, &v.Slot, &v.StartKind, &v.StartedAt, &v.LastObservedAt, &v.EndedAt, &v.EndReason, &v.DurationSeconds, &live, &match, &mapName, &active, &at, &streams, &current, &v.MatchCount, &v.MatchSeconds); err != nil {
			rows.Close()
			return result, err
		}
		v.LiveSource = live == 1
		v.State = "unconfirmed"
		if v.EndReason != "" {
			v.State = "closed"
		} else if !v.LiveSource {
			v.State = "historical"
		} else if streams == 1 && current == 1 && at > 0 && now >= at && now-at <= 90000 {
			v.State = "observed"
			if active == 1 {
				v.CurrentMatchID = match
				v.CurrentMap = mapName
			}
		}
		result.Items = append(result.Items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	// Totals cover all permitted history for this player/server, independent of
	// page/open filtering. Imports and ambiguous parallel streams never add time.
	where, args = s.sessionVisibility(actor, server, player, false)
	rows, err = tx.QueryContext(ctx, s.Bind(`SELECT p.server_id,g.name,COUNT(*),SUM(CASE WHEN k.source_id IS NOT NULL THEN p.duration_seconds ELSE 0 END),SUM(CASE WHEN k.source_id IS NOT NULL THEN 1 ELSE 0 END),(SELECT COUNT(*) FROM log_streams l WHERE l.server_id=p.server_id) FROM player_sessions p JOIN game_servers g ON g.id=p.server_id LEFT JOIN player_session_live_sources k ON k.source_id=p.source_id AND k.server_id=p.server_id WHERE `+where+` GROUP BY p.server_id,g.name ORDER BY p.server_id LIMIT 1001`), args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v PlayerPlaytime
		var seconds, known, streams int64
		if err = rows.Scan(&v.ServerID, &v.ServerName, &v.SessionCount, &seconds, &known, &streams); err != nil {
			rows.Close()
			return result, err
		}
		if streams == 1 && known > 0 {
			v.Seconds = &seconds
		} else {
			v.Reason = "No single authoritative live log stream; imported/parallel sources are excluded"
		}
		result.Servers = append(result.Servers, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if len(result.Servers) > 1000 {
		result.ServersLimited = true
		result.Servers = result.Servers[:1000]
	}
	result.DirectoryPage = finishDirectoryPage(result.DirectoryPage)
	return result, tx.Commit()
}

func (s *Store) SessionMatches(ctx context.Context, actor, id string) ([]MatchPresence, bool, error) {
	result := []MatchPresence{}
	ready, err := s.SessionHistoryReady(ctx)
	if err != nil {
		return result, false, err
	}
	if !ready {
		return result, false, ErrSessionHistoryPending
	}
	var visible int
	if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_sessions p WHERE p.id=? AND `+AccessPredicate("p.server_id")), id, actor).Scan(&visible); err != nil {
		return result, false, err
	}
	if visible == 0 {
		return result, false, sql.ErrNoRows
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT m.match_id,m.map_name,m.team,m.first_observed_at,m.last_observed_at,m.duration_seconds FROM player_match_presence m JOIN player_sessions p ON p.id=m.session_id WHERE p.id=? AND `+AccessPredicate("p.server_id")+` ORDER BY m.first_observed_at DESC,m.match_id DESC LIMIT 101`), id, actor)
	if err != nil {
		return result, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var v MatchPresence
		if err = rows.Scan(&v.MatchID, &v.MapName, &v.Team, &v.FirstObservedAt, &v.LastObservedAt, &v.DurationSeconds); err != nil {
			return result, false, err
		}
		result = append(result, v)
	}
	if err = rows.Err(); err != nil {
		return result, false, err
	}
	limited := len(result) > 100
	if limited {
		result = result[:100]
	}
	return result, limited, nil
}
