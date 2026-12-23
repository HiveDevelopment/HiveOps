package database

import (
	"context"
	"database/sql"
	"errors"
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

func (s *Store) PublicPlayerPage(ctx context.Context, search string, page, size int) (DirectoryPage[PublicPlayer], error) {
	p, err := directoryPage[PublicPlayer](page, size, 50)
	if err != nil {
		return p, err
	}
	if err := s.publicPlayerReady(ctx); err != nil {
		return p, err
	}
	// Explicit column names keep the grouped CTE portable across providers.
	query := s.publicPlayerFacts() + `,filtered AS (SELECT player_id,game,MAX(CASE WHEN current_rank=1 THEN CASE WHEN name=guid THEN 'Unnamed player' ELSE name END END) AS current_name,MIN(observed_at) AS first_at,MAX(observed_at) AS last_at,COUNT(*) AS observation_count FROM ranked GROUP BY player_id,game HAVING MAX(CASE WHEN current_rank=1 AND name<>guid AND LOWER(name) LIKE ? ESCAPE '!' THEN 1 ELSE 0 END)=1),selected AS (SELECT * FROM filtered ORDER BY last_at DESC,player_id DESC LIMIT ? OFFSET ?) SELECT selected.player_id,selected.game,selected.current_name,selected.first_at,selected.last_at,selected.observation_count,totals.n FROM (SELECT COUNT(*) AS n FROM filtered) totals LEFT JOIN selected ON 1=1 ORDER BY selected.last_at DESC,selected.player_id DESC`
	rows, err := s.DB.QueryContext(ctx, s.Bind(query), search, size, (page-1)*size)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, game, name sql.NullString
		var first, last, count sql.NullInt64
		if err := rows.Scan(&id, &game, &name, &first, &last, &count, &p.Total); err != nil {
			return p, err
		}
		if id.Valid {
			p.Items = append(p.Items, PublicPlayer{ID: id.String, Game: game.String, Name: name.String, FirstObservedAt: first.Int64, LastObservedAt: last.Int64, Observations: count.Int64})
		}
	}
	return finishDirectoryPage(p), rows.Err()
}
