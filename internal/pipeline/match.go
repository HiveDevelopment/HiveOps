package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

var matchMap = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func (p *Processor) match(ctx context.Context, tx *sql.Tx, event pending, f map[string]string) error {
	switch event.kind {
	case "MatchStarted":
		var live int
		if err := tx.QueryRowContext(ctx, p.store.Bind(`SELECT COUNT(*) FROM log_streams WHERE server_id=? AND source_id=?`), event.server, event.source).Scan(&live); err != nil {
			return err
		}
		if live != 1 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, p.store.Bind(`DELETE FROM match_counts WHERE server_id=?`), event.server); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, p.store.Bind(`DELETE FROM current_matches WHERE server_id=?`), event.server); err != nil {
			return err
		}
		name := f["map"]
		if !matchMap.MatchString(name) {
			name = ""
		}
		_, err := tx.ExecContext(ctx, p.store.Bind(`INSERT INTO current_matches(server_id,match_id,map_name,source_id,active) VALUES (?,?,?,?,1)`), event.server, event.id, name, event.source)
		return err
	case "MatchEnded", "GameShutdown", "LogStreamReset":
		_, err := tx.ExecContext(ctx, p.store.Bind(`UPDATE current_matches SET active=0 WHERE server_id=?`), event.server)
		return err
	case "PlayerKill":
		var active int
		var source string
		err := tx.QueryRowContext(ctx, p.store.Bind(`SELECT active,source_id FROM current_matches WHERE server_id=?`), event.server).Scan(&active, &source)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if active != 1 {
			return nil
		}
		if source != event.source {
			_, err := tx.ExecContext(ctx, p.store.Bind(`UPDATE current_matches SET active=0 WHERE server_id=?`), event.server)
			return err
		}
		victim, attacker := strings.ToLower(f["victim_guid"]), strings.ToLower(f["attacker_guid"])
		add := func(guid string, k, d int) error {
			if guid == "" || len(guid) > 128 {
				return nil
			}
			var n int
			if err := tx.QueryRowContext(ctx, p.store.Bind(`SELECT COUNT(*) FROM match_counts WHERE server_id=? AND guid=?`), event.server, guid).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				_, err := tx.ExecContext(ctx, p.store.Bind(`INSERT INTO match_counts(server_id,guid,kills,deaths) VALUES (?,?,?,?)`), event.server, guid, k, d)
				return err
			}
			_, err := tx.ExecContext(ctx, p.store.Bind(`UPDATE match_counts SET kills=kills+?,deaths=deaths+? WHERE server_id=? AND guid=?`), k, d, event.server, guid)
			return err
		}
		if err := add(victim, 0, 1); err != nil {
			return err
		}
		if attacker != victim && f["attacker_team"] != "world" {
			return add(attacker, 1, 0)
		}
	}
	return nil
}
