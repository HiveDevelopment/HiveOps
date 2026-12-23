package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

var likeText = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// rankVisibility limits player_ranks r to rows an account may see: ranks held
// everywhere or on a server it can view, and hidden staff only where it could
// moderate. It takes two actor arguments.
func rankVisibility() string {
	return `r.rank_level>=2 AND (r.server_id='' OR ` + AccessPredicate("r.server_id") + `) AND (r.masked=0 OR ` + moderatorPredicate("r.server_id", kickRoles) + `)`
}

// PlayerFilter narrows the player directory. Text matches names and identities.
type PlayerFilter struct {
	ServerID, Text, Address, Tag, Game string
	Rank                               int // 0 for any
	From, To                           int64
}

// SearchPlayers applies current server grants before names, filters and totals.
func (s *Store) SearchPlayers(ctx context.Context, actor User, f PlayerFilter, page, size int) (DirectoryPage[ScopedPlayer], error) {
	result, err := directoryPage[ScopedPlayer](page, size, 100)
	if err != nil {
		return result, err
	}
	if actor.ID == "" {
		return result, ErrAccessDenied
	}
	ready, err := s.PlayerHistoryReady(ctx)
	if err != nil {
		return result, err
	}
	if !ready {
		return result, ErrPlayerHistoryPending
	}
	query, args := s.playerVisibility(actor.ID, f.ServerID, "")
	where := []string{"1=1"}
	if f.Game != "" {
		where, args = append(where, `game=?`), append(args, f.Game)
	}
	if f.Tag != "" {
		where, args = append(where, `player_id IN (SELECT t.player_id FROM player_tags t WHERE t.tag_id=?)`), append(args, f.Tag)
	}
	if f.Rank > 0 {
		where, args = append(where, `player_id IN (SELECT r.player_id FROM player_ranks r WHERE `+rankVisibility()+` GROUP BY r.player_id HAVING MAX(r.rank_level)=?)`), append(args, actor.ID, actor.ID, f.Rank)
	}
	if f.Address != "" {
		current, err := s.User(ctx, actor.ID)
		if err != nil || !security.Allowed(current.Role, "moderation.ban") || !s.Allowed(current.Role, "players.addresses") {
			return result, ErrAccessDenied
		}
		where, args = append(where, `player_id IN (SELECT a.player_id FROM player_addresses a WHERE a.address LIKE ? ESCAPE '!' AND `+moderatorPredicate("a.server_id", banRoles)+`)`), append(args, likeText.Replace(strings.ToLower(f.Address))+"%", actor.ID)
	}
	text := "%" + likeText.Replace(strings.ToLower(f.Text)) + "%"
	having := `(LOWER(guid) LIKE ? ESCAPE '!' OR MAX(CASE WHEN LOWER(name) LIKE ? ESCAPE '!' THEN 1 ELSE 0 END)=1)`
	args = append(args, text, text)
	if f.From > 0 || f.To > 0 {
		to := f.To
		if to == 0 {
			to = 1 << 62
		}
		having += ` AND MAX(CASE WHEN observed_at>=? AND observed_at<=? THEN 1 ELSE 0 END)=1`
		args = append(args, f.From, to)
	}
	query += `,filtered AS (SELECT player_id,game,guid,MAX(CASE WHEN current_rank=1 THEN name END) AS current_name,MIN(observed_at) AS first_at,MAX(observed_at) AS last_at,COUNT(*) AS observation_count,COUNT(DISTINCT server_id) AS server_total FROM ranked WHERE ` + strings.Join(where, " AND ") + ` GROUP BY player_id,game,guid HAVING ` + having + `),selected AS (SELECT * FROM filtered ORDER BY last_at DESC,player_id DESC LIMIT ? OFFSET ?) SELECT selected.player_id,selected.game,selected.guid,selected.current_name,selected.first_at,selected.last_at,selected.observation_count,selected.server_total,totals.n FROM (SELECT COUNT(*) AS n FROM filtered) totals LEFT JOIN selected ON 1=1 ORDER BY selected.last_at DESC,selected.player_id DESC`
	rows, err := s.DB.QueryContext(ctx, s.Bind(query), append(args, size, (page-1)*size)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, game, guid, name sql.NullString
		var first, last, count, servers sql.NullInt64
		if err = rows.Scan(&id, &game, &guid, &name, &first, &last, &count, &servers, &result.Total); err != nil {
			return result, err
		}
		if id.Valid {
			result.Items = append(result.Items, newScopedPlayer(id.String, game.String, guid.String, name.String, first.Int64, last.Int64, count.Int64, servers.Int64))
		}
	}
	return finishDirectoryPage(result), rows.Err()
}

// ChatMessage is one public chat line a log contained. ObservedAt is when HiveOps
// read it: game logs hold no date. An imported one comes from IW4MAdmin with its
// own time; it may be team chat, and has no server ID when that server is not here.
type ChatMessage struct {
	ID         string `json:"id"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	Message    string `json:"message"`
	ObservedAt int64  `json:"observed_at"`
	Imported   bool   `json:"imported,omitempty"`
}

type ChatFilter struct {
	ServerID, PlayerID, Text string
	From, To                 int64
}

// Both parts give the same columns, for the latest or next messages of each.
const (
	readChat     = `SELECT c.id,c.server_id,g.name AS server_name,c.player_id,c.name,c.message,c.observed_at,0 AS imported,e.position FROM community_activity c JOIN game_servers g ON g.id=c.server_id JOIN events e ON e.id=c.id WHERE c.kind='chat' AND `
	importedChat = `SELECT c.id,COALESCE(g.id,'') AS server_id,COALESCE(g.name,h.name,'') AS server_name,c.player_id,p.name,c.message,c.observed_at,1 AS imported,c.position FROM imported_chat c JOIN imported_players p ON p.player_id=c.player_id LEFT JOIN game_servers g ON g.id=c.server_id LEFT JOIN imported_servers h ON h.id=c.server_id WHERE `
)

// chatRows merges the chat HiveOps read with imported chat. Each part is limited
// by itself first, so neither is sorted as a whole.
func (s *Store) chatRows(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, actor, where string, args []any, descending bool, limit, offset int) ([]ChatMessage, error) {
	order := ` ORDER BY %sobserved_at,%sposition,%sid`
	if descending {
		order = ` ORDER BY %sobserved_at DESC,%sposition DESC,%sid`
	}
	by := func(alias string) string { return strings.ReplaceAll(order, "%s", alias) }
	inner := strings.Replace(by("c."), "c.position", "e.position", 1) + ` LIMIT ?`
	all := append(append([]any{actor}, args...), limit+offset)
	all = append(append(append(all, actor, actor), args...), limit+offset, limit, offset)
	rows, err := q.QueryContext(ctx, s.Bind(`SELECT m.id,m.server_id,m.server_name,m.player_id,m.name,m.message,m.observed_at,m.imported FROM (SELECT * FROM (`+readChat+AccessPredicate("c.server_id")+strings.ReplaceAll(where, "%position", "e.position")+inner+`) a UNION ALL SELECT * FROM (`+importedChat+importedChatVisibility()+strings.ReplaceAll(where, "%position", "c.position")+by("c.")+` LIMIT ?) b) m`+by("m.")+` LIMIT ? OFFSET ?`), all...)
	if err != nil {
		return nil, err
	}
	return scanChat(rows)
}

func scanChat(rows *sql.Rows) ([]ChatMessage, error) {
	defer rows.Close()
	result := []ChatMessage{}
	for rows.Next() {
		var v ChatMessage
		var imported int
		if err := rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.PlayerID, &v.Name, &v.Message, &v.ObservedAt, &imported); err != nil {
			return nil, err
		}
		v.Imported = imported == 1
		result = append(result, v)
	}
	return result, rows.Err()
}

// SearchChat finds messages holding every given word. Typed commands were never
// stored as chat, so private command text cannot turn up here.
func (s *Store) SearchChat(ctx context.Context, actor string, f ChatFilter, page, size int) (DirectoryPage[ChatMessage], error) {
	result, err := directoryPage[ChatMessage](page, size, 100)
	if err != nil {
		return result, err
	}
	where, args := "", []any{}
	if f.ServerID != "" {
		where, args = where+` AND c.server_id=?`, append(args, f.ServerID)
	}
	if f.PlayerID != "" {
		where, args = where+` AND c.player_id=?`, append(args, f.PlayerID)
	}
	for _, word := range strings.Fields(strings.ToLower(f.Text)) {
		where, args = where+` AND LOWER(c.message) LIKE ? ESCAPE '!'`, append(args, "%"+likeText.Replace(word)+"%")
	}
	if f.From > 0 {
		where, args = where+` AND c.observed_at>=?`, append(args, f.From)
	}
	if f.To > 0 {
		where, args = where+` AND c.observed_at<=?`, append(args, f.To)
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var imported int64
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM community_activity c WHERE c.kind='chat' AND `+AccessPredicate("c.server_id")+where), append([]any{actor}, args...)...).Scan(&result.Total); err != nil {
		return result, err
	}
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM imported_chat c WHERE `+importedChatVisibility()+where), append([]any{actor, actor}, args...)...).Scan(&imported); err != nil {
		return result, err
	}
	result.Total += imported
	if result.Items, err = s.chatRows(ctx, tx, actor, where, args, true, size, (page-1)*size); err != nil {
		return result, err
	}
	return finishDirectoryPage(result), tx.Commit()
}

// ChatContext is what was said on one server around a moment.
type ChatContext struct {
	ServerID   string        `json:"server_id"`
	ServerName string        `json:"server_name"`
	At         int64         `json:"at"`
	MessageID  string        `json:"message_id,omitempty"`
	Messages   []ChatMessage `json:"messages"`
}

const contextSize = 20

// ChatAroundMessage shows the messages before and after one chat message.
func (s *Store) ChatAroundMessage(ctx context.Context, actor, id string) (ChatContext, error) {
	v := ChatContext{MessageID: id}
	var position int64
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT c.server_id,g.name,c.observed_at,e.position FROM community_activity c JOIN game_servers g ON g.id=c.server_id JOIN events e ON e.id=c.id WHERE c.id=? AND c.kind='chat' AND `+AccessPredicate("c.server_id")), id, actor).Scan(&v.ServerID, &v.ServerName, &v.At, &position)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT c.server_id,COALESCE(g.name,h.name,''),c.observed_at,c.position FROM imported_chat c LEFT JOIN game_servers g ON g.id=c.server_id LEFT JOIN imported_servers h ON h.id=c.server_id WHERE c.id=? AND `+importedChatVisibility()), id, actor, actor).Scan(&v.ServerID, &v.ServerName, &v.At, &position)
	}
	if err != nil {
		return v, err
	}
	return s.chatAround(ctx, actor, v, position)
}

// ChatAroundPenalty uses the penalty's server. A penalty on all servers uses the
// last visible server the player was recorded on before it.
func (s *Store) ChatAroundPenalty(ctx context.Context, actor, id string) (ChatContext, error) {
	var v ChatContext
	var player string
	visible, args := penaltyVisibility(actor)
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT p.server_id,p.player_id,p.created_at FROM player_penalties p WHERE p.id=? AND `+visible), append([]any{id}, args...)...).Scan(&v.ServerID, &player, &v.At)
	if err == nil && v.ServerID == "" {
		err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT o.server_id FROM player_observations o WHERE o.player_id=? AND o.observed_at<=? AND `+AccessPredicate("o.server_id")+` ORDER BY o.observed_at DESC,o.sequence DESC LIMIT 1`), player, v.At, actor).Scan(&v.ServerID)
	}
	if err == nil {
		err = s.DB.QueryRowContext(ctx, s.Bind(`SELECT name FROM game_servers WHERE id=?`), v.ServerID).Scan(&v.ServerName)
	}
	if err != nil {
		return v, err
	}
	return s.chatAround(ctx, actor, v, 1<<62)
}

func (s *Store) chatAround(ctx context.Context, actor string, v ChatContext, position int64) (ChatContext, error) {
	args := []any{v.ServerID, v.At, v.At, position}
	before, err := s.chatRows(ctx, s.DB, actor, ` AND c.server_id=? AND (c.observed_at<? OR c.observed_at=? AND %position<=?)`, args, true, contextSize+1, 0)
	if err != nil {
		return v, err
	}
	after, err := s.chatRows(ctx, s.DB, actor, ` AND c.server_id=? AND (c.observed_at>? OR c.observed_at=? AND %position>?)`, args, false, contextSize, 0)
	if err != nil {
		return v, err
	}
	if strings.HasPrefix(v.ServerID, ImportedServerPrefix) {
		v.ServerID = ""
	}
	v.Messages = []ChatMessage{}
	for i := len(before) - 1; i >= 0; i-- {
		v.Messages = append(v.Messages, before[i])
	}
	v.Messages = append(v.Messages, after...)
	return v, nil
}

// StaffMember is a player with an in-game rank.
type StaffMember struct {
	PlayerID   string   `json:"player_id,omitempty"`
	Name       string   `json:"name"`
	RankName   string   `json:"rank_name"`
	Servers    []string `json:"servers"`
	AllServers bool     `json:"all_servers"`
	Hidden     bool     `json:"hidden,omitempty"`
	LastSeenAt int64    `json:"last_seen_at,omitempty"`
}

const latestName = `(SELECT o.name FROM player_observations o WHERE o.player_id=r.player_id AND %s ORDER BY o.observed_at DESC,o.sequence DESC LIMIT 1)`

// StaffList shows ranks on servers the account can view, named as seen there.
func (s *Store) StaffList(ctx context.Context, actor User) ([]StaffMember, error) {
	seen := AccessPredicate("o.server_id")
	fallback := "''"
	if actor.Role == "owner" {
		fallback = "r.name"
	}
	return s.staffList(ctx, `SELECT r.player_id,COALESCE(`+strings.Replace(latestName, "%s", seen, 1)+`,`+fallback+`),r.rank_level,r.masked,r.server_id,COALESCE(g.name,''),COALESCE((SELECT MAX(o.observed_at) FROM player_observations o WHERE o.player_id=r.player_id AND `+seen+`),0) FROM player_ranks r LEFT JOIN game_servers g ON g.id=r.server_id WHERE `+rankVisibility()+` ORDER BY r.rank_level DESC,r.player_id,r.server_id LIMIT 1000`, actor.ID, actor.ID, actor.ID, actor.ID)
}

// PublicStaff leaves out hidden staff and everybody not seen on a published
// server. It holds no identities and does not say when somebody was last seen.
func (s *Store) PublicStaff(ctx context.Context) ([]StaffMember, error) {
	seen := `EXISTS (SELECT 1 FROM server_publication v WHERE v.server_id=o.server_id AND v.published=1)`
	list, err := s.staffList(ctx, `SELECT r.player_id,COALESCE(`+strings.Replace(latestName, "%s", seen, 1)+`,''),r.rank_level,0,r.server_id,COALESCE(g.name,''),0 FROM player_ranks r LEFT JOIN game_servers g ON g.id=r.server_id WHERE r.rank_level>=2 AND NOT EXISTS (SELECT 1 FROM player_ranks h WHERE h.player_id=r.player_id AND h.masked=1) AND (r.server_id='' OR EXISTS (SELECT 1 FROM server_publication v WHERE v.server_id=r.server_id AND v.published=1)) ORDER BY r.rank_level DESC,r.player_id,r.server_id LIMIT 1000`)
	for i := range list {
		list[i].PlayerID = ""
	}
	return list, err
}

func (s *Store) staffList(ctx context.Context, query string, args ...any) ([]StaffMember, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result, at := []StaffMember{}, map[string]int{}
	for rows.Next() {
		var v StaffMember
		var rank, masked int
		var server, name string
		if err = rows.Scan(&v.PlayerID, &v.Name, &rank, &masked, &server, &name, &v.LastSeenAt); err != nil {
			return nil, err
		}
		if v.Name == "" {
			continue // never seen where the reader may look
		}
		i, ok := at[v.PlayerID]
		if !ok {
			// Rows come highest rank first, so the first one names the rank.
			i, v.RankName, v.Servers = len(result), RankNames[rank], []string{}
			at[v.PlayerID] = i
			result = append(result, v)
		}
		result[i].Hidden = result[i].Hidden || masked == 1
		if server == "" {
			result[i].AllServers = true
		} else {
			result[i].Servers = append(result[i].Servers, name)
		}
	}
	return result, rows.Err()
}

// PlayerRankName is the highest rank an account may see, or an empty text.
func (s *Store) PlayerRankName(ctx context.Context, actor, player string) (string, error) {
	var rank int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COALESCE(MAX(r.rank_level),0) FROM player_ranks r WHERE r.player_id=? AND `+rankVisibility()), player, actor, actor).Scan(&rank)
	if err != nil || rank == 0 {
		return "", err
	}
	return RankNames[rank], nil
}

type AuditRecord struct {
	ID         string `json:"id"`
	ActorID    string `json:"actor_id"`
	ActorName  string `json:"actor_name"`
	Action     string `json:"action"`
	TargetID   string `json:"target_id"`
	TargetName string `json:"target_name"`
	CreatedAt  int64  `json:"created_at"`
}

// AuditFilter dates are Unix seconds, like the records.
type AuditFilter struct {
	Actor, Action, Target string
	From, To              int64
}

// SearchAudit shows owners everything. Others see only records about servers
// they can view, and RCON records only where they may read RCON.
func (s *Store) SearchAudit(ctx context.Context, actor User, f AuditFilter, page, size int) (DirectoryPage[AuditRecord], error) {
	result, err := directoryPage[AuditRecord](page, size, 100)
	if err != nil {
		return result, err
	}
	current, err := s.User(ctx, actor.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !s.Allowed(current.Role, "audit.read") {
		return result, ErrAccessDenied
	}
	if err != nil {
		return result, err
	}
	owner := current.Role == "owner"
	where, args := "1=1", []any{}
	// An in-game actor is named as seen on the server the record is about. Only an
	// owner, who can view every server, also gets names kept elsewhere.
	ranked, target := "''", "COALESCE(g.name,'')"
	if owner {
		ranked = "COALESCE((SELECT MAX(r.name) FROM player_ranks r WHERE r.player_id=a.actor_id),'')"
		target = "COALESCE(g.name,(SELECT x.username FROM users x WHERE x.id=a.target_id),(SELECT o.name FROM player_observations o WHERE o.player_id=a.target_id ORDER BY o.observed_at DESC,o.sequence DESC LIMIT 1),'')"
	} else {
		where = "(((a.action LIKE 'server.%' OR a.action LIKE 'moderation.%' OR a.action LIKE 'chat.%') AND " + AccessPredicate("a.target_id") + ") OR (a.action LIKE 'rcon.%' AND EXISTS (SELECT 1 FROM users audit_user JOIN server_access audit_access ON audit_access.user_id=audit_user.id WHERE audit_user.id=? AND audit_user.role='admin' AND audit_access.server_id=a.target_id AND audit_access.rcon_read=1)))"
		args = append(args, actor.ID, actor.ID)
	}
	names := `CASE WHEN a.actor_id='local-console' THEN 'Local console' WHEN a.actor_id='` + SystemActor + `' THEN 'HiveOps' ELSE COALESCE(u.username,'') END`
	seen := `(SELECT o.name FROM player_observations o WHERE o.player_id=a.actor_id AND o.server_id=a.target_id ORDER BY o.observed_at DESC,o.sequence DESC LIMIT 1)`
	if f.Actor != "" {
		like := "%" + likeText.Replace(strings.ToLower(f.Actor)) + "%"
		where += ` AND (LOWER(` + names + `) LIKE ? ESCAPE '!' OR LOWER(COALESCE(` + seen + `,'')) LIKE ? ESCAPE '!' OR LOWER(` + ranked + `) LIKE ? ESCAPE '!')`
		args = append(args, like, like, like)
	}
	if f.Action != "" {
		where, args = where+` AND a.action LIKE ? ESCAPE '!'`, append(args, likeText.Replace(f.Action)+"%")
	}
	if f.Target != "" {
		where += ` AND (a.target_id=? OR LOWER(` + target + `) LIKE ? ESCAPE '!')`
		args = append(args, f.Target, "%"+likeText.Replace(strings.ToLower(f.Target))+"%")
	}
	if f.From > 0 {
		where, args = where+` AND a.created_at>=?`, append(args, f.From)
	}
	if f.To > 0 {
		where, args = where+` AND a.created_at<=?`, append(args, f.To)
	}
	from := ` FROM audit_log a LEFT JOIN users u ON u.id=a.actor_id LEFT JOIN game_servers g ON g.id=a.target_id WHERE ` + where
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*)`+from), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT a.id,a.actor_id,`+names+`,COALESCE(`+seen+`,''),`+ranked+`,a.action,a.target_id,`+target+`,a.created_at`+from+` ORDER BY a.created_at DESC,a.id DESC LIMIT ? OFFSET ?`), append(args, size, (page-1)*size)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var v AuditRecord
		var seen, held string
		if err = rows.Scan(&v.ID, &v.ActorID, &v.ActorName, &seen, &held, &v.Action, &v.TargetID, &v.TargetName, &v.CreatedAt); err != nil {
			return result, err
		}
		if v.ActorName == "" {
			if seen == "" {
				seen = held
			}
			switch {
			case seen != "":
				v.ActorName = seen + " (in game)"
			case len(v.ActorID) == 64 && strings.Trim(v.ActorID, "0123456789abcdef") == "":
				v.ActorName = "a player in game"
			default:
				v.ActorName = "removed user"
			}
		}
		result.Items = append(result.Items, v)
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	rows.Close()
	return finishDirectoryPage(result), tx.Commit()
}
