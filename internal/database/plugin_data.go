package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// PluginChange stores something that somebody changed on a page of a plugin, with a
// line in the audit log. What they may do is checked again as part of it.
func (s *Store) PluginChange(ctx context.Context, actor, permission, action, target string, change func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT role FROM users WHERE id=?`), actor).Scan(&role); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !s.Allowed(role, permission) {
		return ErrAccessDenied
	}
	if err = change(tx); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor, action, target); err != nil {
		return err
	}
	return tx.Commit()
}

// JournalLine is one stored log line with the game it is from.
type JournalLine struct {
	Sequence, At       int64
	Server, Game, Kind string
	Source, Text       string
}

// JournalLines reads the journal of some servers after a sequence, in order. next is
// where to go on from: everything up to it has been looked at. The lines are only
// read, never changed.
func (s *Store) JournalLines(ctx context.Context, servers []string, after int64, limit int) (lines []JournalLine, next int64, err error) {
	next = after
	if len(servers) == 0 {
		return nil, next, nil
	}
	var through int64
	if err = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0) FROM event_outbox`).Scan(&through); err != nil || through <= after {
		return nil, next, err
	}
	for next < through && len(lines) < limit {
		if lines, next, err = s.journalWindow(ctx, servers, lines, next, through, limit); err != nil {
			return nil, after, err
		}
	}
	return lines, next, nil
}

// journalWindow looks at the next lines of all servers and keeps those of some. Naming
// the servers in the query makes SQLite sort their whole journal for every call.
func (s *Store) journalWindow(ctx context.Context, servers []string, lines []JournalLine, after, through int64, limit int) ([]JournalLine, int64, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT o.sequence,COALESCE(e.server_id,''),COALESCE(g.game,''),COALESCE(e.kind,''),COALESCE(e.source_id,''),COALESCE(SUBSTR(e.payload,1,262145),''),COALESCE(e.ingested_at,0) FROM (SELECT sequence,event_id FROM event_outbox WHERE sequence>? AND sequence<=? ORDER BY sequence LIMIT ?) o LEFT JOIN events e ON e.id=o.event_id LEFT JOIN game_servers g ON g.id=e.server_id ORDER BY o.sequence`), after, through, limit)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var v JournalLine
		var payload string
		if err = rows.Scan(&v.Sequence, &v.Server, &v.Game, &v.Kind, &v.Source, &payload, &v.At); err != nil {
			return nil, after, err
		}
		seen, after = seen+1, v.Sequence
		if v.Game == "" || !slices.Contains(servers, v.Server) {
			continue
		}
		var record struct {
			Raw []byte `json:"raw_base64"`
		}
		// A record that cannot be read has no line. The next one still counts.
		if len(payload) <= 262144 && json.Unmarshal([]byte(payload), &record) == nil {
			v.Text = strings.TrimRight(string([]rune(string(record.Raw))), "\r\n")
		}
		if lines = append(lines, v); len(lines) == limit {
			return lines, after, rows.Err()
		}
	}
	if err = rows.Err(); err == nil && seen < limit {
		after = through
	}
	return lines, after, err
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// FollowedLog says what a journal source is: "log" for a followed game log, "file"
// for the statistics file of the HiveOps game script, or empty for an import.
func (s *Store) FollowedLog(ctx context.Context, server, source string) (string, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	return (&statProjection{s: s, ctx: ctx, tx: tx}).origin(server, source)
}

// MapDuring is the map that most checks of the server saw in a period, or empty when
// there were none. It is only known for the last day.
func (s *Store) MapDuring(ctx context.Context, server string, from, to int64) (string, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT map_name,COUNT(*) FROM population_maps WHERE server_id=? AND bucket>=? AND bucket<=? GROUP BY map_name ORDER BY COUNT(*) DESC,map_name LIMIT 1`), server, from, to)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	name, n := "", 0
	if rows.Next() {
		err = rows.Scan(&name, &n)
	}
	if err == nil {
		err = rows.Err()
	}
	return name, err
}

// StatServers lists the servers whose statistics a scope may see.
func (s *Store) StatServers(ctx context.Context, scope StatScope) ([]StatServer, error) {
	return s.statServers(ctx, scope)
}
