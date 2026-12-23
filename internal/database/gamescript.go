package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/HiveSoftware/HiveOps/internal/security"
)

func (s *Store) migrateScript(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS script_settings(id INTEGER PRIMARY KEY,payload TEXT NOT NULL,updated_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS script_servers(server_id VARCHAR(64) PRIMARY KEY,enabled INTEGER NOT NULL,detection INTEGER NOT NULL,FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
		// evidence is a short JSON list of the last hits behind the result.
		`CREATE TABLE IF NOT EXISTS cheat_detections(id VARCHAR(64) PRIMARY KEY,server_id VARCHAR(64) NOT NULL,player_id VARCHAR(64) NOT NULL,name VARCHAR(255) NOT NULL,check_name VARCHAR(16) NOT NULL,verdict VARCHAR(16) NOT NULL,measured DOUBLE PRECISION NOT NULL,hits INTEGER NOT NULL,location VARCHAR(32) NOT NULL,evidence TEXT NOT NULL,state VARCHAR(16) NOT NULL,created_at BIGINT NOT NULL,UNIQUE(server_id,created_at,id),UNIQUE(player_id,created_at,id))`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("game script migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 17, time.Now().Unix()); err != nil {
		return errors.New("record game script migration failed")
	}
	return nil
}

// ScriptServer is one server's opt-in to the game script.
type ScriptServer struct {
	ServerID  string `json:"server_id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Detection bool   `json:"detection"`
}

func (s *Store) ScriptSettings(ctx context.Context) (string, []ScriptServer, error) {
	var payload string
	err := s.DB.QueryRowContext(ctx, `SELECT payload FROM script_settings WHERE id=1`).Scan(&payload)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id,g.name,COALESCE(p.enabled,0),COALESCE(p.detection,0) FROM game_servers g LEFT JOIN script_servers p ON p.server_id=g.id ORDER BY g.created_at,g.id LIMIT 1000`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	servers := []ScriptServer{}
	for rows.Next() {
		var v ScriptServer
		var enabled, detection int
		if err = rows.Scan(&v.ServerID, &v.Name, &enabled, &detection); err != nil {
			return "", nil, err
		}
		v.Enabled, v.Detection = enabled == 1, detection == 1
		servers = append(servers, v)
	}
	return payload, servers, rows.Err()
}

func (s *Store) SaveScriptSettings(ctx context.Context, actor, payload string, servers []ScriptServer) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"script_settings", "script_servers"} {
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO script_settings(id,payload,updated_at) VALUES (1,?,?)`), payload, time.Now().UnixMilli()); err != nil {
		return err
	}
	number := map[bool]int{true: 1}
	for _, v := range servers {
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO script_servers(server_id,enabled,detection) VALUES (?,?,?)`), v.ServerID, number[v.Enabled], number[v.Detection]); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "script.settings", "script"); err != nil {
		return err
	}
	return tx.Commit()
}

// Detection is one result of the cheat checks and what HiveOps did about it.
type Detection struct {
	ID         string          `json:"id"`
	ServerID   string          `json:"server_id"`
	ServerName string          `json:"server_name"`
	PlayerID   string          `json:"player_id"`
	Name       string          `json:"name"`
	Check      string          `json:"check"`
	Verdict    string          `json:"verdict"`
	Value      float64         `json:"value"`
	Hits       int             `json:"hits"`
	Location   string          `json:"location"`
	Evidence   json.RawMessage `json:"evidence"`
	State      string          `json:"state"`
	CreatedAt  int64           `json:"created_at"`
}

func (s *Store) AddDetection(ctx context.Context, v Detection) error {
	_, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO cheat_detections(id,server_id,player_id,name,check_name,verdict,measured,hits,location,evidence,state,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`), security.Token(), v.ServerID, v.PlayerID, clip(v.Name, 255), v.Check, v.Verdict, v.Value, v.Hits, clip(v.Location, 32), string(v.Evidence), v.State, v.CreatedAt)
	return err
}

// Detections lists results on servers where the reader may moderate.
func (s *Store) Detections(ctx context.Context, actor User, server string, page, size int) (DirectoryPage[Detection], error) {
	result, err := directoryPage[Detection](page, size, 100)
	if err != nil {
		return result, err
	}
	where, args := moderatorPredicate("d.server_id", kickRoles), []any{actor.ID}
	if server != "" {
		where += ` AND d.server_id=?`
		args = append(args, server)
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, s.Bind(`SELECT COUNT(*) FROM cheat_detections d WHERE `+where), args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, s.Bind(`SELECT d.id,d.server_id,COALESCE(g.name,''),d.player_id,d.name,d.check_name,d.verdict,d.measured,d.hits,d.location,d.evidence,d.state,d.created_at FROM cheat_detections d LEFT JOIN game_servers g ON g.id=d.server_id WHERE `+where+` ORDER BY d.created_at DESC,d.id DESC LIMIT ? OFFSET ?`), append(args, size, (page-1)*size)...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var v Detection
		var evidence string
		if err = rows.Scan(&v.ID, &v.ServerID, &v.ServerName, &v.PlayerID, &v.Name, &v.Check, &v.Verdict, &v.Value, &v.Hits, &v.Location, &evidence, &v.State, &v.CreatedAt); err != nil {
			rows.Close()
			return result, err
		}
		v.Evidence = json.RawMessage(evidence)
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
