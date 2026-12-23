package database

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/identity"
)

// ImportedServerPrefix starts the server ID of chat from an IW4MAdmin server that
// is not paired with one here. Real server IDs never hold a colon.
const ImportedServerPrefix = "iw4madmin:"

// migrateImportedChat keeps IW4MAdmin's chat apart from chat HiveOps read itself:
// it has no log line behind it, may lack a server here and is never public.
func (s *Store) migrateImportedChat(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS imported_players(player_id VARCHAR(64) PRIMARY KEY,guid VARCHAR(128) NOT NULL,name VARCHAR(255) NOT NULL,first_at BIGINT NOT NULL,last_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS imported_servers(id VARCHAR(64) PRIMARY KEY,name VARCHAR(255) NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS imported_chat(id VARCHAR(64) PRIMARY KEY,player_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,message TEXT NOT NULL,observed_at BIGINT NOT NULL,position BIGINT NOT NULL,UNIQUE(player_id,observed_at,id),UNIQUE(server_id,observed_at,id),UNIQUE(observed_at,id),FOREIGN KEY(player_id) REFERENCES imported_players(player_id))`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("imported chat migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 20, time.Now().Unix()); err != nil {
		return errors.New("record imported chat migration failed")
	}
	return nil
}

// importedChatVisibility takes two actor arguments. Chat from a server that is
// not here is for owners, and for staff who can view a server the player used.
func importedChatVisibility() string {
	return `(` + AccessPredicate("c.server_id") + ` OR (c.server_id LIKE '` + ImportedServerPrefix + `%' AND EXISTS (SELECT 1 FROM player_observations seen WHERE seen.player_id=c.player_id AND ` + AccessPredicate("seen.server_id") + `)))`
}

// importedProfile is what the import knew of somebody who has not been seen on a
// server here. Without a server no grant applies, so only owners get it.
func (s *Store) importedProfile(ctx context.Context, tx *sql.Tx, actor, id string) (ScopedPlayer, error) {
	var guid, name string
	var first, last int64
	err := tx.QueryRowContext(ctx, s.Bind(`SELECT p.guid,p.name,p.first_at,p.last_at FROM imported_players p WHERE p.player_id=? AND `+AccessPredicate("''")), id, actor).Scan(&guid, &name, &first, &last)
	return newScopedPlayer(id, "iw4x", guid, name, first, last, 0, 0), err
}

const importBatch = 100

func values(row string, n int) string { return strings.TrimSuffix(strings.Repeat(row+",", n), ",") }

func (s *Store) importPlayers(ctx context.Context, tx *sql.Tx, write func(string, ...any) error, players []ImportedPlayer, guids map[string]string) error {
	type row struct {
		name        string
		first, last int64
	}
	known := map[string]row{}
	rows, err := tx.QueryContext(ctx, `SELECT player_id,name,first_at,last_at FROM imported_players`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var v row
		if err = rows.Scan(&id, &v.name, &v.first, &v.last); err != nil {
			return err
		}
		known[id] = v
	}
	if err = rows.Err(); err != nil {
		return err
	}
	fresh := []any{}
	for _, p := range players {
		id, now := identity.ID("iw4x", guids[p.GUID]), row{p.Name, p.FirstAt, p.LastAt}
		old, found := known[id]
		known[id] = now
		switch {
		case !found:
			fresh = append(fresh, id, guids[p.GUID], p.Name, p.FirstAt, p.LastAt)
		case old != now:
			if err = write(`UPDATE imported_players SET name=?,first_at=?,last_at=? WHERE player_id=?`, p.Name, p.FirstAt, p.LastAt, id); err != nil {
				return err
			}
		}
	}
	for list := range slices.Chunk(fresh, 5*importBatch) {
		if err = write(`INSERT INTO imported_players(player_id,guid,name,first_at,last_at) VALUES `+values(`(?,?,?,?,?)`, len(list)/5), list...); err != nil {
			return err
		}
	}
	return nil
}

// sameMessage is how far apart HiveOps and IW4MAdmin may have noted one message
// while both followed the same server.
const sameMessage = int64(time.Minute / time.Millisecond)

func (s *Store) importChat(ctx context.Context, tx *sql.Tx, write func(string, ...any) error, plan ImportPlan, guids map[string]string, report *ImportReport) error {
	servers := map[string]string{}
	rows, err := tx.QueryContext(ctx, `SELECT id,name FROM imported_servers`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			break
		}
		servers[id] = name
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, v := range plan.Servers {
		if v.PairedWith != "" {
			// Chat imported before this server was paired moves to it.
			var n int
			if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM imported_chat WHERE server_id=?`), v.ID).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				report.ChatMoved += n
				if err = write(`UPDATE imported_chat SET server_id=? WHERE server_id=?`, v.PairedWith, v.ID); err != nil {
					return err
				}
			}
			continue
		}
		name, found := servers[v.ID]
		if !found {
			err = write(`INSERT INTO imported_servers(id,name) VALUES (?,?)`, v.ID, v.Name)
		} else if name != v.Name {
			err = write(`UPDATE imported_servers SET name=? WHERE id=?`, v.Name, v.ID)
		}
		if err != nil {
			return err
		}
	}
	if len(plan.Chat) == 0 {
		return nil
	}
	known := map[string]bool{}
	if rows, err = tx.QueryContext(ctx, `SELECT id FROM imported_chat`); err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		known[id] = true
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	// What HiveOps read from the game log itself is not added a second time.
	type said struct{ server, player, message string }
	live := map[said][]int64{}
	if rows, err = tx.QueryContext(ctx, `SELECT server_id,player_id,message,observed_at FROM community_activity WHERE kind='chat'`); err != nil {
		return err
	}
	for rows.Next() {
		var v said
		var at int64
		if err = rows.Scan(&v.server, &v.player, &v.message, &at); err != nil {
			break
		}
		live[v] = append(live[v], at)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	fresh := []any{}
	flush := func() error {
		if len(fresh) == 0 {
			return nil
		}
		err := write(`INSERT INTO imported_chat(id,player_id,server_id,message,observed_at,position) VALUES `+values(`(?,?,?,?,?,?)`, len(fresh)/6), fresh...)
		fresh = fresh[:0]
		return err
	}
	ids := map[string]string{}
	for _, m := range plan.Chat {
		if known[m.ID] {
			report.ChatKnown++
			continue
		}
		player := ids[m.GUID]
		if player == "" {
			player = identity.ID("iw4x", guids[m.GUID])
			ids[m.GUID] = player
		}
		key := said{m.ServerID, player, m.Message}
		if i := slices.IndexFunc(live[key], func(at int64) bool { return at-m.At <= sameMessage && m.At-at <= sameMessage }); i >= 0 {
			live[key] = slices.Delete(live[key], i, i+1)
			report.ChatRead++
			continue
		}
		known[m.ID] = true
		report.Chat++
		if fresh = append(fresh, m.ID, player, m.ServerID, m.Message, m.At, m.Position); len(fresh) >= 6*importBatch {
			if err = flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}
