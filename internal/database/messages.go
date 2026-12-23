package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

var ErrMessageInput = errors.New("invalid message request")

type messageError string

func (e messageError) Error() string { return string(e) }
func (e messageError) Unwrap() error { return ErrMessageInput }

func (s *Store) migrateMessages(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS message_settings(id INTEGER PRIMARY KEY,payload TEXT NOT NULL,updated_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS message_servers(server_id VARCHAR(64) PRIMARY KEY,enabled INTEGER NOT NULL,payload TEXT NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS offline_messages(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,sender_id VARCHAR(64) NOT NULL,sender_name VARCHAR(255) NOT NULL,target_id VARCHAR(64) NOT NULL,target_name VARCHAR(255) NOT NULL,message VARCHAR(1024) NOT NULL,created_at BIGINT NOT NULL,delivered_at BIGINT NOT NULL,UNIQUE(target_id,delivered_at,created_at,id))`,
		`CREATE TABLE IF NOT EXISTS server_alerts(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,kind VARCHAR(16) NOT NULL,detail VARCHAR(255) NOT NULL,created_at BIGINT NOT NULL,resolved_at BIGINT NOT NULL,UNIQUE(server_id,created_at,id),FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS alert_dismissals(alert_id VARCHAR(64) NOT NULL,user_id VARCHAR(64) NOT NULL,PRIMARY KEY(alert_id,user_id),FOREIGN KEY(alert_id) REFERENCES server_alerts(id) ON DELETE CASCADE,FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE)`,
		// As with penalties, server_id is empty for every server.
		`CREATE TABLE IF NOT EXISTS announcements(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,title VARCHAR(256) NOT NULL,content VARCHAR(4096) NOT NULL,active INTEGER NOT NULL,starts_at BIGINT NOT NULL,ends_at BIGINT NOT NULL,author_id VARCHAR(64) NOT NULL,author_name VARCHAR(64) NOT NULL,created_at BIGINT NOT NULL,updated_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS discord_channels(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,name VARCHAR(64) NOT NULL,topics VARCHAR(255) NOT NULL,credential VARCHAR(1024) NOT NULL,created_at BIGINT NOT NULL)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("message migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 15, time.Now().Unix()); err != nil {
		return errors.New("record message migration failed")
	}
	return nil
}

// MessageServer is one server's opt-in and its own timed messages.
type MessageServer struct {
	ServerID string   `json:"server_id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Messages []string `json:"messages"`
}

func (s *Store) MessageSettings(ctx context.Context) (string, []MessageServer, error) {
	var payload string
	err := s.DB.QueryRowContext(ctx, `SELECT payload FROM message_settings WHERE id=1`).Scan(&payload)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id,g.name,COALESCE(m.enabled,0),COALESCE(m.payload,'[]') FROM game_servers g LEFT JOIN message_servers m ON m.server_id=g.id ORDER BY g.created_at,g.id LIMIT 1000`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	servers := []MessageServer{}
	for rows.Next() {
		v, enabled, list := MessageServer{Messages: []string{}}, 0, ""
		if err = rows.Scan(&v.ServerID, &v.Name, &enabled, &list); err != nil {
			return "", nil, err
		}
		if err = json.Unmarshal([]byte(list), &v.Messages); err != nil {
			return "", nil, errors.New("stored server messages are unreadable")
		}
		v.Enabled = enabled == 1
		servers = append(servers, v)
	}
	return payload, servers, rows.Err()
}

func (s *Store) SaveMessageSettings(ctx context.Context, actor, payload string, servers []MessageServer) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"message_settings", "message_servers"} {
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO message_settings(id,payload,updated_at) VALUES (1,?,?)`), payload, time.Now().UnixMilli()); err != nil {
		return err
	}
	for _, v := range servers {
		enabled := 0
		if v.Enabled {
			enabled = 1
		}
		list, err := json.Marshal(append([]string{}, v.Messages...))
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO message_servers(server_id,enabled,payload) VALUES (?,?,?)`), v.ServerID, enabled, string(list)); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "messages.settings", "messages"); err != nil {
		return err
	}
	return tx.Commit()
}

// cleanText accepts one line, or several when lines is set.
func cleanText(text, what string, limit int, lines bool) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > limit || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && !(lines && r == '\n') }) {
		return "", messageError(what)
	}
	return text, nil
}

// Offline messages. The message itself never reaches audit or command records.

const waitingMessages = 10

type OfflineMessage struct {
	ID, SenderName, Message string
	CreatedAt               int64
}

func (s *Store) AddOfflineMessage(ctx context.Context, actor RankedActor, server, target, name, text string, now int64) error {
	text, err := cleanText(text, "Write a message of at most 1024 characters", 1024, false)
	if err != nil {
		return err
	}
	if target == actor.PlayerID {
		return messageError("You cannot leave yourself a message")
	}
	if err = s.holdsRank(ctx, actor, server); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var waiting int
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM offline_messages WHERE target_id=? AND delivered_at=0`), target).Scan(&waiting); err != nil {
		return err
	}
	if waiting >= waitingMessages {
		return messageError("That player already has too many unread messages")
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO offline_messages(id,server_id,sender_id,sender_name,target_id,target_name,message,created_at,delivered_at) VALUES (?,?,?,?,?,?,?,?,0)`), security.Token(), server, actor.PlayerID, clip(actor.Name, 255), target, clip(name, 255), text, now); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor.PlayerID, "message.offline", target); err != nil {
		return err
	}
	return tx.Commit()
}

// OfflineMessages returns what one player has not read yet, oldest first.
func (s *Store) OfflineMessages(ctx context.Context, target string) ([]OfflineMessage, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT id,sender_name,message,created_at FROM offline_messages WHERE target_id=? AND delivered_at=0 ORDER BY created_at,id LIMIT 50`), target)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []OfflineMessage{}
	for rows.Next() {
		var v OfflineMessage
		if err = rows.Scan(&v.ID, &v.SenderName, &v.Message, &v.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) DeliverOfflineMessage(ctx context.Context, id string, now int64) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`UPDATE offline_messages SET delivered_at=? WHERE id=? AND delivered_at=0`), now, id)
	return err
}

// Alerts.

const (
	AlertLost     = "lost"
	AlertRestored = "restored"
	AlertFrozen   = "frozen"
	AlertMoving   = "moving"
)

type ServerAlert struct {
	ID         string `json:"id"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	Kind       string `json:"kind"`
	Detail     string `json:"detail"`
	CreatedAt  int64  `json:"created_at"`
	ResolvedAt int64  `json:"resolved_at"`
}

// StandingAlerts maps a server and kind to the problem that is still open, so a
// restart of HiveOps neither repeats nor forgets it.
func (s *Store) StandingAlerts(ctx context.Context) (map[[2]string]ServerAlert, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,server_id,kind,created_at FROM server_alerts WHERE resolved_at=0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[[2]string]ServerAlert{}
	for rows.Next() {
		var v ServerAlert
		if err = rows.Scan(&v.ID, &v.ServerID, &v.Kind, &v.CreatedAt); err != nil {
			return nil, err
		}
		result[[2]string{v.ServerID, v.Kind}] = v
	}
	return result, rows.Err()
}

func (s *Store) OpenAlert(ctx context.Context, server, kind, detail string, now int64) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO server_alerts(id,server_id,kind,detail,created_at,resolved_at) VALUES (?,?,?,?,?,0)`), security.Token(), server, kind, clip(detail, 255), now)
	return err
}

// ResolveAlert closes a problem and records its good news in one step.
func (s *Store) ResolveAlert(ctx context.Context, v ServerAlert, kind, detail string, now int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, s.Bind(`UPDATE server_alerts SET resolved_at=? WHERE id=? AND resolved_at=0`), now, v.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO server_alerts(id,server_id,kind,detail,created_at,resolved_at) VALUES (?,?,?,?,?,?)`), security.Token(), v.ServerID, kind, clip(detail, 255), now, now); err != nil {
		return err
	}
	return tx.Commit()
}

// PurgeAlerts removes finished alerts only.
func (s *Store) PurgeAlerts(ctx context.Context, before int64) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`DELETE FROM server_alerts WHERE resolved_at<>0 AND created_at<?`), before)
	return err
}

func alertVisibility(actor string) (string, []any) {
	return AccessPredicate("a.server_id") + ` AND NOT EXISTS (SELECT 1 FROM alert_dismissals d WHERE d.alert_id=a.id AND d.user_id=?)`, []any{actor, actor}
}

type AlertList struct {
	Items []ServerAlert `json:"items"`
	Total int64         `json:"total"`
}

// Alerts lists what this account has not dismissed on servers it can view now.
func (s *Store) Alerts(ctx context.Context, actor string) (AlertList, error) {
	result := AlertList{Items: []ServerAlert{}}
	where, args := alertVisibility(actor)
	if err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM server_alerts a WHERE `+where), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT a.id,a.server_id,g.name,a.kind,a.detail,a.created_at,a.resolved_at FROM server_alerts a JOIN game_servers g ON g.id=a.server_id WHERE `+where+` ORDER BY a.created_at DESC,a.id DESC LIMIT 100`), args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var v ServerAlert
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.Kind, &v.Detail, &v.CreatedAt, &v.ResolvedAt); err != nil {
			return result, err
		}
		result.Items = append(result.Items, v)
	}
	return result, rows.Err()
}

// DismissAlerts hides one alert, or all of them when id is empty, for one
// account. Other people keep seeing it.
func (s *Store) DismissAlerts(ctx context.Context, actor, id string) error {
	where, args := alertVisibility(actor)
	args = append([]any{actor}, args...)
	if id != "" {
		where, args = where+` AND a.id=?`, append(args, id)
	}
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO alert_dismissals(alert_id,user_id) SELECT a.id,? FROM server_alerts a WHERE `+where), args...)
	return err
}

// LastActivity is when HiveOps last read a line from a server's log.
func (s *Store) LastActivity(ctx context.Context, server string) (int64, error) {
	var at int64
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COALESCE(MAX(ingested_at),0) FROM events WHERE server_id=?`), server).Scan(&at)
	return at, err
}

// Visits counts earlier connections that ended with the player leaving. A map
// change also ends a recorded connection, so those are not counted.
func (s *Store) Visits(ctx context.Context, server, player string) (int64, error) {
	var n int64
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_sessions WHERE server_id=? AND player_id=? AND end_reason='quit' AND start_kind<>'quit_only'`), server, player).Scan(&n)
	return n, err
}

// KnownPlayers counts the people, not bots, observed on one server.
func (s *Store) KnownPlayers(ctx context.Context, server string) (int64, error) {
	var n int64
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT COUNT(DISTINCT player_id) FROM player_observations WHERE server_id=? AND LOWER(guid) NOT LIKE 'bot%' AND guid<>'0'`), server).Scan(&n)
	return n, err
}

// Announcements.

type Announcement struct {
	ID         string `json:"id"`
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	AllServers bool   `json:"all_servers"`
	Published  bool   `json:"published"` // false while visitors cannot see the server
	Title      string `json:"title"`
	Content    string `json:"content"`
	Active     bool   `json:"active"`
	StartsAt   int64  `json:"starts_at"`
	EndsAt     int64  `json:"ends_at"`
	AuthorName string `json:"author_name"`
	UpdatedAt  int64  `json:"updated_at"`
}

func (s *Store) announcements(ctx context.Context, where string, args ...any) ([]Announcement, error) {
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT a.id,a.server_id,COALESCE(g.name,''),a.title,a.content,a.active,a.starts_at,a.ends_at,a.author_name,a.updated_at,COALESCE(w.published,0) FROM announcements a LEFT JOIN game_servers g ON g.id=a.server_id LEFT JOIN server_publication w ON w.server_id=a.server_id WHERE `+where+` ORDER BY a.created_at DESC,a.id LIMIT 100`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Announcement{}
	for rows.Next() {
		var v Announcement
		var active, published int
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.Title, &v.Content, &active, &v.StartsAt, &v.EndsAt, &v.AuthorName, &v.UpdatedAt, &published); err != nil {
			return nil, err
		}
		v.Active, v.AllServers = active == 1, v.ServerID == ""
		v.Published = v.AllServers || published == 1
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) Announcements(ctx context.Context) ([]Announcement, error) {
	return s.announcements(ctx, "1=1")
}

// PublicAnnouncements never names a server that is not published.
func (s *Store) PublicAnnouncements(ctx context.Context, now int64) ([]Announcement, error) {
	return s.announcements(ctx, `a.active=1 AND (a.starts_at=0 OR a.starts_at<=?) AND (a.ends_at=0 OR a.ends_at>?) AND (a.server_id='' OR EXISTS (SELECT 1 FROM server_publication p WHERE p.server_id=a.server_id AND p.published=1))`, now, now)
}

// SaveAnnouncement creates one when the identifier is empty.
func (s *Store) SaveAnnouncement(ctx context.Context, actor string, v Announcement, now int64) error {
	var err error
	if v.Title, err = cleanText(v.Title, "write a title of at most 256 characters", 256, false); err != nil {
		return err
	}
	if v.Content, err = cleanText(v.Content, "write a text of at most 4096 characters", 4096, true); err != nil {
		return err
	}
	if v.StartsAt < 0 || v.EndsAt < 0 || v.EndsAt != 0 && v.EndsAt <= v.StartsAt {
		return messageError("the end must be after the start")
	}
	tx, user, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if v.ServerID != "" {
		var n int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM game_servers WHERE id=?`), v.ServerID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return messageError("that server no longer exists")
		}
	}
	active, action := 0, "announcement.update"
	if v.Active {
		active = 1
	}
	if v.ID == "" {
		var n int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM announcements`).Scan(&n); err != nil {
			return err
		}
		if n >= 100 {
			return messageError("delete an old announcement first")
		}
		v.ID, action = security.Token(), "announcement.create"
		_, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO announcements(id,server_id,title,content,active,starts_at,ends_at,author_id,author_name,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`), v.ID, v.ServerID, v.Title, v.Content, active, v.StartsAt, v.EndsAt, user.ID, user.Username, now, now)
	} else {
		var n int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM announcements WHERE id=?`), v.ID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		_, err = tx.ExecContext(ctx, s.Bind(`UPDATE announcements SET server_id=?,title=?,content=?,active=?,starts_at=?,ends_at=?,updated_at=? WHERE id=?`), v.ServerID, v.Title, v.Content, active, v.StartsAt, v.EndsAt, now, v.ID)
	}
	if err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor, action, v.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteAnnouncement(ctx context.Context, actor, id string) error {
	return s.ownerDelete(ctx, actor, `DELETE FROM announcements WHERE id=?`, id, "announcement.delete")
}

func (s *Store) ownerDelete(ctx context.Context, actor, query, id, action string) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.Bind(query), id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return sql.ErrNoRows
	}
	if err = s.auditTx(ctx, tx, actor, action, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Discord channels. A webhook address lets anybody post, so it is stored sealed
// and has no JSON form.

const (
	TopicServers   = "servers"
	TopicReports   = "reports"
	TopicPenalties = "penalties"
)

type DiscordChannel struct {
	ID         string   `json:"id"`
	ServerID   string   `json:"server_id"`
	ServerName string   `json:"server_name"`
	AllServers bool     `json:"all_servers"`
	Name       string   `json:"name"`
	Topics     []string `json:"topics"`
	Credential string   `json:"-"`
}

func (s *Store) DiscordChannels(ctx context.Context) ([]DiscordChannel, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id,c.server_id,COALESCE(g.name,''),c.name,c.topics,c.credential FROM discord_channels c LEFT JOIN game_servers g ON g.id=c.server_id ORDER BY c.created_at,c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []DiscordChannel{}
	for rows.Next() {
		var v DiscordChannel
		var topics string
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.Name, &topics, &v.Credential); err != nil {
			return nil, err
		}
		v.Topics, v.AllServers = strings.Split(topics, ","), v.ServerID == ""
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *Store) AddDiscordChannel(ctx context.Context, actor string, v DiscordChannel, now int64) error {
	var err error
	if v.Name, err = cleanText(v.Name, "give the channel a name of at most 64 characters", 64, false); err != nil {
		return err
	}
	slices.Sort(v.Topics)
	v.Topics = slices.Compact(v.Topics)
	if len(v.Topics) == 0 || slices.ContainsFunc(v.Topics, func(t string) bool { return t != TopicServers && t != TopicReports && t != TopicPenalties }) {
		return messageError("choose what to send")
	}
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n, known int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM discord_channels`).Scan(&n); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM game_servers WHERE id=?`), v.ServerID).Scan(&known); err != nil {
		return err
	}
	switch {
	case n >= 20:
		return messageError("use at most 20 Discord channels")
	case v.ServerID != "" && known == 0:
		return messageError("that server no longer exists")
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO discord_channels(id,server_id,name,topics,credential,created_at) VALUES (?,?,?,?,?,?)`), v.ID, v.ServerID, v.Name, strings.Join(v.Topics, ","), v.Credential, now); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor, "discord.channel.add", v.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteDiscordChannel(ctx context.Context, actor, id string) error {
	return s.ownerDelete(ctx, actor, `DELETE FROM discord_channels WHERE id=?`, id, "discord.channel.delete")
}

// The staff board shows who matters right now on servers the account can view.

type BoardPlayer struct {
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	PlayerID   string `json:"player_id"`
	Name       string `json:"name"`
	RankName   string `json:"rank_name,omitempty"`
	Hidden     bool   `json:"hidden,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Since      int64  `json:"since"`
}
type StaffBoard struct {
	Staff   []BoardPlayer `json:"staff"`
	Flagged []BoardPlayer `json:"flagged"`
}

const livePlayers = ` FROM player_sessions p JOIN log_streams l ON l.source_id=p.source_id AND l.server_id=p.server_id JOIN game_servers g ON g.id=p.server_id `

// Staff who hide themselves in game stay hidden from accounts that cannot
// moderate that server. Flags show under the same rules as the penalty list.
func (s *Store) StaffBoard(ctx context.Context, actor User, now int64) (StaffBoard, error) {
	result := StaffBoard{Staff: []BoardPlayer{}, Flagged: []BoardPlayer{}}
	rows, err := s.DB.QueryContext(ctx, s.Bind(`SELECT p.server_id,MAX(g.name),p.player_id,MAX(p.name),MIN(p.started_at),MAX(r.rank_level),MAX(r.masked)`+livePlayers+`JOIN player_ranks r ON r.player_id=p.player_id AND (r.server_id='' OR r.server_id=p.server_id) WHERE p.end_reason='' AND r.rank_level>=? AND `+AccessPredicate("p.server_id")+` GROUP BY p.server_id,p.player_id HAVING MAX(r.masked)=0 OR `+moderatorPredicate("p.server_id", kickRoles)+` ORDER BY 2,6 DESC,4 LIMIT 200`), RankTrusted, actor.ID, actor.ID)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v BoardPlayer
		var rank, masked int
		if err = rows.Scan(&v.ServerID, &v.ServerName, &v.PlayerID, &v.Name, &v.Since, &rank, &masked); err != nil {
			rows.Close()
			return result, err
		}
		v.RankName, v.Hidden = RankNames[rank], masked == 1
		result.Staff = append(result.Staff, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	visible, more := penaltyVisibility(actor.ID)
	args := append([]any{actor.ID, now}, more...)
	rows, err = s.DB.QueryContext(ctx, s.Bind(`SELECT c.server_id,c.server_name,c.player_id,c.name,p.reason,p.created_at FROM (SELECT p.server_id,g.name AS server_name,p.player_id,p.name`+livePlayers+`WHERE p.end_reason='' AND `+AccessPredicate("p.server_id")+`) c JOIN player_penalties p ON p.player_id=c.player_id AND (p.server_id='' OR p.server_id=c.server_id) WHERE p.kind='flag' AND p.lifted_at=0 AND (p.expires_at=0 OR p.expires_at>?) AND `+visible+` ORDER BY c.server_name,p.created_at DESC,p.id LIMIT 200`), args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	seen := map[[2]string]bool{}
	for rows.Next() {
		var v BoardPlayer
		if err = rows.Scan(&v.ServerID, &v.ServerName, &v.PlayerID, &v.Name, &v.Reason, &v.Since); err != nil {
			return result, err
		}
		if key := [2]string{v.ServerID, v.PlayerID}; !seen[key] {
			seen[key] = true
			result.Flagged = append(result.Flagged, v)
		}
	}
	return result, rows.Err()
}
