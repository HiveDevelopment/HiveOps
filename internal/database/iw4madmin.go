package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/config"
	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// ImportActor marks records that came from IW4MAdmin when no player did them.
const ImportActor = "iw4madmin-import"

// ImportedNameEvent is the journal kind of a name IW4MAdmin had recorded. It goes
// through the ordinary pipeline, with IW4MAdmin's own time.
const ImportedNameEvent = identity.ImportedName

type ImportedName struct {
	ServerID, Name string
	At             int64
}
type ImportedPlayer struct {
	GUID, Name string
	Rank       int
	Masked     bool
	Names      []ImportedName
	// First and last time IW4MAdmin knew of the player.
	FirstAt, LastAt int64
}

// ImportedServer is a server IW4MAdmin knew. Its ID starts with
// ImportedServerPrefix; PairedWith is the server here, if there is one.
type ImportedServer struct{ ID, Name, PairedWith string }

// ImportedChat is one message. ServerID is a server here or an ImportedServer.
type ImportedChat struct {
	ID, GUID, ServerID, Message string
	At, Position                int64
}
type ImportedPenalty struct {
	ID, GUID, Name, Kind, Reason     string
	Automatic                        bool
	ActorID, ActorName               string
	CreatedAt, ExpiresAt, LiftedAt   int64
	LiftedBy, LiftedName, LiftReason string
	// Linked marks a ban that IW4MAdmin applies because of another account's. Once
	// ended it is no history of this player, so it is then only used to end an
	// earlier import.
	Linked bool
}
type ImportedNote struct {
	ID, GUID, Note, AuthorID, AuthorName string
	CreatedAt                            int64
}
type ImportPlan struct {
	Players     []ImportedPlayer
	Penalties   []ImportedPenalty
	Notes       []ImportedNote
	Servers     []ImportedServer
	Chat        []ImportedChat
	Stats       []ImportedStats
	StatServers []ImportedStatServer
}

// Standing reports a ban, mute or flag that is in force.
func (p ImportedPenalty) Standing(now int64) bool {
	return p.Kind != PenaltyWarn && p.Kind != PenaltyKick && p.LiftedAt == 0 && (p.ExpiresAt == 0 || p.ExpiresAt > now)
}

// Outlasts prefers no end over an end, then the later end, then the newer record.
func (p ImportedPenalty) Outlasts(other ImportedPenalty) bool {
	if p.ExpiresAt != other.ExpiresAt {
		return p.ExpiresAt == 0 || other.ExpiresAt != 0 && p.ExpiresAt > other.ExpiresAt
	}
	return p.CreatedAt > other.CreatedAt
}

type ImportedRank struct {
	GUID, Name string
	From, To   int
}

// ImportReport says what an import changes. A preview returns the same report
// without having written anything.
type ImportReport struct {
	Players, NewPlayers, Names int
	Penalties                  map[string]int // new records by kind
	PenaltiesKnown, Lifted     int
	KeptLifted                 int // lifted in HiveOps, still standing in IW4MAdmin
	Standing                   []ImportedPenalty
	Ranks                      []ImportedRank
	RanksKept                  []ImportedRank // differs, but HiveOps staff decided
	Notes, NotesKnown          int
	AlreadyCovered             int
	Chat, ChatKnown            int
	ChatRead                   int // HiveOps has these from the game log
	ChatMoved                  int // imported earlier, their server is paired since
	Stats, StatsKnown          int // players on a server
	StatKills                  int64
	StatsTakenOut              []string // servers where HiveOps' own counts were taken out
	StatsLeftOut               []string // servers where it is unclear what both counted
	StatsWaiting               []string // servers where HiveOps has not counted everything it read
}

func (r ImportReport) Changes() bool {
	return r.Names+len(r.Penalties)+r.Lifted+len(r.Ranks)+r.Notes+r.Chat+r.ChatMoved+r.Stats > 0
}

// OpenExisting opens a database this version already prepared. Unlike Open it
// creates and upgrades nothing, so a preview leaves no trace.
func OpenExisting(ctx context.Context, c config.Config) (*Store, error) {
	if c.Provider == "sqlite" {
		if info, err := os.Stat(filepath.Join(c.DataDir, "hiveops.db")); err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("there is no HiveOps database in the configured data directory; start HiveOps once first")
		}
	}
	s, err := connect(ctx, c)
	if err != nil {
		return nil, err
	}
	var version int
	if err = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&version); err != nil || version != CurrentSchemaVersion {
		s.DB.Close()
		return nil, errors.New("the HiveOps database was not prepared by this HiveOps version; start this version once first")
	}
	return s, nil
}

// ImportIW4MAdmin adds a plan in one transaction, or only reports it when apply
// is false. Every record has an ID derived from the source, so running it again
// adds nothing twice. Decisions made in HiveOps since are never undone.
func (s *Store) ImportIW4MAdmin(ctx context.Context, plan ImportPlan, apply bool, now int64) (ImportReport, error) {
	report := ImportReport{Penalties: map[string]int{}}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: !apply})
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	write := func(query string, args ...any) error {
		if !apply {
			return nil
		}
		_, err := tx.ExecContext(ctx, s.Bind(query), args...)
		return err
	}
	if apply {
		// The same lock the log importers take, so no other writer interleaves.
		if err = write(`UPDATE pipeline_counters SET processed=processed WHERE id=1`); err != nil {
			return report, err
		}
	}
	guids := map[string]string{}
	events := map[string][]Event{}
	for _, p := range plan.Players {
		known, found, err := s.knownGUID(ctx, tx, p.GUID)
		if err != nil {
			return report, err
		}
		guids[p.GUID] = known
		report.Players++
		if !found {
			report.NewPlayers++
		}
		queued := map[string]bool{}
		for _, n := range p.Names {
			sum := sha256.Sum256(fmt.Appendf(nil, "iw4madmin name\x00%s\x00%s\x00%d\x00%s", n.ServerID, p.GUID, n.At, n.Name))
			id := hex.EncodeToString(sum[:])
			var exists int
			if queued[id] {
				continue
			}
			queued[id] = true
			if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM events WHERE id=?`), id).Scan(&exists); err != nil {
				return report, err
			}
			if exists > 0 {
				continue
			}
			payload, err := json.Marshal(map[string]any{"fields": map[string]string{"guid": known, "name": n.Name}})
			if err != nil {
				return report, err
			}
			report.Names++
			events[n.ServerID] = append(events[n.ServerID], Event{ID: id, ServerID: n.ServerID, Kind: ImportedNameEvent, Payload: string(payload), IngestedAt: n.At})
		}
	}
	if apply {
		for server, list := range events {
			if err = s.importNames(ctx, tx, server, list); err != nil {
				return report, err
			}
		}
	}
	if err = s.importPlayers(ctx, tx, write, plan.Players, guids); err != nil {
		return report, err
	}
	if err = s.importChat(ctx, tx, write, plan, guids, &report); err != nil {
		return report, err
	}
	if err = s.importStats(ctx, tx, write, plan, guids, &report); err != nil {
		return report, err
	}
	for _, p := range plan.Penalties {
		if err = s.importPenalty(ctx, tx, write, p, guids[p.GUID], now, &report); err != nil {
			return report, err
		}
	}
	if err = s.importRanks(ctx, tx, write, plan.Players, guids, now, &report); err != nil {
		return report, err
	}
	for _, n := range plan.Notes {
		var exists int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_notes WHERE id=?`), n.ID).Scan(&exists); err != nil {
			return report, err
		}
		if exists > 0 {
			report.NotesKnown++
			continue
		}
		report.Notes++
		if err = write(`INSERT INTO player_notes(id,player_id,server_id,note,author_id,author_name,created_at,removed_at,removed_by,removed_name) VALUES (?,?,'',?,?,?,?,0,'','')`, n.ID, identity.ID("iw4x", guids[n.GUID]), n.Note, n.AuthorID, n.AuthorName, n.CreatedAt); err != nil {
			return report, err
		}
	}
	if !apply {
		return report, nil
	}
	if report.Changes() {
		if err = s.auditTx(ctx, tx, "local-console", "import.iw4madmin", ImportActor); err != nil {
			return report, err
		}
	}
	return report, tx.Commit()
}

// knownGUID prefers the spelling HiveOps already saw in a game log. IW4MAdmin
// keeps the ID as a number, which loses any zeros at its start.
func (s *Store) knownGUID(ctx context.Context, tx *sql.Tx, guid string) (string, bool, error) {
	for _, spelling := range []string{guid, strings.TrimLeft(guid, "0")} {
		var n int
		if err := tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM players WHERE id=?`), identity.ID("iw4x", spelling)).Scan(&n); err != nil {
			return "", false, err
		}
		if n > 0 {
			return spelling, true, nil
		}
	}
	return guid, false, nil
}

func (s *Store) importNames(ctx context.Context, tx *sql.Tx, server string, events []Event) error {
	sum := sha256.Sum256([]byte("iw4madmin\x00" + server))
	source := hex.EncodeToString(sum[:])
	var position int64
	err := tx.QueryRowContext(ctx, s.Bind(`SELECT position FROM ingestion_sources WHERE id=?`), source).Scan(&position)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO ingestion_sources(id,server_id,position,anchor) VALUES (?,?,0,'')`), source, server)
	}
	if err != nil {
		return err
	}
	for i := range events {
		position++
		events[i].SourceID, events[i].Position = source, position
	}
	if err = s.insertEvents(ctx, tx, events); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.Bind(`UPDATE ingestion_sources SET position=? WHERE id=?`), position, source)
	return err
}

func (s *Store) importPenalty(ctx context.Context, tx *sql.Tx, write func(string, ...any) error, p ImportedPenalty, guid string, now int64, report *ImportReport) error {
	player := identity.ID("iw4x", guid)
	var lifted, expires int64
	err := tx.QueryRowContext(ctx, s.Bind(`SELECT lifted_at,expires_at FROM player_penalties WHERE id=?`), p.ID).Scan(&lifted, &expires)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		report.PenaltiesKnown++
		stands := lifted == 0 && (expires == 0 || expires > now)
		if !stands || p.Kind == PenaltyWarn || p.Kind == PenaltyKick {
			if p.Standing(now) {
				report.KeptLifted++
			}
			return nil
		}
		if p.Standing(now) {
			return nil
		}
		// It ended in IW4MAdmin after an earlier import.
		if p.LiftedAt == 0 {
			p.LiftedAt, p.LiftedBy, p.LiftedName, p.LiftReason = p.ExpiresAt, ImportActor, "IW4MAdmin", "Ended in IW4MAdmin"
		}
		report.Lifted++
		return write(`UPDATE player_penalties SET lifted_at=?,lifted_by=?,lifted_name=?,lift_reason=? WHERE id=? AND lifted_at=0`, p.LiftedAt, p.LiftedBy, p.LiftedName, p.LiftReason, p.ID)
	}
	stands := p.Standing(now)
	if p.Linked && !stands {
		return nil
	}
	if stands {
		// A HiveOps penalty on every server that lasts as long already does the job.
		permanent := strings.TrimPrefix(p.Kind, "temp")
		until := p.ExpiresAt
		if until == 0 {
			until = 1 << 62
		}
		var n int
		if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM player_penalties WHERE player_id=? AND server_id='' AND kind IN (?,?) AND lifted_at=0 AND (expires_at=0 OR expires_at>=?)`), player, permanent, "temp"+permanent, until).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			stands = false
			report.AlreadyCovered++
			p.LiftedAt, p.LiftedBy, p.LiftedName, p.LiftReason = now, ImportActor, "IW4MAdmin", "Covered by a standing penalty in HiveOps"
		}
	}
	automatic := 0
	if p.Automatic {
		automatic = 1
	}
	report.Penalties[p.Kind]++
	if stands {
		report.Standing = append(report.Standing, p)
	}
	// IW4MAdmin's penalties count on every server, so these do too.
	return write(`INSERT INTO player_penalties(id,server_id,player_id,guid,name,kind,reason,automatic,actor_id,actor_name,created_at,expires_at,lifted_at,lifted_by,lifted_name,lift_reason) VALUES (?,'',?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.ID, player, guid, p.Name, p.Kind, p.Reason, automatic, p.ActorID, p.ActorName, p.CreatedAt, p.ExpiresAt, p.LiftedAt, p.LiftedBy, p.LiftedName, p.LiftReason)
}

func (s *Store) importRanks(ctx context.Context, tx *sql.Tx, write func(string, ...any) error, players []ImportedPlayer, guids map[string]string, now int64, report *ImportReport) error {
	type held struct {
		level int
		by    string
	}
	current := map[string]held{}
	rows, err := tx.QueryContext(ctx, `SELECT player_id,rank_level,updated_by FROM player_ranks WHERE server_id=''`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var v held
		if err = rows.Scan(&id, &v.level, &v.by); err != nil {
			rows.Close()
			return err
		}
		current[id] = v
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, p := range players {
		id := identity.ID("iw4x", guids[p.GUID])
		old, exists := current[id]
		change := ImportedRank{GUID: p.GUID, Name: p.Name, From: old.level, To: p.Rank}
		switch {
		case old.level == p.Rank:
			continue
		case exists && old.by != ImportActor:
			if p.Rank > 0 {
				report.RanksKept = append(report.RanksKept, change)
			}
			continue
		case exists:
			err = write(`UPDATE player_ranks SET rank_level=?,updated_at=? WHERE player_id=? AND server_id=''`, p.Rank, now, id)
		default:
			masked := 0
			if p.Masked {
				masked = 1
			}
			err = write(`INSERT INTO player_ranks(player_id,server_id,rank_level,guid,name,masked,updated_by,updated_name,updated_at) VALUES (?,'',?,?,?,?,?,?,?)`, id, p.Rank, guids[p.GUID], p.Name, masked, ImportActor, "IW4MAdmin", now)
		}
		if err != nil {
			return err
		}
		report.Ranks = append(report.Ranks, change)
	}
	return nil
}
