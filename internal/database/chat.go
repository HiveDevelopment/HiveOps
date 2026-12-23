package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

// ChatServer is one server's opt-in. Commands stay off until an owner enables it.
type ChatServer struct {
	ServerID string   `json:"server_id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Rules    []string `json:"rules"`
}

// ChatSettings returns the stored settings document, or "" before the first save.
func (s *Store) ChatSettings(ctx context.Context) (string, []ChatServer, error) {
	var payload string
	err := s.DB.QueryRowContext(ctx, `SELECT payload FROM chat_settings WHERE id=1`).Scan(&payload)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id,g.name,COALESCE(c.enabled,0),COALESCE(c.payload,'[]') FROM game_servers g LEFT JOIN chat_servers c ON c.server_id=g.id ORDER BY g.created_at,g.id LIMIT 1000`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	servers := []ChatServer{}
	for rows.Next() {
		v := ChatServer{Rules: []string{}}
		var enabled int
		var rules string
		if err = rows.Scan(&v.ServerID, &v.Name, &enabled, &rules); err != nil {
			return "", nil, err
		}
		if err = json.Unmarshal([]byte(rules), &v.Rules); err != nil {
			return "", nil, errors.New("stored server rules are unreadable")
		}
		v.Enabled = enabled == 1
		servers = append(servers, v)
	}
	return payload, servers, rows.Err()
}

// SaveChatSettings replaces the validated document and every server's opt-in.
func (s *Store) SaveChatSettings(ctx context.Context, actor, payload string, servers []ChatServer) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"chat_settings", "chat_servers"} {
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO chat_settings(id,payload,updated_at) VALUES (1,?,?)`), payload, time.Now().UnixMilli()); err != nil {
		return err
	}
	for _, v := range servers {
		rules, err := json.Marshal(v.Rules)
		if err != nil {
			return err
		}
		enabled := 0
		if v.Enabled {
			enabled = 1
		}
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO chat_servers(server_id,enabled,payload) VALUES (?,?,?)`), v.ServerID, enabled, string(rules)); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "chat.settings", "chat"); err != nil {
		return err
	}
	return tx.Commit()
}

type Report struct {
	ID           string `json:"id"`
	ServerID     string `json:"server_id"`
	ServerName   string `json:"server_name"`
	ReporterID   string `json:"reporter_id"`
	ReporterName string `json:"reporter_name"`
	TargetID     string `json:"target_id"`
	TargetName   string `json:"target_name"`
	Reason       string `json:"reason"`
	CreatedAt    int64  `json:"created_at"`
	ClearedAt    int64  `json:"cleared_at"`
	ClearedName  string `json:"cleared_name"`
	CanClear     bool   `json:"can_clear"`
}

// Both limits come from the inspected IW4MAdmin report command.
const reportsPerConnection = 3

var ErrReportRefused = errors.New("report refused")

type reportError string

func (e reportError) Error() string { return string(e) }
func (e reportError) Unwrap() error { return ErrReportRefused }

// AddReport stores a player report and returns how many different players have an
// open report against the target since the given time.
func (s *Store) AddReport(ctx context.Context, v Report, since, now int64) (int, error) {
	reason, err := cleanReason(v.Reason)
	if err != nil {
		return 0, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	_, started, err := s.openSession(ctx, tx, v.ServerID, v.ReporterID)
	if err != nil {
		return 0, err
	}
	if started == 0 {
		started = now - 6*3600*1000
	}
	var recent, repeated, reporters int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_reports WHERE server_id=? AND reporter_id=? AND created_at>=?`), v.ServerID, v.ReporterID, started).Scan(&recent); err != nil {
		return 0, err
	}
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_reports WHERE server_id=? AND reporter_id=? AND target_id=? AND cleared_at=0`), v.ServerID, v.ReporterID, v.TargetID).Scan(&repeated); err != nil {
		return 0, err
	}
	switch {
	case repeated > 0:
		return 0, reportError("You have already reported this player")
	case recent >= reportsPerConnection:
		return 0, reportError("You cannot report more players right now")
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO player_reports(id,server_id,reporter_id,reporter_name,target_id,target_name,reason,created_at,cleared_at,cleared_by,cleared_name) VALUES (?,?,?,?,?,?,?,?,0,'','')`), security.Token(), v.ServerID, v.ReporterID, clip(v.ReporterName, 255), v.TargetID, clip(v.TargetName, 255), reason, now); err != nil {
		return 0, err
	}
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(DISTINCT reporter_id) FROM player_reports WHERE server_id=? AND target_id=? AND cleared_at=0 AND created_at>=?`), v.ServerID, v.TargetID, since).Scan(&reporters); err != nil {
		return 0, err
	}
	return reporters, tx.Commit()
}

// OpenReports is the in-game list for one server.
func (s *Store) OpenReports(ctx context.Context, server string, limit int) ([]Report, int64, error) {
	var total int64
	if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_reports WHERE server_id=? AND cleared_at=0`), server).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT reporter_name,target_name,reason,created_at FROM player_reports WHERE server_id=? AND cleared_at=0 ORDER BY created_at DESC,id DESC LIMIT ?`), server, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	result := []Report{}
	for rows.Next() {
		var v Report
		if err = rows.Scan(&v.ReporterName, &v.TargetName, &v.Reason, &v.CreatedAt); err != nil {
			return nil, 0, err
		}
		result = append(result, v)
	}
	return result, total, rows.Err()
}

func (s *Store) Reports(ctx context.Context, actor User, server string, open bool, page, size int) (DirectoryPage[Report], error) {
	result, err := directoryPage[Report](page, size, 100)
	if err != nil {
		return result, err
	}
	where, args := AccessPredicate("p.server_id"), []any{actor.ID}
	if server != "" {
		where += ` AND p.server_id=?`
		args = append(args, server)
	}
	if open {
		where += ` AND p.cleared_at=0`
	}
	grants, err := s.ServerAccess(ctx, actor.ID)
	if err != nil {
		return result, err
	}
	moderates := map[string]bool{}
	for _, v := range grants {
		moderates[v.ServerID] = v.Moderate
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_reports p WHERE `+where), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT p.id,p.server_id,COALESCE(g.name,''),p.reporter_id,p.reporter_name,p.target_id,p.target_name,p.reason,p.created_at,p.cleared_at,p.cleared_name FROM player_reports p LEFT JOIN game_servers g ON g.id=p.server_id WHERE `+where+` ORDER BY p.created_at DESC,p.id DESC LIMIT ? OFFSET ?`), append(args, size, (page-1)*size)...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v Report
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.ReporterID, &v.ReporterName, &v.TargetID, &v.TargetName, &v.Reason, &v.CreatedAt, &v.ClearedAt, &v.ClearedName); err != nil {
			rows.Close()
			return result, err
		}
		v.CanClear = v.ClearedAt == 0 && security.Allowed(actor.Role, "moderation.kick") && (actor.Role == "owner" || moderates[v.ServerID])
		result.Items = append(result.Items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	result = finishDirectoryPage(result)
	return result, tx.Commit()
}

// ClearReport is the website path for one report.
func (s *Store) ClearReport(ctx context.Context, actor User, id string, now int64) error {
	var server string
	var cleared int64
	if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT p.server_id,p.cleared_at FROM player_reports p WHERE p.id=? AND `+AccessPredicate("p.server_id")), id, actor.ID).Scan(&server, &cleared); err != nil {
		return err
	}
	if ok, err := s.ServerAllowed(ctx, actor.ID, server, "moderation.kick"); err != nil {
		return err
	} else if !ok {
		return ErrAccessDenied
	}
	if cleared != 0 {
		return penaltyError{ErrPenaltyConflict, "this report was already cleared"}
	}
	_, err := s.clearReports(ctx, PenaltyActor{actor.ID, actor.Username}, server, ` AND id=?`, now, id)
	return err
}

// ClearServerReports is the in-game path; the caller has checked the rank.
func (s *Store) ClearServerReports(ctx context.Context, actor RankedActor, server string, now int64) (int64, error) {
	own, err := s.PlayerRank(ctx, server, actor.PlayerID)
	if err != nil {
		return 0, err
	}
	if own.Level < actor.Required {
		return 0, ErrAccessDenied
	}
	return s.clearReports(ctx, actor.penaltyActor(), server, "", now)
}

func (s *Store) clearReports(ctx context.Context, actor PenaltyActor, server, where string, now int64, args ...any) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_reports SET cleared_at=?,cleared_by=?,cleared_name=? WHERE server_id=? AND cleared_at=0`+where), append([]any{now, actor.ID, actor.Name, server}, args...)...)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n > 0 {
		if err = s.auditTx(ctx, tx, actor.ID, "moderation.reports.clear", server); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit()
}

// SettleReports closes one player's open reports after an automatic action.
func (s *Store) SettleReports(ctx context.Context, server, target string, now int64) error {
	_, err := s.clearReports(ctx, PenaltyActor{SystemActor, "HiveOps"}, server, ` AND target_id=?`, now, target)
	return err
}

type ChatCommand struct {
	EventID    string `json:"id"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	Command    string `json:"command"`
	Arguments  string `json:"arguments"`
	State      string `json:"state"`
	Detail     string `json:"detail"`
	CreatedAt  int64  `json:"created_at"`
	FinishedAt int64  `json:"finished_at"`
}

// ClaimChatCommand stores a command before it runs. A log line that was already
// claimed returns false, so one typed command can never run twice.
func (s *Store) ClaimChatCommand(ctx context.Context, v ChatCommand) (bool, error) {
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO chat_commands(event_id,server_id,player_id,name,command,arguments,state,detail,created_at,finished_at) VALUES (?,?,?,?,?,?,?,?,?,?)`), v.EventID, v.ServerID, v.PlayerID, clip(v.Name, 255), v.Command, clip(v.Arguments, 255), v.State, v.Detail, v.CreatedAt, v.FinishedAt)
	if err == nil {
		return true, nil
	}
	var n int
	if check := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM chat_commands WHERE event_id=?`), v.EventID).Scan(&n); check == nil && n == 1 {
		return false, nil
	}
	return false, err
}

func (s *Store) FinishChatCommand(ctx context.Context, id, state, detail string, now int64) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE chat_commands SET state=?,detail=?,finished_at=? WHERE event_id=? AND state='running'`), state, clip(detail, 255), now, id)
	return err
}

// RecoverChatCommands never replays: what an interrupted command did is unknown.
func (s *Store) RecoverChatCommands(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE chat_commands SET state='uncertain',detail='HiveOps stopped before the outcome was known',finished_at=? WHERE state='running'`), time.Now().UnixMilli())
	return err
}

func (s *Store) AuditChat(ctx context.Context, player, action, server string) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), player, "chat."+action, server, time.Now().Unix())
	return err
}

func (s *Store) ChatCommands(ctx context.Context, actor User, server string, page, size int) (DirectoryPage[ChatCommand], error) {
	result, err := directoryPage[ChatCommand](page, size, 100)
	if err != nil {
		return result, err
	}
	where, args := AccessPredicate("p.server_id"), []any{actor.ID}
	if server != "" {
		where += ` AND p.server_id=?`
		args = append(args, server)
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM chat_commands p WHERE `+where), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT p.event_id,p.server_id,COALESCE(g.name,''),p.player_id,p.name,p.command,p.arguments,p.state,p.detail,p.created_at,p.finished_at FROM chat_commands p LEFT JOIN game_servers g ON g.id=p.server_id WHERE `+where+` ORDER BY p.created_at DESC,p.event_id DESC LIMIT ? OFFSET ?`), append(args, size, (page-1)*size)...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v ChatCommand
		if err = rows.Scan(&v.EventID, &v.ServerID, &v.ServerName, &v.PlayerID, &v.Name, &v.Command, &v.Arguments, &v.State, &v.Detail, &v.CreatedAt, &v.FinishedAt); err != nil {
			rows.Close()
			return result, err
		}
		result.Items = append(result.Items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	result = finishDirectoryPage(result)
	return result, tx.Commit()
}

type FoundPlayer struct {
	PlayerID, GUID, Name string
	LastSeen             int64
}

// FindPlayers looks only at observations on one server, so a lookup in game never
// reveals names or activity from another one.
func (s *Store) FindPlayers(ctx context.Context, server, term string, limit int) ([]FoundPlayer, error) {
	like := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(term)) + "%"
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT player_id,guid,name,MAX(observed_at) FROM player_observations WHERE server_id=? AND (guid=? OR LOWER(name) LIKE ? ESCAPE '!') GROUP BY player_id,guid,name ORDER BY MAX(observed_at) DESC,player_id LIMIT 50`), server, strings.ToLower(term), like)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result, seen := []FoundPlayer{}, map[string]bool{}
	for rows.Next() {
		var v FoundPlayer
		if err = rows.Scan(&v.PlayerID, &v.GUID, &v.Name, &v.LastSeen); err != nil {
			return nil, err
		}
		if !seen[v.PlayerID] && len(result) < limit {
			seen[v.PlayerID] = true
			result = append(result, v)
		}
	}
	return result, rows.Err()
}

// Aliases lists the names one player used on one server, most recent first.
func (s *Store) Aliases(ctx context.Context, server, player string, limit int) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT name FROM player_observations WHERE server_id=? AND player_id=? GROUP BY name ORDER BY MAX(observed_at) DESC,name LIMIT ?`), server, player, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		result = append(result, name)
	}
	return result, rows.Err()
}

// OpenIdentities maps lower-case GUIDs of current connections to the exact
// identity in the log, which is what ranks and history are stored under.
func (s *Store) OpenIdentities(ctx context.Context, server string) (map[string]FoundPlayer, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.player_id,p.guid,p.name FROM player_sessions p JOIN log_streams l ON l.source_id=p.source_id AND l.server_id=p.server_id WHERE p.server_id=? AND p.end_reason='' ORDER BY p.started_at DESC,p.id LIMIT 256`), server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]FoundPlayer{}
	for rows.Next() {
		var v FoundPlayer
		if err = rows.Scan(&v.PlayerID, &v.GUID, &v.Name); err != nil {
			return nil, err
		}
		if key := strings.ToLower(v.GUID); result[key].PlayerID == "" {
			result[key] = v
		}
	}
	return result, rows.Err()
}
