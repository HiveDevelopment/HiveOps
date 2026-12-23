package database

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

func (s *Store) migrateProtection(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS protection_settings(id INTEGER PRIMARY KEY,payload TEXT NOT NULL,updated_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS protection_servers(server_id VARCHAR(64) PRIMARY KEY,enabled INTEGER NOT NULL,reserved_slots INTEGER NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS player_notes(id VARCHAR(64) PRIMARY KEY,player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,note VARCHAR(500) NOT NULL,author_id VARCHAR(64) NOT NULL,author_name VARCHAR(64) NOT NULL,created_at BIGINT NOT NULL,removed_at BIGINT NOT NULL,removed_by VARCHAR(64) NOT NULL,removed_name VARCHAR(64) NOT NULL,UNIQUE(player_id,created_at,id))`,
		`CREATE TABLE IF NOT EXISTS player_addresses(player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,address VARCHAR(45) NOT NULL,first_seen_at BIGINT NOT NULL,last_seen_at BIGINT NOT NULL,PRIMARY KEY(player_id,server_id,address),UNIQUE(address,player_id,server_id))`,
		// As with penalties, server_id is empty for every server.
		`CREATE TABLE IF NOT EXISTS address_bans(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,network VARCHAR(49) NOT NULL,reason VARCHAR(255) NOT NULL,actor_id VARCHAR(64) NOT NULL,actor_name VARCHAR(64) NOT NULL,created_at BIGINT NOT NULL,lifted_at BIGINT NOT NULL,lifted_by VARCHAR(64) NOT NULL,lifted_name VARCHAR(64) NOT NULL,UNIQUE(server_id,created_at,id))`,
		`CREATE TABLE IF NOT EXISTS player_exemptions(player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,kind VARCHAR(16) NOT NULL,name VARCHAR(255) NOT NULL,actor_id VARCHAR(64) NOT NULL,actor_name VARCHAR(64) NOT NULL,created_at BIGINT NOT NULL,PRIMARY KEY(player_id,server_id,kind))`,
		// Other identities that were caught using a banned player's address.
		`CREATE TABLE IF NOT EXISTS penalty_links(penalty_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,created_at BIGINT NOT NULL,PRIMARY KEY(penalty_id,player_id),FOREIGN KEY(penalty_id) REFERENCES player_penalties(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS protection_events(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,name VARCHAR(255) NOT NULL,rule_name VARCHAR(32) NOT NULL,detail VARCHAR(255) NOT NULL,state VARCHAR(16) NOT NULL,created_at BIGINT NOT NULL,UNIQUE(server_id,created_at,id))`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("protection migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 14, time.Now().Unix()); err != nil {
		return errors.New("record protection migration failed")
	}
	return nil
}

// ProtectionServer is one server's opt-in. Nothing is read or enforced without it.
type ProtectionServer struct {
	ServerID      string `json:"server_id"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	ReservedSlots int    `json:"reserved_slots"`
}

func (s *Store) ProtectionSettings(ctx context.Context) (string, []ProtectionServer, error) {
	var payload string
	err := s.DB.QueryRowContext(ctx, `SELECT payload FROM protection_settings WHERE id=1`).Scan(&payload)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id,g.name,COALESCE(p.enabled,0),COALESCE(p.reserved_slots,0) FROM game_servers g LEFT JOIN protection_servers p ON p.server_id=g.id ORDER BY g.created_at,g.id LIMIT 1000`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	servers := []ProtectionServer{}
	for rows.Next() {
		var v ProtectionServer
		var enabled int
		if err = rows.Scan(&v.ServerID, &v.Name, &enabled, &v.ReservedSlots); err != nil {
			return "", nil, err
		}
		v.Enabled = enabled == 1
		servers = append(servers, v)
	}
	return payload, servers, rows.Err()
}

func (s *Store) SaveProtectionSettings(ctx context.Context, actor, payload string, servers []ProtectionServer) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"protection_settings", "protection_servers"} {
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO protection_settings(id,payload,updated_at) VALUES (1,?,?)`), payload, time.Now().UnixMilli()); err != nil {
		return err
	}
	for _, v := range servers {
		enabled := 0
		if v.Enabled {
			enabled = 1
		}
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO protection_servers(server_id,enabled,reserved_slots) VALUES (?,?,?)`), v.ServerID, enabled, v.ReservedSlots); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "protection.settings", "protection"); err != nil {
		return err
	}
	return tx.Commit()
}

// moderatorPredicate is AccessPredicate for staff who may also moderate the
// server. roles is fixed SQL text and it takes one actor argument.
func moderatorPredicate(column, roles string) string {
	return `EXISTS (SELECT 1 FROM users mod_user WHERE mod_user.id=? AND (mod_user.role='owner' OR (mod_user.role IN (` + roles + `) AND EXISTS (SELECT 1 FROM server_access mod_access JOIN server_moderators mod_grant ON mod_grant.user_id=mod_access.user_id AND mod_grant.server_id=mod_access.server_id WHERE mod_access.user_id=mod_user.id AND mod_access.server_id=` + column + `))))`
}

const (
	kickRoles = `'moderator','admin'` // roles holding moderation.kick
	banRoles  = `'admin'`             // roles holding moderation.ban, besides owners
)

// mayModerate authorises a website change on one server, or on all of them.
func (s *Store) mayModerate(ctx context.Context, actor User, server, capability string) error {
	if server == "" {
		current, err := s.User(ctx, actor.ID)
		if err != nil || !security.Allowed(current.Role, "moderation.global") {
			return ErrAccessDenied
		}
		return nil
	}
	allowed, err := s.ServerAllowed(ctx, actor.ID, server, capability)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrAccessDenied
	}
	return nil
}

func (s *Store) holdsRank(ctx context.Context, actor RankedActor, server string) error {
	held, err := s.PlayerRank(ctx, server, actor.PlayerID)
	if err != nil {
		return err
	}
	if server == "" || held.Level < actor.Required {
		return ErrAccessDenied
	}
	return nil
}

func scopeTarget(server, other string) string {
	if server == "" {
		return other
	}
	return server
}

// nameIn is the latest name a player used within one scope.
func (s *Store) nameIn(ctx context.Context, tx *sql.Tx, server, player string) (name string, err error) {
	where, args := "", []any{player}
	if server != "" {
		where, args = " AND server_id=?", append(args, server)
	}
	err = tx.QueryRowContext(ctx, s.Bind(`SELECT name FROM player_observations WHERE player_id=?`+where+` ORDER BY observed_at DESC,sequence DESC LIMIT 1`), args...).Scan(&name)
	return name, err
}

// Notes.

type PlayerNote struct {
	ID         string `json:"id"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	Note       string `json:"note"`
	AuthorName string `json:"author_name"`
	CreatedAt  int64  `json:"created_at"`
}

const maxNotes = 100

// noteVisibility takes two actor arguments. A note without a server came from
// IW4MAdmin and is for owners and staff who moderate a server where the player
// was seen.
func noteVisibility() string {
	return `(` + moderatorPredicate("n.server_id", kickRoles) + ` OR (n.server_id='' AND EXISTS (SELECT 1 FROM player_observations seen WHERE seen.player_id=n.player_id AND ` + moderatorPredicate("seen.server_id", kickRoles) + `)))`
}

// PlayerNotes lists notes from servers the reader moderates, never from others.
func (s *Store) PlayerNotes(ctx context.Context, actor User, player string) ([]PlayerNote, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT n.id,n.server_id,COALESCE(g.name,''),n.note,n.author_name,n.created_at FROM player_notes n LEFT JOIN game_servers g ON g.id=n.server_id WHERE n.player_id=? AND n.removed_at=0 AND `+noteVisibility()+` ORDER BY n.created_at DESC,n.id DESC LIMIT 1000`), player, actor.ID, actor.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []PlayerNote{}
	for rows.Next() {
		var v PlayerNote
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.Note, &v.AuthorName, &v.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) AddNote(ctx context.Context, actor User, server, player, note string, now int64) error {
	if server == "" {
		return penaltyError{ErrPenaltyInput, "choose the server this note belongs to"}
	}
	if err := s.mayModerate(ctx, actor, server, "moderation.kick"); err != nil {
		return err
	}
	return s.addNote(ctx, PenaltyActor{actor.ID, actor.Username}, server, player, note, now)
}

func (s *Store) AddRankedNote(ctx context.Context, actor RankedActor, server, player, note string, now int64) error {
	if err := s.holdsRank(ctx, actor, server); err != nil {
		return err
	}
	return s.addNote(ctx, actor.penaltyActor(), server, player, note, now)
}

func (s *Store) addNote(ctx context.Context, actor PenaltyActor, server, player, note string, now int64) error {
	note = strings.TrimSpace(strings.ReplaceAll(note, "\r\n", "\n"))
	if note == "" || !utf8.ValidString(note) || utf8.RuneCountInString(note) > 500 || strings.ContainsFunc(note, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) {
		return penaltyError{ErrPenaltyInput, "write a note of 1-500 characters"}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = s.nameIn(ctx, tx, server, player); err != nil {
		return err
	}
	var n int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_notes WHERE player_id=? AND server_id=? AND removed_at=0`), player, server).Scan(&n); err != nil {
		return err
	}
	if n >= maxNotes {
		return penaltyError{ErrPenaltyConflict, "this player already has 100 notes here; remove some first"}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO player_notes(id,player_id,server_id,note,author_id,author_name,created_at,removed_at,removed_by,removed_name) VALUES (?,?,?,?,?,?,?,0,'','')`), security.Token(), player, server, note, actor.ID, actor.Name, now); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor.ID, "players.note.add", server); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveNote hides a note. The row stays, with who removed it.
func (s *Store) RemoveNote(ctx context.Context, actor User, id string, now int64) error {
	var server, player string
	if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT n.server_id,n.player_id FROM player_notes n WHERE n.id=? AND n.removed_at=0 AND `+noteVisibility()), id, actor.ID, actor.ID).Scan(&server, &player); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_notes SET removed_at=?,removed_by=?,removed_name=? WHERE id=? AND removed_at=0`), now, actor.ID, actor.Username, id); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor.ID, "players.note.remove", scopeTarget(server, player)); err != nil {
		return err
	}
	return tx.Commit()
}

// Addresses.

// Connection is one open connection known from the server's log.
type Connection struct {
	SessionID, PlayerID, GUID, Name string
	StartedAt                       int64
}

// OpenConnections maps lower-case GUIDs to the newest open connection.
func (s *Store) OpenConnections(ctx context.Context, server string) (map[string]Connection, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.id,p.player_id,p.guid,p.name,p.started_at FROM player_sessions p JOIN log_streams l ON l.source_id=p.source_id AND l.server_id=p.server_id WHERE p.server_id=? AND p.end_reason='' ORDER BY p.started_at DESC,p.id LIMIT 256`), server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]Connection{}
	for rows.Next() {
		var v Connection
		if err = rows.Scan(&v.SessionID, &v.PlayerID, &v.GUID, &v.Name, &v.StartedAt); err != nil {
			return nil, err
		}
		if key := strings.ToLower(v.GUID); result[key].PlayerID == "" {
			result[key] = v
		}
	}
	return result, rows.Err()
}

// RecordAddresses stores the current address of each given player.
func (s *Store) RecordAddresses(ctx context.Context, server string, seen map[string]netip.Addr, now int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for player, address := range seen {
		var n int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_addresses WHERE player_id=? AND server_id=? AND address=?`), player, server, address.String()).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			_, err = tx.ExecContext(ctx, s.Bind(`UPDATE player_addresses SET last_seen_at=? WHERE player_id=? AND server_id=? AND address=?`), now, player, server, address.String())
		} else {
			_, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO player_addresses(player_id,server_id,address,first_seen_at,last_seen_at) VALUES (?,?,?,?,?)`), player, server, address.String(), now, now)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PurgeAddresses enforces the owner's retention limit.
func (s *Store) PurgeAddresses(ctx context.Context, before int64) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`DELETE FROM player_addresses WHERE last_seen_at<?`), before)
	return err
}

type PlayerAddress struct {
	Address     string `json:"address"`
	Country     string `json:"country"`
	ServerID    string `json:"server_id"`
	ServerName  string `json:"server_name"`
	FirstSeenAt int64  `json:"first_seen_at"`
	LastSeenAt  int64  `json:"last_seen_at"`
}
type RelatedPlayer struct {
	PlayerID   string `json:"player_id"`
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	ServerName string `json:"server_name"`
	LastSeenAt int64  `json:"last_seen_at"`
}
type LinkedBan struct {
	PenaltyID  string `json:"penalty_id"`
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	Reason     string `json:"reason"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	CreatedAt  int64  `json:"created_at"`
}
type PlayerConnections struct {
	Addresses  []PlayerAddress `json:"addresses"`
	Related    []RelatedPlayer `json:"related"`
	Bans       []LinkedBan     `json:"linked_bans"`
	Exemptions []Exemption     `json:"exemptions"`
}

// PlayerConnections is limited to servers where the reader may ban. Both sides of
// a shared address must have been seen on such servers.
func (s *Store) PlayerConnections(ctx context.Context, actor User, player string, now int64) (PlayerConnections, error) {
	v := PlayerConnections{Addresses: []PlayerAddress{}, Related: []RelatedPlayer{}, Bans: []LinkedBan{}, Exemptions: []Exemption{}}
	current, err := s.User(ctx, actor.ID)
	if err != nil || !security.Allowed(current.Role, "moderation.ban") || !s.Allowed(current.Role, "players.addresses") {
		return v, ErrAccessDenied
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT a.address,a.server_id,COALESCE(g.name,''),a.first_seen_at,a.last_seen_at FROM player_addresses a LEFT JOIN game_servers g ON g.id=a.server_id WHERE a.player_id=? AND `+moderatorPredicate("a.server_id", banRoles)+` ORDER BY a.last_seen_at DESC,a.address,a.server_id LIMIT 100`), player, actor.ID)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var a PlayerAddress
		if err = rows.Scan(&a.Address, &a.ServerID, &a.ServerName, &a.FirstSeenAt, &a.LastSeenAt); err != nil {
			rows.Close()
			return v, err
		}
		v.Addresses = append(v.Addresses, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return v, err
	}
	rows, err = s.DB.QueryContext(ctx, s.Bind(`SELECT b.player_id,(SELECT o.guid FROM player_observations o WHERE o.player_id=b.player_id AND o.server_id=b.server_id ORDER BY o.observed_at DESC,o.sequence DESC LIMIT 1),(SELECT o.name FROM player_observations o WHERE o.player_id=b.player_id AND o.server_id=b.server_id ORDER BY o.observed_at DESC,o.sequence DESC LIMIT 1),COALESCE(g.name,''),b.last_seen_at FROM player_addresses b LEFT JOIN game_servers g ON g.id=b.server_id WHERE b.player_id<>? AND `+moderatorPredicate("b.server_id", banRoles)+` AND EXISTS(SELECT 1 FROM player_addresses a WHERE a.player_id=? AND a.address=b.address AND `+moderatorPredicate("a.server_id", banRoles)+`) ORDER BY b.last_seen_at DESC,b.player_id,b.server_id LIMIT 200`), player, actor.ID, player, actor.ID)
	if err != nil {
		return v, err
	}
	seen := map[string]bool{}
	for rows.Next() {
		var r RelatedPlayer
		var guid, name sql.NullString
		if err = rows.Scan(&r.PlayerID, &guid, &name, &r.ServerName, &r.LastSeenAt); err != nil {
			rows.Close()
			return v, err
		}
		if r.GUID, r.Name = guid.String, name.String; !seen[r.PlayerID] && len(v.Related) < 50 {
			seen[r.PlayerID] = true
			v.Related = append(v.Related, r)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return v, err
	}
	visible, args := penaltyVisibility(actor.ID)
	rows, err = s.DB.QueryContext(ctx, s.Bind(`SELECT p.id,p.player_id,CASE WHEN p.server_id='' THEN p.guid ELSE p.name END,p.reason,p.server_id,COALESCE(g.name,''),l.created_at FROM penalty_links l JOIN player_penalties p ON p.id=l.penalty_id LEFT JOIN game_servers g ON g.id=p.server_id WHERE l.player_id=? AND `+activeBan+` AND `+visible+` ORDER BY l.created_at DESC,p.id LIMIT 50`), append([]any{player, now}, args...)...)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var b LinkedBan
		if err = rows.Scan(&b.PenaltyID, &b.PlayerID, &b.Name, &b.Reason, &b.ServerID, &b.ServerName, &b.CreatedAt); err != nil {
			rows.Close()
			return v, err
		}
		v.Bans = append(v.Bans, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return v, err
	}
	v.Exemptions, err = s.exemptions(ctx, actor, ` AND e.player_id=?`, player)
	return v, err
}

// EvadedBan finds a standing ban of somebody else that this player shares an
// address with, or was linked to before. An empty address checks only links.
func (s *Store) EvadedBan(ctx context.Context, server, player, address string, since, now int64) (Penalty, bool, error) {
	var p Penalty
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT p.id,p.server_id,p.player_id,p.guid,p.name,p.kind,p.reason,p.created_at,p.expires_at FROM player_penalties p WHERE (p.server_id=? OR p.server_id='') AND p.player_id<>? AND `+activeBan+` AND (EXISTS(SELECT 1 FROM penalty_links l WHERE l.penalty_id=p.id AND l.player_id=?) OR EXISTS(SELECT 1 FROM player_addresses a WHERE a.address=? AND a.last_seen_at>=? AND (a.player_id=p.player_id OR EXISTS(SELECT 1 FROM penalty_links k WHERE k.penalty_id=p.id AND k.player_id=a.player_id)))) ORDER BY CASE WHEN p.expires_at=0 THEN 0 ELSE 1 END,p.expires_at DESC,p.created_at,p.id LIMIT 1`), server, player, now, player, address, since).Scan(&p.ID, &p.ServerID, &p.PlayerID, &p.GUID, &p.Name, &p.Kind, &p.Reason, &p.CreatedAt, &p.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// LinkToBan makes a caught identity stay covered after its address changes.
func (s *Store) LinkToBan(ctx context.Context, penalty, player string, now int64) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM penalty_links WHERE penalty_id=? AND player_id=?`), penalty, player).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO penalty_links(penalty_id,player_id,created_at) VALUES (?,?,?)`), penalty, player, now)
	return err
}

// Exemptions.

const (
	ExemptLink  = "link"  // never treated as another banned player
	ExemptVPN   = "vpn"   // may join through a VPN
	ExemptCheat = "cheat" // never checked by cheat detection
)

type Exemption struct {
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	AllServers bool   `json:"all_servers"`
	ActorName  string `json:"actor_name"`
	CreatedAt  int64  `json:"created_at"`
	CanChange  bool   `json:"can_change"`
}

func (s *Store) Exempt(ctx context.Context, server, player, kind string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_exemptions WHERE player_id=? AND kind=? AND (server_id=? OR server_id='')`), player, kind, server).Scan(&n)
	return n > 0, err
}

// Exemptions lists those on servers where the reader may ban. All-server ones
// name only the player's identity to anybody but an owner.
func (s *Store) Exemptions(ctx context.Context, actor User) ([]Exemption, error) {
	return s.exemptions(ctx, actor, "")
}

func (s *Store) exemptions(ctx context.Context, actor User, where string, more ...any) ([]Exemption, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT e.player_id,e.name,e.kind,e.server_id,COALESCE(g.name,''),e.actor_name,e.created_at FROM player_exemptions e LEFT JOIN game_servers g ON g.id=e.server_id WHERE ((e.server_id<>'' AND `+moderatorPredicate("e.server_id", banRoles)+`) OR (e.server_id='' AND EXISTS(SELECT 1 FROM player_observations o WHERE o.player_id=e.player_id AND `+moderatorPredicate("o.server_id", banRoles)+`)))`+where+` ORDER BY e.created_at DESC,e.player_id,e.server_id,e.kind LIMIT 500`), append([]any{actor.ID, actor.ID}, more...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Exemption{}
	for rows.Next() {
		var v Exemption
		if err = rows.Scan(&v.PlayerID, &v.Name, &v.Kind, &v.ServerID, &v.ServerName, &v.ActorName, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.AllServers = v.ServerID == ""
		v.CanChange = !v.AllServers || actor.Role == "owner"
		if v.AllServers && actor.Role != "owner" {
			v.Name = "Player " + v.PlayerID[:min(len(v.PlayerID), 12)]
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

// SetExemption adds or removes one. Exempting from links also ends the links that
// were already made, so a wrongly linked player can join again at once.
func (s *Store) SetExemption(ctx context.Context, actor User, server, player, kind string, exempt bool, now int64) error {
	if err := s.mayModerate(ctx, actor, server, "moderation.ban"); err != nil {
		return err
	}
	return s.setExemption(ctx, PenaltyActor{actor.ID, actor.Username}, server, player, kind, exempt, now)
}

func (s *Store) SetRankedExemption(ctx context.Context, actor RankedActor, server, player, kind string, exempt bool, now int64) error {
	if err := s.holdsRank(ctx, actor, server); err != nil {
		return err
	}
	return s.setExemption(ctx, actor.penaltyActor(), server, player, kind, exempt, now)
}

func (s *Store) setExemption(ctx context.Context, actor PenaltyActor, server, player, kind string, exempt bool, now int64) error {
	if kind != ExemptLink && kind != ExemptVPN && kind != ExemptCheat {
		return penaltyError{ErrPenaltyInput, "choose link, vpn or cheat"}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	name, err := s.nameIn(ctx, tx, server, player)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM player_exemptions WHERE player_id=? AND server_id=? AND kind=?`), player, server, kind); err != nil {
		return err
	}
	action := "protection." + kind + ".disallow"
	if exempt {
		action = "protection." + kind + ".allow"
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO player_exemptions(player_id,server_id,kind,name,actor_id,actor_name,created_at) VALUES (?,?,?,?,?,?,?)`), player, server, kind, name, actor.ID, actor.Name, now); err != nil {
			return err
		}
		if kind == ExemptLink {
			where, args := "", []any{player}
			if server != "" {
				where, args = ` AND penalty_id IN (SELECT id FROM player_penalties WHERE server_id=?)`, append(args, server)
			}
			if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM penalty_links WHERE player_id=?`+where), args...); err != nil {
				return err
			}
		}
	}
	if err = s.auditTx(ctx, tx, actor.ID, action, scopeTarget(server, player)); err != nil {
		return err
	}
	return tx.Commit()
}

// Address range bans.

type AddressBan struct {
	ID         string `json:"id"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	AllServers bool   `json:"all_servers"`
	Network    string `json:"network"`
	Reason     string `json:"reason"`
	ActorName  string `json:"actor_name"`
	CreatedAt  int64  `json:"created_at"`
	CanLift    bool   `json:"can_lift"`
}

// ParseNetwork accepts one IPv4 address or range. Host bits are cleared, so what
// is stored is exactly what is blocked. The widest range is a /8.
func ParseNetwork(text string) (netip.Prefix, error) {
	text = strings.TrimSpace(text)
	if !strings.Contains(text, "/") {
		text += "/32"
	}
	v, err := netip.ParsePrefix(text)
	if err != nil || !v.Addr().Is4() || v.Addr().IsUnspecified() || v.Bits() < 8 {
		return v, penaltyError{ErrPenaltyInput, "write an IPv4 address or a range such as 203.0.113.0/24, no wider than /8"}
	}
	return v.Masked(), nil
}

func (s *Store) AddAddressBan(ctx context.Context, actor User, server, network, reason string, now int64) error {
	if err := s.mayModerate(ctx, actor, server, "moderation.ban"); err != nil {
		return err
	}
	return s.addAddressBan(ctx, PenaltyActor{actor.ID, actor.Username}, server, network, reason, now)
}

func (s *Store) AddRankedAddressBan(ctx context.Context, actor RankedActor, server, network, reason string, now int64) error {
	if err := s.holdsRank(ctx, actor, server); err != nil {
		return err
	}
	return s.addAddressBan(ctx, actor.penaltyActor(), server, network, reason, now)
}

func (s *Store) addAddressBan(ctx context.Context, actor PenaltyActor, server, network, reason string, now int64) error {
	v, err := ParseNetwork(network)
	if err != nil {
		return err
	}
	if reason, err = cleanReason(reason); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var same, all int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM address_bans WHERE server_id=? AND network=? AND lifted_at=0`), server, v.String()).Scan(&same); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM address_bans WHERE lifted_at=0`).Scan(&all); err != nil {
		return err
	}
	switch {
	case same > 0:
		return penaltyError{ErrPenaltyConflict, "this range is already banned here"}
	case all >= 5000:
		return penaltyError{ErrPenaltyConflict, "there are already 5,000 banned ranges; lift some first"}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO address_bans(id,server_id,network,reason,actor_id,actor_name,created_at,lifted_at,lifted_by,lifted_name) VALUES (?,?,?,?,?,?,?,0,'','')`), security.Token(), server, v.String(), reason, actor.ID, actor.Name, now); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor.ID, "protection.range.ban", scopeTarget(server, "all-servers")); err != nil {
		return err
	}
	return tx.Commit()
}

// StandingAddressBans is what enforcement uses for one server.
func (s *Store) StandingAddressBans(ctx context.Context, server string) ([]AddressBan, error) {
	return s.addressBans(ctx, `(b.server_id=? OR b.server_id='')`, server)
}

// AddressBans lists bans on servers where the reader may ban. Those covering all
// servers apply to each of them, so they are shown as well.
func (s *Store) AddressBans(ctx context.Context, actor User) ([]AddressBan, error) {
	current, err := s.User(ctx, actor.ID)
	if err != nil || !security.Allowed(current.Role, "moderation.ban") {
		return nil, ErrAccessDenied
	}
	result, err := s.addressBans(ctx, `((b.server_id='' AND (EXISTS(SELECT 1 FROM users range_owner WHERE range_owner.id=? AND range_owner.role='owner') OR EXISTS(SELECT 1 FROM server_moderators m WHERE m.user_id=?))) OR (b.server_id<>'' AND `+moderatorPredicate("b.server_id", banRoles)+`))`, actor.ID, actor.ID, actor.ID)
	for i := range result {
		result[i].CanLift = !result[i].AllServers || current.Role == "owner"
	}
	return result, err
}

func (s *Store) addressBans(ctx context.Context, where string, args ...any) ([]AddressBan, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT b.id,b.server_id,COALESCE(g.name,''),b.network,b.reason,b.actor_name,b.created_at FROM address_bans b LEFT JOIN game_servers g ON g.id=b.server_id WHERE b.lifted_at=0 AND `+where+` ORDER BY b.created_at DESC,b.id LIMIT 5000`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []AddressBan{}
	for rows.Next() {
		var v AddressBan
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.Network, &v.Reason, &v.ActorName, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.AllServers = v.ServerID == ""
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) AddressBanStands(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM address_bans WHERE id=? AND lifted_at=0`), id).Scan(&n)
	return n == 1, err
}

func (s *Store) LiftAddressBan(ctx context.Context, actor User, id string, now int64) error {
	var server string
	if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT server_id FROM address_bans WHERE id=? AND lifted_at=0`), id).Scan(&server); err != nil {
		return err
	}
	if err := s.mayModerate(ctx, actor, server, "moderation.ban"); err != nil {
		return err
	}
	_, err := s.liftAddressBans(ctx, PenaltyActor{actor.ID, actor.Username}, server, `id=?`, id, now)
	return err
}

func (s *Store) LiftRankedAddressBan(ctx context.Context, actor RankedActor, server, network string, now int64) (bool, error) {
	if err := s.holdsRank(ctx, actor, server); err != nil {
		return false, err
	}
	v, err := ParseNetwork(network)
	if err != nil {
		return false, err
	}
	n, err := s.liftAddressBans(ctx, actor.penaltyActor(), server, `network=?`, v.String(), now)
	return n > 0, err
}

func (s *Store) liftAddressBans(ctx context.Context, actor PenaltyActor, server, where, value string, now int64) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(`UPDATE address_bans SET lifted_at=?,lifted_by=?,lifted_name=? WHERE server_id=? AND lifted_at=0 AND `+where), now, actor.ID, actor.Name, server, value)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return 0, err
	}
	if err = s.auditTx(ctx, tx, actor.ID, "protection.range.lift", scopeTarget(server, "all-servers")); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// ProtectionEvent records one automatic decision. Detail never holds an address.
type ProtectionEvent struct {
	ID         string `json:"id"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	Rule       string `json:"rule"`
	Detail     string `json:"detail"`
	State      string `json:"state"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) AddProtectionEvent(ctx context.Context, v ProtectionEvent) (string, error) {
	id := security.Token()
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO protection_events(id,server_id,player_id,name,rule_name,detail,state,created_at) VALUES (?,?,?,?,?,?,?,?)`), id, v.ServerID, v.PlayerID, clip(v.Name, 255), v.Rule, clip(v.Detail, 255), v.State, v.CreatedAt)
	return id, err
}

func (s *Store) FinishProtectionEvent(ctx context.Context, id, state string) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE protection_events SET state=? WHERE id=? AND state='pending'`), state, id)
	return err
}

// RecoverProtectionEvents never assumes that an interrupted removal worked.
func (s *Store) RecoverProtectionEvents(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE protection_events SET state='uncertain' WHERE state='pending'`)
	return err
}

func (s *Store) ProtectionEvents(ctx context.Context, actor User, server string, page, size int) (DirectoryPage[ProtectionEvent], error) {
	result, err := directoryPage[ProtectionEvent](page, size, 100)
	if err != nil {
		return result, err
	}
	where, args := moderatorPredicate("p.server_id", kickRoles), []any{actor.ID}
	if server != "" {
		where += ` AND p.server_id=?`
		args = append(args, server)
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM protection_events p WHERE `+where), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT p.id,p.server_id,COALESCE(g.name,''),p.player_id,p.name,p.rule_name,p.detail,p.state,p.created_at FROM protection_events p LEFT JOIN game_servers g ON g.id=p.server_id WHERE `+where+` ORDER BY p.created_at DESC,p.id DESC LIMIT ? OFFSET ?`), append(args, size, (page-1)*size)...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v ProtectionEvent
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.PlayerID, &v.Name, &v.Rule, &v.Detail, &v.State, &v.CreatedAt); err != nil {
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
