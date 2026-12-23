package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

type ScopedPlayer struct {
	Player
	ServerCount int64 `json:"server_count"`
}
type PlayerAlias struct {
	Name            string `json:"name"`
	FirstObservedAt int64  `json:"first_observed_at"`
	LastObservedAt  int64  `json:"last_observed_at"`
	Observations    int64  `json:"observations"`
}
type PlayerServer struct {
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	PlayerAlias
}
type ScopedPlayerProfile struct {
	Player         ScopedPlayer   `json:"player"`
	Aliases        []PlayerAlias  `json:"aliases"`
	Servers        []PlayerServer `json:"servers"`
	AliasesLimited bool           `json:"aliases_limited"`
	ServersLimited bool           `json:"servers_limited"`
}

// Every projected field, aggregate and alias comes from authorized facts. The
// global players/player_aliases tables are deliberately never joined here.
func (s *Store) playerVisibility(actor, server, id string) (string, []any) {
	where := AccessPredicate("o.server_id") + s.withoutBots("o.guid")
	args := []any{actor}
	if server != "" {
		where += " AND o.server_id=?"
		args = append(args, server)
	}
	if id != "" {
		where += " AND o.player_id=?"
		args = append(args, id)
	}
	return `WITH visible AS (SELECT o.* FROM player_observations o WHERE ` + where + `),ranked AS (SELECT v.*,ROW_NUMBER() OVER (PARTITION BY player_id ORDER BY observed_at DESC,sequence DESC) AS current_rank FROM visible v) `, args
}

type rowScanner interface{ Scan(...any) error }

func scanScopedPlayer(row rowScanner) (ScopedPlayer, error) {
	var p ScopedPlayer
	err := row.Scan(&p.ID, &p.Game, &p.GUID, &p.Name, &p.FirstObservedAt, &p.LastObservedAt, &p.Observations, &p.ServerCount)
	p.Classification = identity.Classification(p.GUID)
	return p, err
}

func newScopedPlayer(id, game, guid, name string, first, last, observations, servers int64) ScopedPlayer {
	return ScopedPlayer{Player{ID: id, Game: game, GUID: guid, Name: name, Classification: identity.Classification(guid), FirstObservedAt: first, LastObservedAt: last, Observations: observations}, servers}
}

func (s *Store) ScopedPlayerCount(ctx context.Context, actor string) (*int64, error) {
	if actor == "" {
		return nil, ErrAccessDenied
	}
	ready, err := s.PlayerHistoryReady(ctx)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, nil
	}
	var count int64
	err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(DISTINCT o.player_id) FROM player_observations o WHERE `+AccessPredicate("o.server_id")+s.withoutBots("o.guid")), actor).Scan(&count)
	return &count, err
}

func (s *Store) ScopedPlayerProfile(ctx context.Context, actor, server, id string) (ScopedPlayerProfile, error) {
	profile := ScopedPlayerProfile{Aliases: []PlayerAlias{}, Servers: []PlayerServer{}}
	if actor == "" {
		return profile, ErrAccessDenied
	}
	ready, err := s.PlayerHistoryReady(ctx)
	if err != nil {
		return profile, err
	}
	if !ready {
		return profile, ErrPlayerHistoryPending
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return profile, err
	}
	defer tx.Rollback()
	prefix, args := s.playerVisibility(actor, server, id)
	p, err := scanScopedPlayer(tx.QueryRowContext(ctx, s.Bind(prefix+`SELECT player_id,game,guid,MAX(CASE WHEN current_rank=1 THEN name END),MIN(observed_at),MAX(observed_at),COUNT(*),COUNT(DISTINCT server_id) FROM ranked GROUP BY player_id,game,guid`), args...))
	if errors.Is(err, sql.ErrNoRows) && server == "" {
		if profile.Player, err = s.importedProfile(ctx, tx, actor, id); err == nil {
			profile.Aliases = append(profile.Aliases, PlayerAlias{Name: profile.Player.Name, FirstObservedAt: profile.Player.FirstObservedAt, LastObservedAt: profile.Player.LastObservedAt})
		}
		return profile, err
	}
	if err != nil {
		return profile, err
	}
	profile.Player = p
	rows, err := tx.QueryContext(ctx, s.Bind(prefix+`SELECT name,MIN(observed_at),MAX(observed_at),COUNT(*) FROM visible GROUP BY name ORDER BY MAX(observed_at) DESC,name LIMIT 101`), args...)
	if err != nil {
		return profile, err
	}
	for rows.Next() {
		var v PlayerAlias
		if err := rows.Scan(&v.Name, &v.FirstObservedAt, &v.LastObservedAt, &v.Observations); err != nil {
			rows.Close()
			return profile, err
		}
		profile.Aliases = append(profile.Aliases, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return profile, err
	}
	if len(profile.Aliases) > 100 {
		profile.AliasesLimited = true
		profile.Aliases = profile.Aliases[:100]
	}
	// Partition separately per server to return each server's own latest name.
	serverPrefix := strings.Replace(prefix, "PARTITION BY player_id ORDER BY", "PARTITION BY player_id,server_id ORDER BY", 1)
	rows, err = tx.QueryContext(ctx, s.Bind(serverPrefix+`SELECT v.server_id,g.name,MAX(CASE WHEN v.current_rank=1 THEN v.name END),MIN(v.observed_at),MAX(v.observed_at),COUNT(*) FROM ranked v JOIN game_servers g ON g.id=v.server_id GROUP BY v.server_id,g.name ORDER BY MAX(v.observed_at) DESC,v.server_id LIMIT 1001`), args...)
	if err != nil {
		return profile, err
	}
	for rows.Next() {
		var v PlayerServer
		if err := rows.Scan(&v.ServerID, &v.ServerName, &v.Name, &v.FirstObservedAt, &v.LastObservedAt, &v.Observations); err != nil {
			rows.Close()
			return profile, err
		}
		profile.Servers = append(profile.Servers, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return profile, err
	}
	if len(profile.Servers) > 1000 {
		profile.ServersLimited = true
		profile.Servers = profile.Servers[:1000]
	}
	return profile, tx.Commit()
}
