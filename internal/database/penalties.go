package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

const (
	PenaltyWarn    = "warn"
	PenaltyKick    = "kick"
	PenaltyTempBan = "tempban"
	PenaltyBan     = "ban"
	// Mutes and flags last until they are lifted; a temporary mute also expires.
	PenaltyMute     = "mute"
	PenaltyTempMute = "tempmute"
	PenaltyFlag     = "flag"

	// SystemActor marks work HiveOps performs itself; it is never a staff account.
	SystemActor = "hiveops-system"

	// Both values follow the inspected IW4MAdmin defaults: MaximumTempBanTime is
	// 30 days, and the fourth warning in one connection kicks the player.
	MaxTempBan   = 30 * 24 * time.Hour
	WarningLimit = 4

	// A pending delivery is owned by a running command. It becomes eligible again
	// only if that command never reported back.
	pendingDelivery = 5 * time.Minute
	sessionFresh    = 90 * time.Second
)

var ErrPenaltyInput = errors.New("invalid penalty")
var ErrPenaltyConflict = errors.New("penalty conflict")

type penaltyError struct {
	kind    error
	message string
}

func (e penaltyError) Error() string { return e.message }
func (e penaltyError) Unwrap() error { return e.kind }

func (s *Store) migratePenalties(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS server_moderators(user_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,PRIMARY KEY(user_id,server_id),FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		// server_id is empty for a penalty covering every server. It deliberately has
		// no foreign key, so removing a server or account never erases history.
		`CREATE TABLE IF NOT EXISTS player_penalties(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,guid VARCHAR(128) NOT NULL,name VARCHAR(255) NOT NULL,kind VARCHAR(16) NOT NULL,reason VARCHAR(255) NOT NULL,automatic INTEGER NOT NULL,actor_id VARCHAR(64) NOT NULL,actor_name VARCHAR(64) NOT NULL,created_at BIGINT NOT NULL,expires_at BIGINT NOT NULL,lifted_at BIGINT NOT NULL,lifted_by VARCHAR(64) NOT NULL,lifted_name VARCHAR(64) NOT NULL,lift_reason VARCHAR(255) NOT NULL,UNIQUE(player_id,created_at,id),UNIQUE(server_id,created_at,id))`,
		`CREATE TABLE IF NOT EXISTS penalty_deliveries(penalty_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,session_id VARCHAR(64) NOT NULL,state VARCHAR(16) NOT NULL,detail VARCHAR(255) NOT NULL,attempts INTEGER NOT NULL,updated_at BIGINT NOT NULL,next_attempt_at BIGINT NOT NULL,PRIMARY KEY(penalty_id,server_id,session_id),FOREIGN KEY(penalty_id) REFERENCES player_penalties(id) ON DELETE CASCADE)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("penalty migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 12, time.Now().Unix()); err != nil {
		return errors.New("record penalty migration failed")
	}
	return nil
}

// Penalty is a permanent record. Lifting or replacing one never deletes it.
type Penalty struct {
	ID         string          `json:"id"`
	ServerID   string          `json:"server_id"`
	ServerName string          `json:"server_name"`
	AllServers bool            `json:"all_servers"`
	PlayerID   string          `json:"player_id"`
	GUID       string          `json:"guid"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	Reason     string          `json:"reason"`
	Automatic  bool            `json:"automatic"`
	ActorID    string          `json:"-"`
	ActorName  string          `json:"actor_name"`
	CreatedAt  int64           `json:"created_at"`
	ExpiresAt  int64           `json:"expires_at"`
	LiftedAt   int64           `json:"lifted_at"`
	LiftedName string          `json:"lifted_name"`
	LiftReason string          `json:"lift_reason"`
	Active     bool            `json:"active"`
	Connected  bool            `json:"connected"`
	CanLift    bool            `json:"can_lift"`
	Delivery   PenaltyDelivery `json:"delivery"`
}

// PenaltyDelivery is the latest attempt to act on the game server. State is one
// of none, pending, shadow, blocked, not_connected, sent, confirmed, failed or
// uncertain, or released once an ended mute was undone; only confirmed means the player was seen and then seen to be gone.
type PenaltyDelivery struct {
	State     string `json:"state"`
	Detail    string `json:"detail"`
	UpdatedAt int64  `json:"updated_at"`
}

type PenaltyRequest struct {
	PlayerID        string `json:"player_id"`
	ServerID        string `json:"server_id"`
	AllServers      bool   `json:"all_servers"`
	Kind            string `json:"kind"`
	Reason          string `json:"reason"`
	DurationMinutes int64  `json:"duration_minutes"`
	Confirm         bool   `json:"confirm"`
}

// PendingAction is one durable delivery that a caller must now perform.
type PendingAction struct {
	Penalty           Penalty
	ServerID, Session string
	Warnings          int
	// Removed means an earlier attempt already saw this connection end.
	Removed bool
}

func PenaltyCapability(kind string) string {
	switch kind {
	case PenaltyWarn:
		return "moderation.warn"
	case PenaltyKick, PenaltyMute, PenaltyTempMute, PenaltyFlag:
		return "moderation.kick"
	default:
		return "moderation.ban"
	}
}

func cleanReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 200 || strings.ContainsFunc(reason, unicode.IsControl) {
		return "", penaltyError{ErrPenaltyInput, "give a reason of 1-200 characters on one line"}
	}
	return reason, nil
}

func validatePenalty(v *PenaltyRequest) error {
	switch v.Kind {
	case PenaltyWarn, PenaltyKick, PenaltyBan, PenaltyMute, PenaltyFlag:
		if v.DurationMinutes != 0 {
			return penaltyError{ErrPenaltyInput, "only temporary bans and mutes take a duration"}
		}
	case PenaltyTempBan, PenaltyTempMute:
		if v.DurationMinutes < 1 || v.DurationMinutes > int64(MaxTempBan/time.Minute) {
			return penaltyError{ErrPenaltyInput, "temporary bans and mutes last from 1 minute to 30 days"}
		}
	default:
		return penaltyError{ErrPenaltyInput, "choose warn, kick, tempban, ban, mute, tempmute or flag"}
	}
	if v.AllServers && v.Kind != PenaltyTempBan && v.Kind != PenaltyBan {
		return penaltyError{ErrPenaltyInput, "only bans can cover all servers"}
	}
	if v.AllServers == (v.ServerID != "") {
		return penaltyError{ErrPenaltyInput, "choose one server, or all servers"}
	}
	if !v.Confirm {
		return penaltyError{ErrPenaltyInput, "explicit confirmation is required"}
	}
	var err error
	v.Reason, err = cleanReason(v.Reason)
	return err
}

// Shared placeholder GUIDs do not identify one person, so a ban on one would hit
// everybody using it. Bot identities are not people either.
func RealIdentity(guid string) bool { return penalisable(guid) }

func penalisable(guid string) bool {
	return strings.Trim(guid, "0") != "" && !strings.HasPrefix(strings.ToLower(guid), "bot")
}

// PenaltyActor is who a record is attributed to: a staff account, an in-game
// player or HiveOps itself. Authorisation always happens before one is built.
type PenaltyActor struct{ ID, Name string }

// CreatePenalty records a penalty, its audit entry and its first delivery in one
// transaction. Nothing is sent here; the returned actions still have to be run.
func (s *Store) CreatePenalty(ctx context.Context, actor User, v PenaltyRequest, now int64) (Penalty, []PendingAction, error) {
	var none Penalty
	if err := validatePenalty(&v); err != nil {
		return none, nil, err
	}
	if v.AllServers {
		current, err := s.User(ctx, actor.ID)
		if err != nil || !security.Allowed(current.Role, "moderation.global") {
			return none, nil, ErrAccessDenied
		}
	} else if allowed, err := s.ServerAllowed(ctx, actor.ID, v.ServerID, PenaltyCapability(v.Kind)); err != nil {
		return none, nil, err
	} else if !allowed {
		return none, nil, ErrAccessDenied
	}
	return s.createPenalty(ctx, PenaltyActor{actor.ID, actor.Username}, v, false, now)
}

// CreateRankedPenalty is the in-game path. The issuer needs the command's rank on
// this server and must outrank the target; it never covers all servers.
func (s *Store) CreateRankedPenalty(ctx context.Context, actor RankedActor, v PenaltyRequest, now int64) (Penalty, []PendingAction, error) {
	if err := validatePenalty(&v); err != nil {
		return Penalty{}, nil, err
	}
	if ok, err := s.Outranks(ctx, actor, v.ServerID, v.PlayerID); err != nil {
		return Penalty{}, nil, err
	} else if !ok || v.AllServers {
		return Penalty{}, nil, ErrAccessDenied
	}
	return s.createPenalty(ctx, actor.penaltyActor(), v, false, now)
}

// CreateAutomaticPenalty is for owner-configured rules only.
func (s *Store) CreateAutomaticPenalty(ctx context.Context, v PenaltyRequest, now int64) (Penalty, []PendingAction, error) {
	if err := validatePenalty(&v); err != nil {
		return Penalty{}, nil, err
	}
	if v.AllServers {
		return Penalty{}, nil, ErrAccessDenied
	}
	return s.createPenalty(ctx, PenaltyActor{SystemActor, "HiveOps"}, v, true, now)
}

// Kinds that replace or exclude one another for the same player and scope.
var penaltyFamilies = map[string]struct{ permanent, temporary, conflict, replaced string }{
	PenaltyBan:      {PenaltyBan, PenaltyTempBan, "this player is already permanently banned here; lift that ban first", "Replaced by a newer ban"},
	PenaltyTempBan:  {PenaltyBan, PenaltyTempBan, "this player is already permanently banned here; lift that ban first", "Replaced by a newer ban"},
	PenaltyMute:     {PenaltyMute, PenaltyTempMute, "this player is already muted here; lift that mute first", "Replaced by a newer mute"},
	PenaltyTempMute: {PenaltyMute, PenaltyTempMute, "this player is already muted here; lift that mute first", "Replaced by a newer mute"},
	PenaltyFlag:     {PenaltyFlag, "", "this player is already flagged here", ""},
}

func (s *Store) createPenalty(ctx context.Context, actor PenaltyActor, v PenaltyRequest, automatic bool, now int64) (Penalty, []PendingAction, error) {
	var none Penalty
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return none, nil, err
	}
	defer tx.Rollback()
	// Serialises competing penalties for the same player on every provider.
	if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE players SET name=name WHERE id=?`), v.PlayerID); err != nil {
		return none, nil, err
	}
	p := Penalty{ID: security.Token(), ServerID: v.ServerID, AllServers: v.AllServers, PlayerID: v.PlayerID, Kind: v.Kind, Reason: v.Reason, Automatic: automatic, ActorID: actor.ID, ActorName: actor.Name, CreatedAt: now}
	where, args := "", []any{v.PlayerID}
	if !v.AllServers {
		where = " AND server_id=?"
		args = append(args, v.ServerID)
	}
	// The name comes only from the penalty's own scope.
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT guid,name FROM player_observations WHERE player_id=?`+where+` ORDER BY observed_at DESC,sequence DESC LIMIT 1`), args...).Scan(&p.GUID, &p.Name); err != nil {
		return none, nil, err
	}
	if !penalisable(p.GUID) {
		return none, nil, penaltyError{ErrPenaltyInput, "this identity is a bot or a shared placeholder, so it cannot be penalised"}
	}
	if v.DurationMinutes > 0 {
		p.ExpiresAt = now + v.DurationMinutes*60000
	}
	if family, ok := penaltyFamilies[v.Kind]; ok {
		var permanent int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_penalties WHERE player_id=? AND server_id=? AND kind=? AND lifted_at=0`), p.PlayerID, p.ServerID, family.permanent).Scan(&permanent); err != nil {
			return none, nil, err
		}
		if permanent > 0 {
			return none, nil, penaltyError{ErrPenaltyConflict, family.conflict}
		}
		if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_penalties SET lifted_at=?,lifted_by=?,lifted_name=?,lift_reason=? WHERE player_id=? AND server_id=? AND kind=? AND lifted_at=0 AND expires_at>?`), now, actor.ID, actor.Name, family.replaced, p.PlayerID, p.ServerID, family.temporary, now); err != nil {
			return none, nil, err
		}
	}
	if err = s.insertPenalty(ctx, tx, p); err != nil {
		return none, nil, err
	}
	target := p.ServerID
	if p.AllServers {
		target = p.PlayerID
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor.ID, "moderation."+p.Kind, target, now/1000); err != nil {
		return none, nil, err
	}
	actions := []PendingAction{}
	// An all-server ban has no single place to act. The enforcement worker finds
	// every server where the player is currently connected. A flag is only a mark
	// for staff, so nothing is ever sent for it.
	if !p.AllServers && p.Kind != PenaltyFlag {
		session, started, err := s.openSession(ctx, tx, p.ServerID, p.PlayerID)
		if err != nil {
			return none, nil, err
		}
		warnings := 0
		if p.Kind == PenaltyWarn && session != "" {
			if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_penalties WHERE player_id=? AND server_id=? AND kind='warn' AND lifted_at=0 AND created_at>=?`), p.PlayerID, p.ServerID, started).Scan(&warnings); err != nil {
				return none, nil, err
			}
		}
		act := p
		if warnings >= WarningLimit {
			// The kick replaces the warning message, as in IW4MAdmin.
			if err = s.insertDelivery(ctx, tx, p.ID, p.ServerID, session, "none", "Warning limit reached; the player is kicked instead", now, 0); err != nil {
				return none, nil, err
			}
			act.ID, act.Kind, act.Reason, act.Automatic, act.ActorID, act.ActorName = security.Token(), PenaltyKick, "Too many warnings", true, SystemActor, "HiveOps"
			if err = s.insertPenalty(ctx, tx, act); err != nil {
				return none, nil, err
			}
		}
		if err = s.insertDelivery(ctx, tx, act.ID, act.ServerID, session, "pending", "", now, now+pendingDelivery.Milliseconds()); err != nil {
			return none, nil, err
		}
		actions = append(actions, PendingAction{Penalty: act, ServerID: act.ServerID, Session: session, Warnings: warnings})
	}
	return p, actions, tx.Commit()
}

func (s *Store) insertPenalty(ctx context.Context, tx *sql.Tx, p Penalty) error {
	automatic := 0
	if p.Automatic {
		automatic = 1
	}
	_, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO player_penalties(id,server_id,player_id,guid,name,kind,reason,automatic,actor_id,actor_name,created_at,expires_at,lifted_at,lifted_by,lifted_name,lift_reason) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,0,'','','')`), p.ID, p.ServerID, p.PlayerID, p.GUID, p.Name, p.Kind, p.Reason, automatic, p.ActorID, p.ActorName, p.CreatedAt, p.ExpiresAt)
	return err
}

func (s *Store) insertDelivery(ctx context.Context, tx *sql.Tx, penalty, server, session, state, detail string, now, next int64) error {
	_, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO penalty_deliveries(penalty_id,server_id,session_id,state,detail,attempts,updated_at,next_attempt_at) VALUES (?,?,?,?,?,1,?,?)`), penalty, server, session, state, detail, now, next)
	return err
}

func (s *Store) openSession(ctx context.Context, tx *sql.Tx, server, player string) (string, int64, error) {
	var id string
	var started int64
	err := tx.QueryRowContext(ctx, s.Bind(`SELECT p.id,p.started_at FROM player_sessions p JOIN log_streams l ON l.source_id=p.source_id AND l.server_id=p.server_id WHERE p.server_id=? AND p.player_id=? AND p.end_reason='' ORDER BY p.started_at DESC,p.id DESC LIMIT 1`), server, player).Scan(&id, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return id, started, err
}

// FinishDelivery stores what is actually known about an attempt. Retry delay
// doubles from 30 seconds to at most ten minutes while a ban stays relevant.
func (s *Store) FinishDelivery(ctx context.Context, a PendingAction, state, detail string, now int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var attempts int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT attempts FROM penalty_deliveries WHERE penalty_id=? AND server_id=? AND session_id=?`), a.Penalty.ID, a.ServerID, a.Session).Scan(&attempts); err != nil {
		return err
	}
	delay := min(30*time.Second<<min(max(attempts-1, 0), 5), 10*time.Minute)
	if a.Removed && state == "not_connected" {
		// The log has not recorded the quit yet; the earlier removal still stands.
		state, detail = "confirmed", "The player left the server after the kick"
	}
	if state == "shadow" || state == "sent" {
		// There is nothing to wait for after shadow mode, or before undoing a mute.
		delay = 0
	}
	if len(detail) > 255 {
		detail = strings.ToValidUTF8(detail[:255], "")
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE penalty_deliveries SET state=?,detail=?,updated_at=?,next_attempt_at=? WHERE penalty_id=? AND server_id=? AND session_id=?`), state, detail, now, now+delay.Milliseconds(), a.Penalty.ID, a.ServerID, a.Session); err != nil {
		return err
	}
	return tx.Commit()
}

const activeBan = `p.kind IN ('ban','tempban') AND p.lifted_at=0 AND (p.expires_at=0 OR p.expires_at>?)`
const activeMute = `p.kind IN ('mute','tempmute') AND p.lifted_at=0 AND (p.expires_at=0 OR p.expires_at>?)`
const activePenalty = `p.kind IN ('ban','tempban','mute','tempmute','flag') AND p.lifted_at=0 AND (p.expires_at=0 OR p.expires_at>?)`

// ClaimBannedSessions finds banned players on currently followed servers and
// durably marks each attempt pending before it is returned. It needs no cursor,
// so a restart, a missed join or a ban issued elsewhere are all picked up.
func (s *Store) ClaimBannedSessions(ctx context.Context, now int64, limit int) ([]PendingAction, error) {
	return s.claimSessions(ctx, activeBan, now, limit)
}

// ClaimMutedSessions finds connections whose standing mute was never delivered.
// One answered mute is enough per connection.
func (s *Store) ClaimMutedSessions(ctx context.Context, now int64, limit int) ([]PendingAction, error) {
	return s.claimSessions(ctx, activeMute+` AND (d.state IS NULL OR d.state<>'sent')`, now, limit)
}

func (s *Store) claimSessions(ctx context.Context, standing string, now int64, limit int) ([]PendingAction, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.id,p.server_id,p.player_id,p.guid,p.kind,p.reason,p.expires_at,c.server_id,c.id,COALESCE(d.attempts,0),COALESCE(d.state,'') FROM player_sessions c JOIN player_session_sources x ON x.source_id=c.source_id JOIN log_streams l ON l.source_id=c.source_id AND l.server_id=c.server_id JOIN player_penalties p ON p.player_id=c.player_id AND (p.server_id=c.server_id OR p.server_id='') LEFT JOIN penalty_deliveries d ON d.penalty_id=p.id AND d.server_id=c.server_id AND d.session_id=c.id WHERE c.end_reason='' AND x.last_observed_at>=? AND `+standing+` AND (d.penalty_id IS NULL OR d.next_attempt_at<=?) AND NOT EXISTS(SELECT 1 FROM penalty_deliveries busy WHERE busy.server_id=c.server_id AND busy.session_id=c.id AND busy.state='pending' AND busy.next_attempt_at>?) ORDER BY c.started_at,c.id,p.created_at,p.id LIMIT ?`), now-sessionFresh.Milliseconds(), now, now, now, limit)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		PendingAction
		attempts int
	}
	found := []candidate{}
	seen := map[string]bool{}
	for rows.Next() {
		var v candidate
		var state string
		p := &v.Penalty
		if err = rows.Scan(&p.ID, &p.ServerID, &p.PlayerID, &p.GUID, &p.Kind, &p.Reason, &p.ExpiresAt, &v.PendingAction.ServerID, &v.Session, &v.attempts, &state); err != nil {
			rows.Close()
			return nil, err
		}
		v.Removed = state == "confirmed"
		// Two bans can cover one connection; a single removal satisfies both.
		if !seen[v.Session] {
			seen[v.Session] = true
			found = append(found, v)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	claimed := make([]PendingAction, 0, len(found))
	for _, v := range found {
		next := now + pendingDelivery.Milliseconds()
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return claimed, err
		}
		if v.attempts == 0 {
			err = s.insertDelivery(ctx, tx, v.Penalty.ID, v.PendingAction.ServerID, v.Session, "pending", "", now, next)
		} else {
			_, err = tx.ExecContext(ctx, s.Bind(`UPDATE penalty_deliveries SET state='pending',detail='',attempts=attempts+1,updated_at=?,next_attempt_at=? WHERE penalty_id=? AND server_id=? AND session_id=?`), now, next, v.Penalty.ID, v.PendingAction.ServerID, v.Session)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			tx.Rollback()
			return claimed, err
		}
		claimed = append(claimed, v.PendingAction)
	}
	return claimed, nil
}

// ClaimMuteReleases finds connected players whose mute ended after it may have
// reached the server. The game remembers mutes itself, so ending one is an action.
func (s *Store) ClaimMuteReleases(ctx context.Context, now int64, limit int) ([]PendingAction, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT DISTINCT d.server_id,p.player_id,p.guid,c.id FROM penalty_deliveries d JOIN player_penalties p ON p.id=d.penalty_id JOIN player_sessions c ON c.server_id=d.server_id AND c.player_id=p.player_id JOIN player_session_sources x ON x.source_id=c.source_id JOIN log_streams l ON l.source_id=c.source_id AND l.server_id=c.server_id WHERE p.kind IN ('mute','tempmute') AND d.state IN ('sent','uncertain') AND d.next_attempt_at<=? AND c.end_reason='' AND x.last_observed_at>=? AND NOT EXISTS(SELECT 1 FROM player_penalties m WHERE m.player_id=p.player_id AND (m.server_id=d.server_id OR m.server_id='') AND m.kind IN ('mute','tempmute') AND m.lifted_at=0 AND (m.expires_at=0 OR m.expires_at>?)) ORDER BY d.server_id,p.player_id,c.id LIMIT ?`), now, now-sessionFresh.Milliseconds(), now, limit)
	if err != nil {
		return nil, err
	}
	found := []PendingAction{}
	seen := map[string]bool{}
	for rows.Next() {
		var v PendingAction
		if err = rows.Scan(&v.ServerID, &v.Penalty.PlayerID, &v.Penalty.GUID, &v.Session); err != nil {
			rows.Close()
			return nil, err
		}
		if key := v.ServerID + v.Penalty.PlayerID; !seen[key] {
			seen[key] = true
			found = append(found, v)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i, v := range found {
		if err = s.FinishMuteRelease(ctx, v, false, now, pendingDelivery); err != nil {
			return found[:i], err
		}
	}
	return found, nil
}

// FinishMuteRelease records an answered unmute, or when to try again.
func (s *Store) FinishMuteRelease(ctx context.Context, v PendingAction, released bool, now int64, retry time.Duration) error {
	set, args := `next_attempt_at=?`, []any{now + retry.Milliseconds()}
	if released {
		set, args = `state='released',detail='The mute ended and the server was told',updated_at=?`, []any{now}
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE penalty_deliveries SET `+set+` WHERE server_id=? AND state IN ('sent','uncertain') AND penalty_id IN (SELECT id FROM player_penalties WHERE player_id=? AND kind IN ('mute','tempmute') AND (lifted_at>0 OR (expires_at>0 AND expires_at<=?)))`), append(args, v.ServerID, v.Penalty.PlayerID, now)...)
	return err
}

// StandingPenalty returns the active ban, mute or flag that covers a player on
// one server, preferring the one that lasts longest.
func (s *Store) StandingPenalty(ctx context.Context, server, player, kind string, now int64) (Penalty, bool, error) {
	kinds := map[string]string{PenaltyBan: "'ban','tempban'", PenaltyMute: "'mute','tempmute'", PenaltyFlag: "'flag'"}[kind]
	if kinds == "" {
		return Penalty{}, false, penaltyError{ErrPenaltyInput, "unsupported penalty kind"}
	}
	var p Penalty
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT p.id,p.server_id,p.player_id,p.guid,p.name,p.kind,p.reason,p.actor_name,p.created_at,p.expires_at FROM player_penalties p WHERE p.player_id=? AND (p.server_id=? OR p.server_id='') AND p.kind IN (`+kinds+`) AND p.lifted_at=0 AND (p.expires_at=0 OR p.expires_at>?) ORDER BY CASE WHEN p.expires_at=0 THEN 0 ELSE 1 END,p.expires_at DESC,p.created_at DESC,p.id LIMIT 1`), player, server, now).Scan(&p.ID, &p.ServerID, &p.PlayerID, &p.GUID, &p.Name, &p.Kind, &p.Reason, &p.ActorName, &p.CreatedAt, &p.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// PenaltyStands is checked immediately before a removal is sent.
func (s *Store) PenaltyStands(ctx context.Context, id string, now int64) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_penalties p WHERE p.id=? AND p.lifted_at=0 AND (p.expires_at=0 OR p.expires_at>?)`), id, now).Scan(&n)
	return n == 1, err
}

// RecoverPenaltyDeliveries runs before any worker starts. Interrupted attempts
// are reported as uncertain, never assumed to have worked and never replayed.
func (s *Store) RecoverPenaltyDeliveries(ctx context.Context) error {
	now := time.Now().UnixMilli()
	_, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE penalty_deliveries SET state='uncertain',detail='HiveOps stopped before the outcome was known',updated_at=?,next_attempt_at=? WHERE state='pending'`), now, now)
	return err
}

// penaltyVisibility applies current grants. An all-server penalty is visible to
// staff only when that player was observed on a server they can view.
func penaltyVisibility(actor string) (string, []any) {
	return `((p.server_id<>'' AND ` + AccessPredicate("p.server_id") + `) OR (p.server_id='' AND (EXISTS (SELECT 1 FROM users penalty_owner WHERE penalty_owner.id=? AND penalty_owner.role='owner') OR EXISTS (SELECT 1 FROM player_observations o WHERE o.player_id=p.player_id AND ` + AccessPredicate("o.server_id") + `))))`, []any{actor, actor, actor}
}

func (s *Store) Penalties(ctx context.Context, actor User, server, player, kind string, active bool, page, size int, now int64) (DirectoryPage[Penalty], error) {
	result, err := directoryPage[Penalty](page, size, 100)
	if err != nil {
		return result, err
	}
	where, args := penaltyVisibility(actor.ID)
	if server != "" {
		where += ` AND (p.server_id=? OR (p.server_id='' AND EXISTS (SELECT 1 FROM player_observations here WHERE here.player_id=p.player_id AND here.server_id=?)))`
		args = append(args, server, server)
	}
	if player != "" {
		where += " AND p.player_id=?"
		args = append(args, player)
	}
	if kind != "" {
		where += " AND p.kind=?"
		args = append(args, kind)
	}
	if active {
		where += " AND " + activePenalty
		args = append(args, now)
	}
	grants, err := s.ServerAccess(ctx, actor.ID)
	if err != nil {
		return result, err
	}
	moderates := make(map[string]bool, len(grants))
	for _, v := range grants {
		moderates[v.ServerID] = v.Moderate
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_penalties p WHERE `+where), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT p.id,p.server_id,COALESCE(g.name,''),p.player_id,p.guid,p.name,p.kind,p.reason,p.automatic,p.actor_name,p.created_at,p.expires_at,p.lifted_at,p.lifted_name,p.lift_reason,(SELECT COUNT(*) FROM player_sessions c JOIN player_session_sources x ON x.source_id=c.source_id JOIN log_streams l ON l.source_id=c.source_id AND l.server_id=c.server_id WHERE c.player_id=p.player_id AND c.server_id=p.server_id AND c.end_reason='' AND x.last_observed_at>=?) FROM player_penalties p LEFT JOIN game_servers g ON g.id=p.server_id WHERE `+where+` ORDER BY p.created_at DESC,p.id DESC LIMIT ? OFFSET ?`), append(append([]any{now - sessionFresh.Milliseconds()}, args...), size, (page-1)*size)...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v Penalty
		var automatic, connected int
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.PlayerID, &v.GUID, &v.Name, &v.Kind, &v.Reason, &automatic, &v.ActorName, &v.CreatedAt, &v.ExpiresAt, &v.LiftedAt, &v.LiftedName, &v.LiftReason, &connected); err != nil {
			rows.Close()
			return result, err
		}
		v.Automatic = automatic == 1
		v.Connected = connected > 0
		v.AllServers = v.ServerID == ""
		if v.AllServers && actor.Role != "owner" {
			// The recorded name may have been used only on a server they cannot view.
			v.Name = v.GUID
		}
		v.Active = v.LiftedAt == 0 && v.Kind != PenaltyWarn && v.Kind != PenaltyKick && (v.ExpiresAt == 0 || v.ExpiresAt > now)
		liftable := v.Active || v.Kind == PenaltyWarn && v.LiftedAt == 0
		if v.AllServers {
			v.CanLift = liftable && security.Allowed(actor.Role, "moderation.global")
		} else {
			v.CanLift = liftable && (actor.Role == "owner" || moderates[v.ServerID] && security.Allowed(actor.Role, PenaltyCapability(v.Kind)))
		}
		v.Delivery.State = "none"
		result.Items = append(result.Items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for i := range result.Items {
		v := &result.Items[i]
		// Delivery of an all-server ban may name activity on a hidden server.
		err = tx.QueryRowContext(ctx, s.Bind(`SELECT d.state,d.detail,d.updated_at FROM penalty_deliveries d WHERE d.penalty_id=? AND `+AccessPredicate("d.server_id")+` ORDER BY d.updated_at DESC,d.server_id,d.session_id LIMIT 1`), v.ID, actor.ID).Scan(&v.Delivery.State, &v.Delivery.Detail, &v.Delivery.UpdatedAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
	}
	result = finishDirectoryPage(result)
	return result, tx.Commit()
}

// LiftPenalty ends an active ban, mute or flag, or withdraws a warning so it no
// longer counts.
func (s *Store) LiftPenalty(ctx context.Context, actor User, id, reason string, now int64) error {
	reason, err := cleanReason(reason)
	if err != nil {
		return err
	}
	where, args := penaltyVisibility(actor.ID)
	var server, player, kind string
	var lifted, expires int64
	if err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT p.server_id,p.player_id,p.kind,p.lifted_at,p.expires_at FROM player_penalties p WHERE p.id=? AND `+where), append([]any{id}, args...)...).Scan(&server, &player, &kind, &lifted, &expires); err != nil {
		return err
	}
	target := server
	if server == "" {
		target = player
		current, err := s.User(ctx, actor.ID)
		if err != nil || !security.Allowed(current.Role, "moderation.global") {
			return ErrAccessDenied
		}
	} else if allowed, err := s.ServerAllowed(ctx, actor.ID, server, PenaltyCapability(kind)); err != nil {
		return err
	} else if !allowed {
		return ErrAccessDenied
	}
	return s.liftPenalty(ctx, PenaltyActor{actor.ID, actor.Username}, id, kind, target, reason, lifted, expires, now)
}

// LiftRankedPenalties ends one player's standing penalties of the given kinds on
// one server. All-server penalties stay a website decision.
func (s *Store) LiftRankedPenalties(ctx context.Context, actor RankedActor, server, player, reason string, now int64, kinds ...string) (int, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return 0, err
	}
	if ok, err := s.Outranks(ctx, actor, server, player); err != nil {
		return 0, err
	} else if !ok {
		return 0, ErrAccessDenied
	}
	type standing struct {
		id, kind string
		expires  int64
	}
	found := []standing{}
	for _, kind := range kinds {
		rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT id,kind,expires_at FROM player_penalties WHERE player_id=? AND server_id=? AND kind=? AND lifted_at=0 AND (expires_at=0 OR expires_at>?) ORDER BY created_at,id LIMIT 100`), player, server, kind, now)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var v standing
			if err = rows.Scan(&v.id, &v.kind, &v.expires); err != nil {
				rows.Close()
				return 0, err
			}
			found = append(found, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, err
		}
	}
	for i, v := range found {
		if err = s.liftPenalty(ctx, actor.penaltyActor(), v.id, v.kind, server, reason, 0, v.expires, now); err != nil {
			return i, err
		}
	}
	return len(found), nil
}

func (s *Store) liftPenalty(ctx context.Context, actor PenaltyActor, id, kind, target, reason string, lifted, expires, now int64) error {
	if kind == PenaltyKick {
		return penaltyError{ErrPenaltyInput, "a kick cannot be lifted"}
	}
	if lifted != 0 || (expires != 0 && expires <= now) {
		return penaltyError{ErrPenaltyConflict, "this penalty has already ended"}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`UPDATE player_penalties SET lifted_at=?,lifted_by=?,lifted_name=?,lift_reason=? WHERE id=? AND lifted_at=0 AND (expires_at=0 OR expires_at>?)`), now, actor.ID, actor.Name, reason, id, now)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return penaltyError{ErrPenaltyConflict, "this penalty has already ended"}
	}
	action := "moderation.un" + strings.TrimPrefix(kind, "temp")
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor.ID, action, target, now/1000); err != nil {
		return err
	}
	return tx.Commit()
}
