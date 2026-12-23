package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

// In-game ranks follow the inspected IW4MAdmin order. Its "Flagged" level is a
// penalty here, so the value 1 is never stored.
const (
	RankUser        = 0
	RankTrusted     = 2
	RankModerator   = 3
	RankAdmin       = 4
	RankSeniorAdmin = 5
	RankOwner       = 6
)

var RankNames = map[int]string{RankUser: "User", RankTrusted: "Trusted", RankModerator: "Moderator", RankAdmin: "Administrator", RankSeniorAdmin: "Senior Admin", RankOwner: "Owner"}

var ErrRankInput = errors.New("invalid rank change")

type rankError string

func (e rankError) Error() string { return string(e) }
func (e rankError) Unwrap() error { return ErrRankInput }

func (s *Store) migrateChat(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS chat_settings(id INTEGER PRIMARY KEY,payload TEXT NOT NULL,updated_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS chat_servers(server_id VARCHAR(64) PRIMARY KEY,enabled INTEGER NOT NULL,payload TEXT NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		// server_id is empty for a rank held on every server.
		`CREATE TABLE IF NOT EXISTS player_ranks(player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,rank_level INTEGER NOT NULL,guid VARCHAR(128) NOT NULL,name VARCHAR(255) NOT NULL,masked INTEGER NOT NULL,updated_by VARCHAR(64) NOT NULL,updated_name VARCHAR(64) NOT NULL,updated_at BIGINT NOT NULL,PRIMARY KEY(player_id,server_id))`,
		`CREATE TABLE IF NOT EXISTS account_players(user_id VARCHAR(64) PRIMARY KEY,player_id VARCHAR(64) NOT NULL UNIQUE,linked_by VARCHAR(64) NOT NULL,linked_at BIGINT NOT NULL,FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS player_reports(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,reporter_id VARCHAR(64) NOT NULL,reporter_name VARCHAR(255) NOT NULL,target_id VARCHAR(64) NOT NULL,target_name VARCHAR(255) NOT NULL,reason VARCHAR(255) NOT NULL,created_at BIGINT NOT NULL,cleared_at BIGINT NOT NULL,cleared_by VARCHAR(64) NOT NULL,cleared_name VARCHAR(64) NOT NULL,UNIQUE(server_id,cleared_at,created_at,id))`,
		`CREATE TABLE IF NOT EXISTS chat_commands(event_id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,name VARCHAR(255) NOT NULL,command VARCHAR(32) NOT NULL,arguments VARCHAR(255) NOT NULL,state VARCHAR(16) NOT NULL,detail VARCHAR(255) NOT NULL,created_at BIGINT NOT NULL,finished_at BIGINT NOT NULL,UNIQUE(server_id,created_at,event_id))`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("chat command migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 13, time.Now().Unix()); err != nil {
		return errors.New("record chat command migration failed")
	}
	return nil
}

// RankedActor is an in-game player acting with a command that needs Required.
type RankedActor struct {
	PlayerID, Name string
	Required       int
}

func (a RankedActor) penaltyActor() PenaltyActor { return PenaltyActor{a.PlayerID, clip(a.Name, 64)} }

func clip(text string, runes int) string {
	text = strings.ToValidUTF8(text, "")
	if utf8.RuneCountInString(text) > runes {
		text = string([]rune(text)[:runes])
	}
	return text
}

type HeldRank struct {
	Level  int
	Masked bool
}

// PlayerRank is the higher of a player's all-server and per-server rank.
func (s *Store) PlayerRank(ctx context.Context, server, player string) (HeldRank, error) {
	var level, masked int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COALESCE(MAX(rank_level),0),COALESCE(MAX(masked),0) FROM player_ranks WHERE player_id=? AND (server_id='' OR server_id=?)`), player, server).Scan(&level, &masked)
	return HeldRank{level, masked == 1}, err
}

// ServerRanks returns everybody above User on one server.
func (s *Store) ServerRanks(ctx context.Context, server string) (map[string]HeldRank, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT player_id,MAX(rank_level),MAX(masked) FROM player_ranks WHERE server_id='' OR server_id=? GROUP BY player_id HAVING MAX(rank_level)>0`), server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]HeldRank{}
	for rows.Next() {
		var id string
		var level, masked int
		if err = rows.Scan(&id, &level, &masked); err != nil {
			return nil, err
		}
		result[id] = HeldRank{level, masked == 1}
	}
	return result, rows.Err()
}

// Outranks is the rule for acting on somebody else: hold the required rank on
// this server now, and stand strictly above the target.
func (s *Store) Outranks(ctx context.Context, actor RankedActor, server, target string) (bool, error) {
	own, err := s.PlayerRank(ctx, server, actor.PlayerID)
	if err != nil || server == "" || own.Level < actor.Required || actor.PlayerID == target {
		return false, err
	}
	other, err := s.PlayerRank(ctx, server, target)
	return err == nil && own.Level > other.Level, err
}

type RankEntry struct {
	PlayerID    string `json:"player_id"`
	GUID        string `json:"guid"`
	Name        string `json:"name"`
	ServerID    string `json:"server_id"`
	ServerName  string `json:"server_name"`
	AllServers  bool   `json:"all_servers"`
	Rank        int    `json:"rank"`
	RankName    string `json:"rank_name"`
	Masked      bool   `json:"masked"`
	UpdatedName string `json:"updated_name"`
	UpdatedAt   int64  `json:"updated_at"`
}
type LinkedAccount struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	PlayerID string `json:"player_id"`
	Name     string `json:"name"`
	LinkedAt int64  `json:"linked_at"`
}

// Ranks and links are owner-only, like the staff accounts they resemble.
func (s *Store) Ranks(ctx context.Context) ([]RankEntry, []LinkedAccount, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.player_id,r.guid,r.name,r.server_id,COALESCE(g.name,''),r.rank_level,r.masked,r.updated_name,r.updated_at FROM player_ranks r LEFT JOIN game_servers g ON g.id=r.server_id WHERE r.rank_level>0 ORDER BY r.rank_level DESC,r.name,r.player_id,r.server_id LIMIT 1000`)
	if err != nil {
		return nil, nil, err
	}
	ranks := []RankEntry{}
	for rows.Next() {
		var v RankEntry
		var masked int
		if err = rows.Scan(&v.PlayerID, &v.GUID, &v.Name, &v.ServerID, &v.ServerName, &v.Rank, &masked, &v.UpdatedName, &v.UpdatedAt); err != nil {
			rows.Close()
			return nil, nil, err
		}
		v.Masked, v.AllServers, v.RankName = masked == 1, v.ServerID == "", RankNames[v.Rank]
		ranks = append(ranks, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT a.user_id,u.username,a.player_id,COALESCE((SELECT o.name FROM player_observations o WHERE o.player_id=a.player_id ORDER BY o.observed_at DESC,o.sequence DESC LIMIT 1),''),a.linked_at FROM account_players a JOIN users u ON u.id=a.user_id ORDER BY u.username LIMIT 100`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	links := []LinkedAccount{}
	for rows.Next() {
		var v LinkedAccount
		if err = rows.Scan(&v.UserID, &v.Username, &v.PlayerID, &v.Name, &v.LinkedAt); err != nil {
			return nil, nil, err
		}
		links = append(links, v)
	}
	return ranks, links, rows.Err()
}

type RankRequest struct {
	PlayerID   string `json:"player_id"`
	ServerID   string `json:"server_id"`
	AllServers bool   `json:"all_servers"`
	Rank       int    `json:"rank"`
}

func (s *Store) ownerTx(ctx context.Context, actor string) (*sql.Tx, User, error) {
	var u User
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, u, err
	}
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT id,username,role FROM users WHERE id=?`), actor).Scan(&u.ID, &u.Username, &u.Role); err != nil || u.Role != "owner" {
		tx.Rollback()
		return nil, u, ErrAccessDenied
	}
	return tx, u, nil
}

func (s *Store) auditTx(ctx context.Context, tx *sql.Tx, actor, action, target string) error {
	_, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor, action, target, time.Now().Unix())
	return err
}

// SetRank is the website path and the only one that can create an in-game Owner.
func (s *Store) SetRank(ctx context.Context, actor string, v RankRequest, now int64) error {
	if _, ok := RankNames[v.Rank]; !ok || v.AllServers == (v.ServerID != "") {
		return rankError("choose a rank, and one server or all servers")
	}
	tx, owner, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !v.AllServers {
		var n int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM game_servers WHERE id=?`), v.ServerID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
	}
	if err = s.writeRank(ctx, tx, PenaltyActor{owner.ID, owner.Username}, v, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) writeRank(ctx context.Context, tx *sql.Tx, actor PenaltyActor, v RankRequest, now int64) error {
	var guid, name string
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT guid,name FROM player_observations WHERE player_id=? ORDER BY observed_at DESC,sequence DESC LIMIT 1`), v.PlayerID).Scan(&guid, &name); err != nil {
		return err
	}
	if !penalisable(guid) {
		return rankError("this identity is a bot or a shared placeholder, so it cannot hold a rank")
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM player_ranks WHERE player_id=? AND server_id=?`), v.PlayerID, v.ServerID); err != nil {
		return err
	}
	// A rank of 0 stays as a row, so who removed it and when is not lost.
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO player_ranks(player_id,server_id,rank_level,guid,name,masked,updated_by,updated_name,updated_at) VALUES (?,?,?,?,?,0,?,?,?)`), v.PlayerID, v.ServerID, v.Rank, guid, name, actor.ID, actor.Name, now); err != nil {
		return err
	}
	target := v.ServerID
	if v.AllServers {
		target = v.PlayerID
	}
	return s.auditTx(ctx, tx, actor.ID, "ranks.set", target)
}

// SetRankInGame lets an in-game Owner change ranks below Owner. An owner of all
// servers sets an all-server rank, and an owner of one server only that server's.
func (s *Store) SetRankInGame(ctx context.Context, actor RankedActor, server, target string, rank int, now int64) (all bool, err error) {
	if _, ok := RankNames[rank]; !ok || rank >= RankOwner {
		return false, rankError("the Owner rank can only be given on the website")
	}
	actor.Required = RankOwner
	if ok, err := s.Outranks(ctx, actor, server, target); err != nil {
		return false, err
	} else if !ok {
		return false, ErrAccessDenied
	}
	if all, err = s.globalOwner(ctx, actor.PlayerID); err != nil {
		return false, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return all, err
	}
	defer tx.Rollback()
	v := RankRequest{PlayerID: target, ServerID: server, Rank: rank, AllServers: all}
	if all {
		v.ServerID = ""
		// Otherwise a leftover server rank would silently outlast a demotion.
		var above int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_ranks WHERE player_id=? AND server_id<>'' AND rank_level=?`), target, RankOwner).Scan(&above); err != nil {
			return all, err
		}
		if above > 0 {
			return all, rankError("this player owns a server; change that on the website")
		}
		if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_ranks SET rank_level=?,updated_by=?,updated_name=?,updated_at=? WHERE player_id=? AND server_id<>'' AND rank_level>?`), rank, actor.PlayerID, clip(actor.Name, 64), now, target, rank); err != nil {
			return all, err
		}
	}
	if err = s.writeRank(ctx, tx, actor.penaltyActor(), v, now); err != nil {
		return all, err
	}
	return all, tx.Commit()
}

func (s *Store) globalOwner(ctx context.Context, player string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_ranks WHERE player_id=? AND server_id='' AND rank_level=?`), player, RankOwner).Scan(&n)
	return n > 0, err
}

// PruneRanks returns Trusted and Moderator ranks to User when their holder has
// not been seen for the given number of days, as IW4MAdmin's prune does.
func (s *Store) PruneRanks(ctx context.Context, actor RankedActor, server string, days int, now int64) (int64, error) {
	if days < 1 || days > 3650 {
		return 0, rankError("choose 1 to 3650 days")
	}
	own, err := s.PlayerRank(ctx, server, actor.PlayerID)
	if err != nil {
		return 0, err
	}
	if own.Level < RankOwner {
		return 0, ErrAccessDenied
	}
	all, err := s.globalOwner(ctx, actor.PlayerID)
	if err != nil {
		return 0, err
	}
	cutoff := now - int64(days)*24*3600*1000
	where, args := `rank_level IN (2,3) AND updated_at<? AND player_id<>? AND NOT EXISTS(SELECT 1 FROM player_observations o WHERE o.player_id=player_ranks.player_id AND o.observed_at>=?)`, []any{cutoff, actor.PlayerID, cutoff}
	target := actor.PlayerID
	if !all {
		where += ` AND server_id=?`
		args = append(args, server)
		target = server
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_ranks SET rank_level=0,updated_by=?,updated_name=?,updated_at=? WHERE `+where), append([]any{actor.PlayerID, clip(actor.Name, 64), now}, args...)...)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err = s.auditTx(ctx, tx, actor.PlayerID, "ranks.prune", target); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// ToggleMask hides a ranked player from !admins and from announcements.
func (s *Store) ToggleMask(ctx context.Context, server, player string) (bool, error) {
	held, err := s.PlayerRank(ctx, server, player)
	if err != nil {
		return false, err
	}
	next := 1
	if held.Masked {
		next = 0
	}
	_, err = s.DB.ExecContext(ctx, s.Bind(`UPDATE player_ranks SET masked=? WHERE player_id=? AND (server_id='' OR server_id=?)`), next, player, server)
	return next == 1, err
}

// LinkAccount ties a staff account to one player. Only an owner may do it: a
// self-service claim could name somebody else's identity. An empty player unlinks.
func (s *Store) LinkAccount(ctx context.Context, actor, user, player string, now int64) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM users WHERE id=?`), user).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM account_players WHERE user_id=?`), user); err != nil {
		return err
	}
	if player != "" {
		var guid string
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT guid FROM player_observations WHERE player_id=? ORDER BY observed_at DESC,sequence DESC LIMIT 1`), player).Scan(&guid); err != nil {
			return err
		}
		if !penalisable(guid) {
			return rankError("this identity is a bot or a shared placeholder, so it cannot be linked")
		}
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM account_players WHERE player_id=?`), player).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return rankError("this player is already linked to another account")
		}
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO account_players(user_id,player_id,linked_by,linked_at) VALUES (?,?,?,?)`), user, player, actor, now); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "staff.player.link", user); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) LinkedPlayer(ctx context.Context, user string) (string, error) {
	var player string
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT player_id FROM account_players WHERE user_id=?`), user).Scan(&player)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return player, err
}

func (s *Store) LinkedUser(ctx context.Context, player string) (User, error) {
	var u User
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT u.id,u.username,u.role,u.password_hash FROM account_players a JOIN users u ON u.id=a.user_id WHERE a.player_id=?`), player).Scan(&u.ID, &u.Username, &u.Role, &u.PasswordHash)
	return u, err
}
