package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

func (s *Store) migrateSite(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS site_settings(id INTEGER PRIMARY KEY,payload TEXT NOT NULL,updated_at BIGINT NOT NULL)`,
		// secret is sealed with the credential key. confirmed_at is 0 during setup.
		`CREATE TABLE IF NOT EXISTS account_security(user_id VARCHAR(64) PRIMARY KEY,secret VARCHAR(512) NOT NULL,confirmed_at BIGINT NOT NULL,last_step BIGINT NOT NULL,backup_codes VARCHAR(1024) NOT NULL,FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS api_keys(id VARCHAR(64) PRIMARY KEY,user_id VARCHAR(64) NOT NULL,name VARCHAR(64) NOT NULL,key_hash VARCHAR(64) NOT NULL UNIQUE,created_at BIGINT NOT NULL,last_used_at BIGINT NOT NULL,FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS tags(id VARCHAR(64) PRIMARY KEY,name VARCHAR(32) NOT NULL UNIQUE,created_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS player_tags(player_id VARCHAR(64) NOT NULL,tag_id VARCHAR(64) NOT NULL,PRIMARY KEY(player_id,tag_id),UNIQUE(tag_id,player_id),FOREIGN KEY(tag_id) REFERENCES tags(id) ON DELETE CASCADE)`,
		// The address itself is never stored, only the hash Gravatar looks up.
		`CREATE TABLE IF NOT EXISTS player_pictures(player_id VARCHAR(64) PRIMARY KEY,email_hash VARCHAR(64) NOT NULL,updated_at BIGINT NOT NULL)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("website settings migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 16, time.Now().Unix()); err != nil {
		return errors.New("record website settings migration failed")
	}
	return nil
}

// Rules are the owner's website choices that every query has to respect.
type Rules struct {
	Policy   security.Policy
	HideBots bool
}

func (s *Store) SetRules(v Rules) { s.rules.Store(&v) }
func (s *Store) currentRules() Rules {
	if v := s.rules.Load(); v != nil {
		return *v
	}
	return Rules{}
}

// Allowed reports whether a role holds a capability under the owner's choices.
func (s *Store) Allowed(role, permission string) bool {
	return s.currentRules().Policy.Allowed(role, permission)
}
func (s *Store) Permissions(role string) []string { return s.currentRules().Policy.List(role) }

func (s *Store) BotsHidden() bool { return s.currentRules().HideBots }

// withoutBots leaves bots out of a query when the owner asked for that. Nothing
// is deleted, so turning the option off brings every record back.
func (s *Store) withoutBots(column string) string {
	if s.currentRules().HideBots {
		return ` AND LOWER(` + column + `) NOT LIKE 'bot%'`
	}
	return ""
}

func (s *Store) SiteSettings(ctx context.Context) (string, error) {
	var payload string
	err := s.DB.QueryRowContext(ctx, `SELECT payload FROM site_settings WHERE id=1`).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return payload, err
}

func (s *Store) SaveSiteSettings(ctx context.Context, actor, payload string) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM site_settings`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO site_settings(id,payload,updated_at) VALUES (1,?,?)`), payload, time.Now().UnixMilli()); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor, "site.settings", "site"); err != nil {
		return err
	}
	return tx.Commit()
}

// AuditOwner records an owner action that changes nothing in the database.
func (s *Store) AuditOwner(ctx context.Context, actor, action, target string) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.auditTx(ctx, tx, actor, action, target); err != nil {
		return err
	}
	return tx.Commit()
}

// Tags.

var ErrTagInput = errors.New("invalid tag")

type tagError string

func (e tagError) Error() string { return string(e) }
func (e tagError) Unwrap() error { return ErrTagInput }

const maxTags = 100

type Tag struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Players int64  `json:"players"`
}

// Tags lists every tag. Counting players is only for owners, who see all of them.
func (s *Store) Tags(ctx context.Context, count bool) ([]Tag, error) {
	players := "0"
	if count {
		players = "(SELECT COUNT(*) FROM player_tags p WHERE p.tag_id=t.id)"
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT t.id,t.name,`+players+` FROM tags t ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Tag{}
	for rows.Next() {
		var v Tag
		if err = rows.Scan(&v.ID, &v.Name, &v.Players); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) AddTag(ctx context.Context, actor, name string) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return s.addTag(ctx, tx, actor, name)
}

func (s *Store) AddRankedTag(ctx context.Context, actor RankedActor, server, name string) error {
	if err := s.holdsRank(ctx, actor, server); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return s.addTag(ctx, tx, actor.PlayerID, name)
}

func (s *Store) addTag(ctx context.Context, tx *sql.Tx, actor, name string) error {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || clip(name, 24) != name || strings.ContainsAny(name, `;"\$%`+"`") {
		return tagError("a tag needs 1 to 24 characters, without quotes, semicolons or % signs")
	}
	var total, same int
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*),COALESCE(SUM(CASE WHEN LOWER(name)=? THEN 1 ELSE 0 END),0) FROM tags`), strings.ToLower(name)).Scan(&total, &same); err != nil {
		return err
	}
	if same > 0 {
		return tagError("that tag exists already")
	}
	if total >= maxTags {
		return tagError("there are too many tags; delete one first")
	}
	id := security.Token()
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO tags(id,name,created_at) VALUES (?,?,?)`), id, name, time.Now().UnixMilli()); err != nil {
		return err
	}
	if err := s.auditTx(ctx, tx, actor, "tag.create", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteTag(ctx context.Context, actor, id string) error {
	return s.ownerDelete(ctx, actor, `DELETE FROM tags WHERE id=?`, id, "tag.delete")
}

func (s *Store) DeleteRankedTag(ctx context.Context, actor RankedActor, server, name string) error {
	if err := s.holdsRank(ctx, actor, server); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id, err := s.tagNamed(ctx, tx, name)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM tags WHERE id=?`), id); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor.PlayerID, "tag.delete", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) tagNamed(ctx context.Context, tx *sql.Tx, name string) (id string, err error) {
	err = tx.QueryRowContext(ctx, s.Bind(`SELECT id FROM tags WHERE LOWER(name)=?`), strings.ToLower(strings.Join(strings.Fields(name), " "))).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", tagError("there is no tag with that name")
	}
	return id, err
}

// TagPlayer adds or removes one tag. Staff can tag only players recorded on a
// server they can view.
func (s *Store) TagPlayer(ctx context.Context, actor User, player, tag string, on bool) error {
	current, err := s.User(ctx, actor.ID)
	if err != nil || !s.Allowed(current.Role, "players.tag") {
		return ErrAccessDenied
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var seen, known int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT (SELECT COUNT(*) FROM player_observations o WHERE o.player_id=? AND `+AccessPredicate("o.server_id")+`),(SELECT COUNT(*) FROM tags WHERE id=?)`), player, actor.ID, tag).Scan(&seen, &known); err != nil {
		return err
	}
	if seen == 0 || known == 0 {
		return sql.ErrNoRows
	}
	return s.tagPlayer(ctx, tx, actor.ID, player, tag, on)
}

// TagRankedPlayer is the in-game path. An empty tag removes all of them.
func (s *Store) TagRankedPlayer(ctx context.Context, actor RankedActor, server, player, tag string, on bool) error {
	if err := s.holdsRank(ctx, actor, server); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := ""
	if on || tag != "" {
		if id, err = s.tagNamed(ctx, tx, tag); err != nil {
			return err
		}
	}
	return s.tagPlayer(ctx, tx, actor.PlayerID, player, id, on)
}

func (s *Store) tagPlayer(ctx context.Context, tx *sql.Tx, actor, player, tag string, on bool) error {
	query, args, action := `DELETE FROM player_tags WHERE player_id=?`, []any{player}, "player.untag"
	if tag != "" {
		query, args = query+` AND tag_id=?`, append(args, tag)
	}
	if _, err := tx.ExecContext(ctx, s.Bind(query), args...); err != nil {
		return err
	}
	if on {
		action = "player.tag"
		if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO player_tags(player_id,tag_id) VALUES (?,?)`), player, tag); err != nil {
			return err
		}
	}
	if err := s.auditTx(ctx, tx, actor, action, player); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) PlayerTags(ctx context.Context, player string) ([]Tag, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT t.id,t.name FROM player_tags p JOIN tags t ON t.id=p.tag_id WHERE p.player_id=? ORDER BY t.name`), player)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Tag{}
	for rows.Next() {
		var v Tag
		if err = rows.Scan(&v.ID, &v.Name); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

// Pictures.

func (s *Store) SetPicture(ctx context.Context, player, hash string, now int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM player_pictures WHERE player_id=?`), player); err != nil {
		return err
	}
	if hash != "" {
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO player_pictures(player_id,email_hash,updated_at) VALUES (?,?,?)`), player, hash, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Picture returns an empty hash for a player without one.
func (s *Store) Picture(ctx context.Context, player string) (string, error) {
	var hash string
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT email_hash FROM player_pictures WHERE player_id=?`), player).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

// Recorded reports whether a player is known on a server the account can view, or
// on a server with public profiles when actor is empty.
func (s *Store) Recorded(ctx context.Context, actor, player string) (bool, error) {
	query, args := `EXISTS (SELECT 1 FROM server_publication p WHERE p.server_id=o.server_id AND p.published=1 AND p.profiles=1)`, []any{player}
	if actor != "" {
		query, args = AccessPredicate("o.server_id"), append(args, actor)
	}
	var count int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM (SELECT o.event_id FROM player_observations o WHERE o.player_id=? AND `+query+` LIMIT 1) found`), args...).Scan(&count)
	return count > 0, err
}
