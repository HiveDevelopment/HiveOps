package database

import (
	"context"
	"errors"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

// Missing policy rows are private. The upgrade seeds only pre-existing servers.
type Publication struct {
	Published bool `json:"published"`
	Chat      bool `json:"chat"`
	Roster    bool `json:"roster"`
	Profiles  bool `json:"profiles"`
	Join      bool `json:"join"`
}

func (s *Store) migratePublication(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, s.tableDDL(`CREATE TABLE IF NOT EXISTS server_publication(server_id VARCHAR(64) PRIMARY KEY,published INTEGER NOT NULL,chat INTEGER NOT NULL,roster INTEGER NOT NULL,profiles INTEGER NOT NULL,join_link INTEGER NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`)); err != nil {
		return errors.New("publication migration failed")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) SELECT g.id,1,1,1,1,1 FROM game_servers g WHERE NOT EXISTS (SELECT 1 FROM server_publication p WHERE p.server_id=g.id)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 10, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func scanPublication(row rowScanner) (Publication, error) {
	var p Publication
	var published, chat, roster, profiles, join int
	err := row.Scan(&published, &chat, &roster, &profiles, &join)
	p.Published, p.Chat, p.Roster, p.Profiles, p.Join = published == 1, chat == 1, roster == 1, profiles == 1, join == 1
	return p, err
}

func (s *Store) Publication(ctx context.Context, server string) (Publication, error) {
	return scanPublication(s.DB.QueryRowContext(ctx, s.Bind(`SELECT COALESCE(p.published,0),COALESCE(p.chat,0),COALESCE(p.roster,0),COALESCE(p.profiles,0),COALESCE(p.join_link,0) FROM game_servers g LEFT JOIN server_publication p ON p.server_id=g.id WHERE g.id=?`), server))
}

// ReplacePublication commits the policy and identifier-only audit together.
func (s *Store) ReplacePublication(ctx context.Context, actor, server string, p Publication) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT role FROM users WHERE id=?`), actor).Scan(&role); err != nil || role != "owner" {
		return ErrAccessDenied
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`UPDATE game_servers SET name=name WHERE id=?`), server); err != nil {
		return err
	}
	var id string
	if err := tx.QueryRowContext(ctx, s.Bind(`SELECT id FROM game_servers WHERE id=?`), server).Scan(&id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`DELETE FROM server_publication WHERE server_id=?`), server); err != nil {
		return err
	}
	flag := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO server_publication(server_id,published,chat,roster,profiles,join_link) VALUES (?,?,?,?,?,?)`), server, flag(p.Published), flag(p.Chat), flag(p.Roster), flag(p.Profiles), flag(p.Join)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.Bind(`INSERT INTO audit_log(id,actor_id,action,target_id,created_at) VALUES (?,?,?,?,?)`), security.Token(), actor, "server.publication.update", server, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) publicPlayerReady(ctx context.Context) error {
	ready, err := s.PlayerHistoryReady(ctx)
	if err != nil {
		return err
	}
	if !ready {
		return ErrPlayerHistoryPending
	}
	return nil
}

// SQL uses source-scoped facts before names, aggregates, search and limits.
func (s *Store) publicPlayerFacts() string {
	return `WITH visible AS (SELECT o.player_id,o.game,o.guid,o.name,o.observed_at,o.sequence FROM player_observations o JOIN server_publication p ON p.server_id=o.server_id WHERE p.published=1 AND p.profiles=1` + s.withoutBots("o.guid") + `),ranked AS (SELECT v.*,ROW_NUMBER() OVER (PARTITION BY player_id ORDER BY observed_at DESC,sequence DESC) AS current_rank FROM visible v) `
}

const publicPlayerColumns = `player_id,game,MAX(CASE WHEN current_rank=1 THEN CASE WHEN name=guid THEN 'Unnamed player' ELSE name END END),MIN(observed_at),MAX(observed_at),COUNT(*)`

func scanPublicPlayer(row rowScanner) (PublicPlayer, error) {
	var p PublicPlayer
	err := row.Scan(&p.ID, &p.Game, &p.Name, &p.FirstObservedAt, &p.LastObservedAt, &p.Observations)
	return p, err
}
