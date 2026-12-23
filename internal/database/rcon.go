package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

func (s *Store) migrateRCON(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS rcon_settings (server_id VARCHAR(64) PRIMARY KEY, transport VARCHAR(16) NOT NULL, bound_host VARCHAR(255) NOT NULL, bound_port INTEGER NOT NULL, peer_ip VARCHAR(45) NOT NULL, credential TEXT NOT NULL, fingerprint VARCHAR(64) NOT NULL, allow_control INTEGER NOT NULL, revision VARCHAR(64) NOT NULL, updated_at BIGINT NOT NULL, FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS rcon_commands (id VARCHAR(64) PRIMARY KEY, server_id VARCHAR(64) NOT NULL, actor_id VARCHAR(64) NOT NULL, action VARCHAR(32) NOT NULL, state VARCHAR(32) NOT NULL, detail VARCHAR(255) NOT NULL, requested_at BIGINT NOT NULL, started_at BIGINT NOT NULL DEFAULT 0, finished_at BIGINT NOT NULL DEFAULT 0, UNIQUE(server_id,requested_at,id))`,
	}
	for _, statement := range statements {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(statement)); err != nil {
			return errors.New("RCON schema migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 4, time.Now().Unix()); err != nil {
		return errors.New("record RCON migration failed")
	}
	return nil
}

type RCONSettings struct {
	ServerID      string `json:"server_id"`
	Transport     string `json:"transport"`
	BoundHost     string `json:"bound_host"`
	BoundPort     int    `json:"bound_port"`
	PeerIP        string `json:"peer_ip"`
	Credential    string `json:"-"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	AllowControl  bool   `json:"allow_control"`
	Revision      string `json:"revision"`
	UpdatedAt     int64  `json:"updated_at"`
	RosterPolling bool   `json:"roster_polling"`
}

func (s *Store) Server(ctx context.Context, id string) (Server, error) {
	var v Server
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT id,name,address,port,game,created_at FROM game_servers WHERE id=?`), id).Scan(&v.ID, &v.Name, &v.Address, &v.Port, &v.Game, &v.CreatedAt)
	return v, err
}
func (s *Store) User(ctx context.Context, id string) (User, error) {
	var u User
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT id,username,role FROM users WHERE id=?`), id).Scan(&u.ID, &u.Username, &u.Role)
	return u, err
}
func (s *Store) RCONSettings(ctx context.Context, serverID string) (RCONSettings, error) {
	var v RCONSettings
	var control int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT server_id,transport,bound_host,bound_port,peer_ip,credential,fingerprint,allow_control,revision,updated_at FROM rcon_settings WHERE server_id=?`), serverID).Scan(&v.ServerID, &v.Transport, &v.BoundHost, &v.BoundPort, &v.PeerIP, &v.Credential, &v.Fingerprint, &control, &v.Revision, &v.UpdatedAt)
	v.AllowControl = control == 1
	if err == nil {
		var n int
		err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM roster_subscriptions WHERE server_id=?`), serverID).Scan(&n)
		v.RosterPolling = n > 0
	}
	return v, err
}
func (s *Store) SaveRCONSettings(ctx context.Context, v RCONSettings, actor string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var host string
	var port int
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT address,port FROM game_servers WHERE id=?`), v.ServerID).Scan(&host, &port); err != nil {
		return err
	}
	if host != v.BoundHost || port != v.BoundPort {
		return errors.New("server endpoint changed while configuring RCON")
	}
	// The replacement and audit entry commit together. Credentials never appear
	// in command records, audit payloads, query errors, or public settings JSON.
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM rcon_settings WHERE server_id=?`), v.ServerID); err != nil {
		return err
	}
	control := 0
	if v.AllowControl {
		control = 1
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO rcon_settings(server_id,transport,bound_host,bound_port,peer_ip,credential,fingerprint,allow_control,revision,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`), v.ServerID, v.Transport, v.BoundHost, v.BoundPort, v.PeerIP, v.Credential, v.Fingerprint, control, v.Revision, v.UpdatedAt); err != nil {
		return err
	}
	if err := s.recordRCONAudit(ctx, tx, actor, "rcon.credentials.save", v.ServerID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM roster_subscriptions WHERE server_id=?`), v.ServerID); err != nil {
		return err
	}
	if v.RosterPolling {
		if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO roster_subscriptions(server_id,actor_id) VALUES (?,?)`), v.ServerID, actor); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) DeleteRCONSettings(ctx context.Context, serverID, actor string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM roster_subscriptions WHERE server_id=?`), serverID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM rcon_settings WHERE server_id=?`), serverID); err != nil {
		return err
	}
	if err := s.recordRCONAudit(ctx, tx, actor, "rcon.credentials.delete", serverID); err != nil {
		return err
	}
	return tx.Commit()
}

// ChatAction marks work done for a typed chat command. Any player can cause it, so
// it is kept in the command records but not in the staff audit log; what changes a
// server or a player is audited by the command itself.
const ChatAction = "chat"

type RCONCommand struct {
	ID          string `json:"id"`
	ServerID    string `json:"server_id"`
	ActorID     string `json:"actor_id"`
	Action      string `json:"action"`
	State       string `json:"state"`
	Detail      string `json:"detail"`
	RequestedAt int64  `json:"requested_at"`
	StartedAt   int64  `json:"started_at"`
	FinishedAt  int64  `json:"finished_at"`
}

func (s *Store) CreateRCONCommand(ctx context.Context, v RCONCommand) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO rcon_commands(id,server_id,actor_id,action,state,detail,requested_at,started_at,finished_at) VALUES (?,?,?,?,?,?,?,?,?)`), v.ID, v.ServerID, v.ActorID, v.Action, v.State, v.Detail, v.RequestedAt, v.StartedAt, v.FinishedAt); err != nil {
		return err
	}
	if v.Action != ChatAction {
		if err := s.recordRCONAudit(ctx, tx, v.ActorID, "rcon."+v.State+"."+v.Action, v.ServerID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) StartRCONCommand(ctx context.Context, id string) error {
	result, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE rcon_commands SET state='running',detail='Dispatch started; execution may become uncertain',started_at=? WHERE id=? AND state='queued'`), time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("command is no longer queued")
	}
	return nil
}
func (s *Store) FinishRCONCommand(ctx context.Context, v RCONCommand) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`UPDATE rcon_commands SET state=?,detail=?,finished_at=? WHERE id=? AND state IN ('queued','running')`), v.State, v.Detail, time.Now().UnixMilli(), v.ID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if v.Action != ChatAction {
		if err := s.recordRCONAudit(ctx, tx, v.ActorID, "rcon."+v.State+"."+v.Action, v.ServerID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) RecoverRCONCommands(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE rcon_commands SET state='cancelled',detail='Application stopped before dispatch; command will not be replayed',finished_at=? WHERE state='queued'`), time.Now().UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE rcon_commands SET state='unknown',detail='Application stopped during dispatch; execution uncertain and no replay attempted',finished_at=? WHERE state='running'`), time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) RCONCommand(ctx context.Context, id string) (RCONCommand, error) {
	var v RCONCommand
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT id,server_id,actor_id,action,state,detail,requested_at,started_at,finished_at FROM rcon_commands WHERE id=?`), id).Scan(&v.ID, &v.ServerID, &v.ActorID, &v.Action, &v.State, &v.Detail, &v.RequestedAt, &v.StartedAt, &v.FinishedAt)
	return v, err
}
func (s *Store) RCONCommands(ctx context.Context, serverID string) ([]RCONCommand, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT id,server_id,actor_id,action,state,detail,requested_at,started_at,finished_at FROM rcon_commands WHERE server_id=? ORDER BY requested_at DESC,id DESC LIMIT 50`), serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]RCONCommand, 0)
	for rows.Next() {
		var v RCONCommand
		if err := rows.Scan(&v.ID, &v.ServerID, &v.ActorID, &v.Action, &v.State, &v.Detail, &v.RequestedAt, &v.StartedAt, &v.FinishedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
func (s *Store) recordRCONAudit(ctx context.Context, tx *sql.Tx, actor, action, target string) error {
	_, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor, action, target, time.Now().Unix())
	return err
}
