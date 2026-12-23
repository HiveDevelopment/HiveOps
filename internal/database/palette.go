package database

import (
	"context"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

// The site-wide search returns a few best matches of each kind. Every query here
// applies publication or current server grants before it matches any text, so a
// hidden name can neither appear nor be confirmed by guessing.

// FoundName is one player. Matched holds the earlier name that was found when the
// current one does not contain the text; visitors never receive one.
type FoundName struct {
	ID             string `json:"id"`
	Game           string `json:"game"`
	Name           string `json:"name"`
	Matched        string `json:"matched,omitempty"`
	LastObservedAt int64  `json:"last_observed_at"`
	Public         bool   `json:"public,omitempty"` // only the community profile may be opened
}

// FoundServer is a published server and its place in the public directory.
type FoundServer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Game  string `json:"game"`
	Place int64  `json:"place"`
}

type FoundPenalty struct {
	ID         string `json:"id"`
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Reason     string `json:"reason"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	CreatedAt  int64  `json:"created_at"`
}

type FoundReport struct {
	ID         string `json:"id"`
	TargetName string `json:"target_name"`
	Reason     string `json:"reason"`
	ServerName string `json:"server_name"`
	CreatedAt  int64  `json:"created_at"`
	Open       bool   `json:"open"`
}

func contains(text string) string { return "%" + likeText.Replace(strings.ToLower(text)) + "%" }

// closest puts a whole name first, then names that start with the text, then names
// that contain it. It takes the lowered text and two patterns from closestArgs.
const closest = `CASE WHEN LOWER(current_name)=? THEN 0 WHEN LOWER(current_name) LIKE ? ESCAPE '!' THEN 1 WHEN LOWER(current_name) LIKE ? ESCAPE '!' THEN 2 ELSE 3 END`

func closestArgs(text string) []any {
	like := contains(text)
	return []any{strings.ToLower(text), like[1:], like}
}

func (s *Store) foundNames(ctx context.Context, query string, args []any) ([]FoundName, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []FoundName{}
	for rows.Next() {
		var v FoundName
		if err = rows.Scan(&v.ID, &v.Game, &v.Name, &v.Matched, &v.LastObservedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

// PaletteNames finds players by any name or GUID seen on servers the account can view.
func (s *Store) PaletteNames(ctx context.Context, actor, text string, limit int) ([]FoundName, error) {
	if actor == "" {
		return nil, ErrAccessDenied
	}
	ready, err := s.PlayerHistoryReady(ctx)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, ErrPlayerHistoryPending
	}
	query, args := s.playerVisibility(actor, "", "")
	like := contains(text)
	query += `,filtered AS (SELECT player_id,game,MAX(CASE WHEN current_rank=1 THEN name END) AS current_name,MAX(CASE WHEN LOWER(name) LIKE ? ESCAPE '!' THEN name END) AS matched_name,MAX(observed_at) AS last_at FROM ranked GROUP BY player_id,game,guid HAVING LOWER(guid) LIKE ? ESCAPE '!' OR MAX(CASE WHEN LOWER(name) LIKE ? ESCAPE '!' THEN 1 ELSE 0 END)=1) SELECT player_id,game,current_name,CASE WHEN matched_name IS NULL OR LOWER(current_name) LIKE ? ESCAPE '!' THEN '' ELSE matched_name END,last_at FROM filtered ORDER BY ` + closest + `,last_at DESC,player_id LIMIT ?`
	args = append(append(append(args, like, like, like, like), closestArgs(text)...), limit)
	return s.foundNames(ctx, query, args)
}

// PublicPaletteNames finds players by the current name their community profile shows.
func (s *Store) PublicPaletteNames(ctx context.Context, text string, limit int) ([]FoundName, error) {
	if err := s.publicPlayerReady(ctx); err != nil {
		return nil, err
	}
	query := s.publicPlayerFacts() + `,filtered AS (SELECT player_id,game,MAX(CASE WHEN current_rank=1 THEN name END) AS current_name,MAX(observed_at) AS last_at FROM ranked GROUP BY player_id,game HAVING MAX(CASE WHEN current_rank=1 AND name<>guid AND LOWER(name) LIKE ? ESCAPE '!' THEN 1 ELSE 0 END)=1) SELECT player_id,game,current_name,'',last_at FROM filtered ORDER BY ` + closest + `,last_at DESC,player_id LIMIT ?`
	result, err := s.foundNames(ctx, query, append(append([]any{contains(text)}, closestArgs(text)...), limit))
	for i := range result {
		result[i].Public = true
	}
	return result, err
}

func (s *Store) PublicPaletteServers(ctx context.Context, text string, limit int) ([]FoundServer, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`WITH listed AS (SELECT g.id,g.name,g.game,ROW_NUMBER() OVER (ORDER BY g.name,g.id) AS place FROM game_servers g JOIN server_publication p ON p.server_id=g.id WHERE p.published=1) SELECT id,name,game,place FROM listed WHERE LOWER(name) LIKE ? ESCAPE '!' ORDER BY place LIMIT ?`), contains(text), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []FoundServer{}
	for rows.Next() {
		var v FoundServer
		if err = rows.Scan(&v.ID, &v.Name, &v.Game, &v.Place); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

// PalettePenalties matches the reason, or the name it was given under. The name on
// an all-server penalty may come from a server the account cannot view, so only an
// owner can find or see it.
func (s *Store) PalettePenalties(ctx context.Context, actor User, text string, limit int) ([]FoundPenalty, error) {
	where, args := penaltyVisibility(actor.ID)
	like := contains(text)
	names := `p.server_id<>''`
	if actor.Role == "owner" {
		names = `1=1`
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.id,p.player_id,CASE WHEN `+names+` THEN p.name ELSE p.guid END,p.kind,p.reason,p.server_id,COALESCE(g.name,''),p.created_at FROM player_penalties p LEFT JOIN game_servers g ON g.id=p.server_id WHERE `+where+` AND (LOWER(p.reason) LIKE ? ESCAPE '!' OR (`+names+` AND LOWER(p.name) LIKE ? ESCAPE '!')) ORDER BY p.created_at DESC,p.id DESC LIMIT ?`), append(args, like, like, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []FoundPenalty{}
	for rows.Next() {
		var v FoundPenalty
		if err = rows.Scan(&v.ID, &v.PlayerID, &v.Name, &v.Kind, &v.Reason, &v.ServerID, &v.ServerName, &v.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) PaletteReports(ctx context.Context, actor, text string, limit int) ([]FoundReport, error) {
	like := contains(text)
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.id,p.target_name,p.reason,COALESCE(g.name,''),p.created_at,CASE WHEN p.cleared_at=0 THEN 1 ELSE 0 END FROM player_reports p LEFT JOIN game_servers g ON g.id=p.server_id WHERE `+AccessPredicate("p.server_id")+` AND (LOWER(p.reason) LIKE ? ESCAPE '!' OR LOWER(p.target_name) LIKE ? ESCAPE '!' OR LOWER(p.reporter_name) LIKE ? ESCAPE '!') ORDER BY CASE WHEN p.cleared_at=0 THEN 0 ELSE 1 END,p.created_at DESC,p.id DESC LIMIT ?`), actor, like, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []FoundReport{}
	for rows.Next() {
		var v FoundReport
		var open int
		if err = rows.Scan(&v.ID, &v.TargetName, &v.Reason, &v.ServerName, &v.CreatedAt, &open); err != nil {
			return nil, err
		}
		v.Open = open == 1
		result = append(result, v)
	}
	return result, rows.Err()
}

// PaletteAccounts lists staff accounts, which only an owner manages.
func (s *Store) PaletteAccounts(ctx context.Context, actor, text string, limit int) ([]User, error) {
	current, err := s.User(ctx, actor)
	if err != nil {
		return nil, err
	}
	if !security.Allowed(current.Role, "staff.manage") {
		return nil, ErrAccessDenied
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT id,username,role FROM users WHERE LOWER(username) LIKE ? ESCAPE '!' ORDER BY username LIMIT ?`), contains(text), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []User{}
	for rows.Next() {
		var v User
		if err = rows.Scan(&v.ID, &v.Username, &v.Role); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
