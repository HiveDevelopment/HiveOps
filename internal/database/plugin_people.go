package database

import (
	"context"
	"slices"
)

// Standing is a ban or a flag that is in force for a player.
type Standing struct {
	Banned, Flagged bool
	Since           int64 // of the ban
}

// Standings lists who is banned for good or flagged, as far as the actor may see it.
func (s *Store) Standings(ctx context.Context, actor string, now int64) (map[string]Standing, error) {
	visible, args := penaltyVisibility(actor)
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.player_id,p.kind,p.created_at FROM player_penalties p WHERE p.kind IN ('ban','flag') AND p.lifted_at=0 AND (p.expires_at=0 OR p.expires_at>?) AND `+visible), append([]any{now}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]Standing{}
	for rows.Next() {
		var player, kind string
		var at int64
		if err = rows.Scan(&player, &kind, &at); err != nil {
			return nil, err
		}
		v := result[player]
		if kind == PenaltyBan {
			v.Banned, v.Since = true, max(v.Since, at)
		} else {
			v.Flagged = true
		}
		result[player] = v
	}
	return result, rows.Err()
}

// ModeratedServers lists the servers where somebody may kick, or may ban.
func (s *Store) ModeratedServers(ctx context.Context, actor string, ban bool) (map[string]bool, error) {
	roles := kickRoles
	if ban {
		roles = banRoles
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT g.id FROM game_servers g WHERE `+moderatorPredicate("g.id", roles)), actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

// SeenAddress is where one account connected to one server from.
type SeenAddress struct {
	Player, Server, Address string
	First, Last             int64
}

// AddressesSince lists the addresses that servers saw from a moment on. Callers must
// have checked that whoever reads them may.
func (s *Store) AddressesSince(ctx context.Context, servers []string, since int64) ([]SeenAddress, error) {
	if len(servers) == 0 {
		return nil, nil
	}
	args := []any{since}
	for _, id := range servers {
		args = append(args, id)
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT player_id,server_id,address,first_seen_at,last_seen_at FROM player_addresses WHERE last_seen_at>=? AND server_id IN (`+marks(len(servers))+`)`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []SeenAddress{}
	for rows.Next() {
		var v SeenAddress
		if err = rows.Scan(&v.Player, &v.Server, &v.Address, &v.First, &v.Last); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

// Acquaintance is how long servers have known an account.
type Acquaintance struct {
	First       int64
	Connections int
	Seconds     int64
}

// Acquaintances sums up the stored connections of some players on some servers.
func (s *Store) Acquaintances(ctx context.Context, servers, players []string) (map[string]Acquaintance, error) {
	result := map[string]Acquaintance{}
	if len(servers) == 0 {
		return result, nil
	}
	for chunk := range slices.Chunk(players, 200) {
		args := []any{}
		for _, id := range slices.Concat(chunk, servers) {
			args = append(args, id)
		}
		rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.player_id,MIN(p.started_at),COUNT(*),SUM(p.duration_seconds) FROM player_sessions p WHERE p.player_id IN (`+marks(len(chunk))+`) AND p.server_id IN (`+marks(len(servers))+`) GROUP BY p.player_id`), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var v Acquaintance
			var seconds float64 // MySQL answers a sum with a decimal
			if err = rows.Scan(&id, &v.First, &v.Connections, &seconds); err != nil {
				break
			}
			v.Seconds = int64(seconds)
			result[id] = v
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
		args = args[:len(chunk)]
		if rows, err = s.DB.QueryContext(ctx, s.Bind(`SELECT player_id,first_at FROM imported_players WHERE player_id IN (`+marks(len(chunk))+`)`), args...); err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var at int64
			if err = rows.Scan(&id, &at); err != nil {
				break
			}
			if v := result[id]; at > 0 && (v.First == 0 || at < v.First) {
				v.First = at
				result[id] = v
			}
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}
