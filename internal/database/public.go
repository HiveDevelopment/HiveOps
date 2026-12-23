package database

import (
	"context"
	"errors"
	"strings"
)

// Separate public projections deliberately omit GUIDs, aliases and raw records.
type PublicPlayer struct {
	ID              string `json:"id"`
	Game            string `json:"game"`
	Name            string `json:"name"`
	FirstObservedAt int64  `json:"first_observed_at"`
	LastObservedAt  int64  `json:"last_observed_at"`
	Observations    int64  `json:"observations"`
}

func (s *Store) PublicPlayers(ctx context.Context, search string) ([]PublicPlayer, error) {
	if err := s.publicPlayerReady(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(s.publicPlayerFacts()+`SELECT `+publicPlayerColumns+` FROM ranked GROUP BY player_id,game HAVING MAX(CASE WHEN current_rank=1 AND name<>guid AND LOWER(name) LIKE ? ESCAPE '!' THEN 1 ELSE 0 END)=1 ORDER BY MAX(observed_at) DESC,player_id DESC LIMIT 50`), search)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]PublicPlayer, 0)
	for rows.Next() {
		p, err := scanPublicPlayer(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}
func (s *Store) PublicPlayer(ctx context.Context, id string) (PublicPlayer, error) {
	if err := s.publicPlayerReady(ctx); err != nil {
		return PublicPlayer{}, err
	}
	return scanPublicPlayer(s.DB.QueryRowContext(ctx, s.Bind(s.publicPlayerFacts()+`SELECT `+publicPlayerColumns+` FROM ranked WHERE player_id=? GROUP BY player_id,game`), id))
}

type PublishedServer struct {
	Server
	Join bool
}

func (s *Store) PublicServers(ctx context.Context) ([]PublishedServer, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id,g.name,g.game,g.address,g.port,p.join_link FROM game_servers g JOIN server_publication p ON p.server_id=g.id WHERE p.published=1 ORDER BY g.name,g.id LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]PublishedServer, 0)
	for rows.Next() {
		var v PublishedServer
		var join int
		if err := rows.Scan(&v.ID, &v.Name, &v.Game, &v.Address, &v.Port, &join); err != nil {
			return nil, err
		}
		v.Join = join == 1
		result = append(result, v)
	}
	return result, rows.Err()
}

// Recheck profile links against the current policy rather than trusting roster
// cache entries produced before an owner changed publication.
func (s *Store) PublishedPlayerIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	result := make(map[string]bool)
	if len(ids) == 0 {
		return result, nil
	}
	if len(ids) > 128 {
		return nil, errors.New("too many public profile links")
	}
	if err := s.publicPlayerReady(ctx); err != nil {
		if errors.Is(err, ErrPlayerHistoryPending) {
			return result, nil
		}
		return nil, err
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT DISTINCT o.player_id FROM player_observations o JOIN server_publication p ON p.server_id=o.server_id WHERE p.published=1 AND p.profiles=1 AND o.player_id IN (`+strings.Join(placeholders, ",")+`)`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}
