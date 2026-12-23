package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

type ServerAccess struct {
	ServerID    string `json:"server_id"`
	Manage      bool   `json:"manage"`
	RCONRead    bool   `json:"rcon_read"`
	RCONExecute bool   `json:"rcon_execute"`
	Moderate    bool   `json:"moderate"`
}

var ErrAccessInput = errors.New("invalid server access; check account, server IDs, duplicate entries and role limits")
var ErrAccessDenied = errors.New("owner permission required")

func (s *Store) migrateAccess(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, s.tableDDL(`CREATE TABLE IF NOT EXISTS server_access(user_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,manage INTEGER NOT NULL,rcon_read INTEGER NOT NULL,rcon_execute INTEGER NOT NULL,PRIMARY KEY(user_id,server_id),FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`))
	if err != nil {
		return errors.New("server access migration failed")
	}
	_, err = s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 8, time.Now().Unix())
	return err
}

// ServerAllowed always reads the current account and grant. Roles are ceilings;
// an owner bypasses server grants, while other known roles require an explicit row.
func (s *Store) ServerAllowed(ctx context.Context, actor, server, capability string) (bool, error) {
	u, err := s.User(ctx, actor)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !s.Allowed(u.Role, capability) {
		return false, nil
	}
	if u.Role == "owner" {
		return true, nil
	}
	var manage, read, execute int
	err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT manage,rcon_read,rcon_execute FROM server_access WHERE user_id=? AND server_id=?`), actor, server).Scan(&manage, &read, &execute)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch capability {
	case "servers.read":
		return true, nil
	case "servers.manage":
		return manage == 1, nil
	case "rcon.read":
		return read == 1, nil
	case "rcon.execute", "rcon.console":
		return read == 1 && execute == 1, nil
	case "moderation.warn", "moderation.kick", "moderation.ban":
		var moderate int
		err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM server_moderators WHERE user_id=? AND server_id=?`), actor, server).Scan(&moderate)
		return moderate == 1, err
	}
	return false, nil
}

func (s *Store) ServerAccess(ctx context.Context, user string) ([]ServerAccess, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT a.server_id,a.manage,a.rcon_read,a.rcon_execute,(SELECT COUNT(*) FROM server_moderators m WHERE m.user_id=a.user_id AND m.server_id=a.server_id) FROM server_access a WHERE a.user_id=? ORDER BY a.server_id LIMIT 1000`), user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ServerAccess, 0)
	for rows.Next() {
		var v ServerAccess
		var m, r, e, moderate int
		if err := rows.Scan(&v.ServerID, &m, &r, &e, &moderate); err != nil {
			return nil, err
		}
		v.Manage = m == 1
		v.RCONRead = r == 1
		v.RCONExecute = e == 1
		v.Moderate = moderate == 1
		result = append(result, v)
	}
	return result, rows.Err()
}

// ReplaceServerAccess is owner-only and transactional with session revocation
// and audit. No implicit access to existing or newly registered servers is added.
func (s *Store) ReplaceServerAccess(ctx context.Context, actor, target string, grants []ServerAccess) error {
	if len(grants) > 1000 {
		return ErrAccessInput
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT role FROM users WHERE id=?`), actor).Scan(&role); err != nil || role != "owner" {
		return ErrAccessDenied
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE users SET username=username WHERE id=?`), target); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT role FROM users WHERE id=?`), target).Scan(&role); err != nil || role == "owner" || !security.KnownRole(role) {
		return ErrAccessInput
	}
	seen := make(map[string]bool, len(grants))
	for _, v := range grants {
		if v.ServerID == "" || len(v.ServerID) > 64 || seen[v.ServerID] || (v.Moderate && !security.Allowed(role, "moderation.warn")) || (v.Manage && !security.Allowed(role, "servers.manage")) || (v.RCONRead && !security.Allowed(role, "rcon.read")) || (v.RCONExecute && (!v.RCONRead || !security.Allowed(role, "rcon.execute"))) {
			return ErrAccessInput
		}
		seen[v.ServerID] = true
		var count int
		if err := tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM game_servers WHERE id=?`), v.ServerID).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return ErrAccessInput
		}
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM server_access WHERE user_id=?`), target); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM server_moderators WHERE user_id=?`), target); err != nil {
		return err
	}
	flag := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	for _, v := range grants {
		if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO server_access(user_id,server_id,manage,rcon_read,rcon_execute) VALUES (?,?,?,?,?)`), target, v.ServerID, flag(v.Manage), flag(v.RCONRead), flag(v.RCONExecute)); err != nil {
			return err
		}
		if v.Moderate {
			if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO server_moderators(user_id,server_id) VALUES (?,?)`), target, v.ServerID); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM sessions WHERE user_id=?`), target); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor, "staff.access.update", target, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// AccessPredicate is used only with internal fixed SQL aliases. It evaluates
// current grants in the query, before ordering/limits, including streaming polls.
func AccessPredicate(serverColumn string) string {
	return `EXISTS (SELECT 1 FROM users access_user WHERE access_user.id=? AND (access_user.role='owner' OR (access_user.role IN ('viewer','moderator','admin') AND EXISTS (SELECT 1 FROM server_access access_grant WHERE access_grant.user_id=access_user.id AND access_grant.server_id=` + serverColumn + `))))`
}

func (s *Store) VisibleServers(ctx context.Context, actor string) ([]Server, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT g.id,g.name,g.address,g.port,g.game,g.created_at FROM game_servers g WHERE `+AccessPredicate("g.id")+` ORDER BY g.created_at,g.id LIMIT 1000`), actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Server, 0)
	for rows.Next() {
		var v Server
		if err := rows.Scan(&v.ID, &v.Name, &v.Address, &v.Port, &v.Game, &v.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
