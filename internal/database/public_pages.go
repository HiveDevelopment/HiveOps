package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

const MaxPublicPage = 100000

type DirectoryPage[T any] struct {
	Items      []T   `json:"items"`
	Page       int   `json:"page"`
	PageSize   int   `json:"page_size"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
	HasNext    bool  `json:"has_next"`
}

func directoryPage[T any](page, size, maximum int) (DirectoryPage[T], error) {
	p := DirectoryPage[T]{Items: []T{}, Page: page, PageSize: size}
	if page < 1 || page > MaxPublicPage || size < 1 || size > maximum {
		return p, errors.New("invalid public page")
	}
	return p, nil
}
func finishDirectoryPage[T any](p DirectoryPage[T]) DirectoryPage[T] {
	p.TotalPages = (p.Total + int64(p.PageSize) - 1) / int64(p.PageSize)
	p.HasNext = int64(p.Page) < p.TotalPages
	return p
}

// Counts and rows come from one statement/snapshot, with publication applied
// before either operation. The left join keeps totals for an empty late page.
func (s *Store) PublicServerPage(ctx context.Context, page, size int) (DirectoryPage[PublishedServer], error) {
	p, err := directoryPage[PublishedServer](page, size, 25)
	if err != nil {
		return p, err
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`WITH visible AS (SELECT g.id,g.name,g.game,g.address,g.port,p.join_link FROM game_servers g JOIN server_publication p ON p.server_id=g.id WHERE p.published=1),selected AS (SELECT * FROM visible ORDER BY name,id LIMIT ? OFFSET ?) SELECT selected.id,selected.name,selected.game,selected.address,selected.port,selected.join_link,totals.n FROM (SELECT COUNT(*) AS n FROM visible) totals LEFT JOIN selected ON 1=1 ORDER BY selected.name,selected.id`), size, (page-1)*size)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, game, address sql.NullString
		var port, join sql.NullInt64
		if err := rows.Scan(&id, &name, &game, &address, &port, &join, &p.Total); err != nil {
			return p, err
		}
		if id.Valid {
			p.Items = append(p.Items, PublishedServer{Server: Server{ID: id.String, Name: name.String, Game: game.String, Address: address.String, Port: int(port.Int64)}, Join: join.Int64 == 1})
		}
	}
	return finishDirectoryPage(p), rows.Err()
}

// PublicPlayerPage is one page of the players whose latest name has the search text.
func (s *Store) PublicPlayerPage(ctx context.Context, search string, page, size int) (DirectoryPage[PublicPlayer], error) {
	p, err := directoryPage[PublicPlayer](page, size, 50)
	if err != nil {
		return p, err
	}
	players, err := s.publicPlayers(ctx, search)
	if err != nil {
		return p, err
	}
	p.Total = int64(len(players))
	from := min((page-1)*size, len(players))
	p.Items = append(p.Items, players[from:min(from+size, len(players))]...)
	return finishDirectoryPage(p), nil
}

// publicPlayers finds players, the last seen first. The list of everybody is kept in
// memory. Which servers show their players is asked for every request, so somebody who
// may no longer be shown is gone at once. The result must not be changed.
func (s *Store) publicPlayers(ctx context.Context, search string) ([]PublicPlayer, error) {
	if err := s.publicPlayerReady(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT server_id FROM server_publication WHERE published=1 AND profiles=1`)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	hideBots := s.BotsHidden()
	all, err := s.directory.get(ctx, cacheKey(ids, hideBots), func(ctx context.Context) (*[]PublicPlayer, error) { return s.loadPublicPlayers(ctx, ids, hideBots) })
	if err != nil || search == "" {
		if err != nil {
			return nil, err
		}
		return *all, nil
	}
	search = strings.ToLower(search)
	found := []PublicPlayer{}
	for _, v := range *all {
		if strings.Contains(strings.ToLower(v.Name), search) {
			found = append(found, v)
		}
	}
	return found, nil
}

func (s *Store) loadPublicPlayers(ctx context.Context, servers []string, hideBots bool) (*[]PublicPlayer, error) {
	args := []any{}
	for _, id := range servers {
		args = append(args, id)
	}
	where := `o.server_id IN (` + marks(len(servers)) + `)`
	if hideBots {
		where += ` AND LOWER(o.guid) NOT LIKE 'bot%'`
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`WITH ranked AS (SELECT o.player_id,o.game,o.guid,o.name,o.observed_at,ROW_NUMBER() OVER (PARTITION BY o.player_id ORDER BY o.observed_at DESC,o.sequence DESC) AS current_rank FROM player_observations o WHERE `+where+`) SELECT player_id,game,MAX(CASE WHEN current_rank=1 THEN name END),MIN(observed_at),MAX(observed_at),COUNT(*) FROM ranked GROUP BY player_id,game HAVING MAX(CASE WHEN current_rank=1 AND name<>guid THEN 1 ELSE 0 END)=1 ORDER BY MAX(observed_at) DESC,player_id DESC`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []PublicPlayer{}
	for rows.Next() {
		p, err := scanPublicPlayer(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return &list, rows.Err()
}
