package database

import (
	"context"
	"errors"
	"time"
)

func (s *Store) migratePlugins(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS plugin_settings(plugin_id VARCHAR(64) PRIMARY KEY,payload TEXT NOT NULL,updated_at BIGINT NOT NULL)`,
		// A row turns one plugin on for one server.
		`CREATE TABLE IF NOT EXISTS plugin_servers(plugin_id VARCHAR(64) NOT NULL,server_id VARCHAR(64) NOT NULL,PRIMARY KEY(plugin_id,server_id),FOREIGN KEY(server_id) REFERENCES game_servers(id) ON DELETE CASCADE)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("plugin migration failed")
		}
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 18, time.Now().Unix()); err != nil {
		return errors.New("record plugin migration failed")
	}
	return nil
}

// PluginRecord is what an owner chose for one plugin.
type PluginRecord struct {
	Payload string
	Servers []string
}

func (s *Store) Plugins(ctx context.Context) (map[string]PluginRecord, error) {
	result := map[string]PluginRecord{}
	for _, query := range []string{`SELECT plugin_id,payload,'' FROM plugin_settings`, `SELECT plugin_id,'',server_id FROM plugin_servers ORDER BY plugin_id,server_id`} {
		rows, err := s.DB.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, payload, server string
			if err = rows.Scan(&id, &payload, &server); err != nil {
				break
			}
			v := result[id]
			if server == "" {
				v.Payload = payload
			} else {
				v.Servers = append(v.Servers, server)
			}
			result[id] = v
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

// SavePlugin replaces the settings and servers of one plugin and leaves the rest.
func (s *Store) SavePlugin(ctx context.Context, actor, id string, v PluginRecord) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"plugin_settings", "plugin_servers"} {
		if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM `+table+` WHERE plugin_id=?`), id); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO plugin_settings(plugin_id,payload,updated_at) VALUES (?,?,?)`), id, v.Payload, time.Now().UnixMilli()); err != nil {
		return err
	}
	for _, server := range v.Servers {
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO plugin_servers(plugin_id,server_id) VALUES (?,?)`), id, server); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "plugin.settings", id); err != nil {
		return err
	}
	return tx.Commit()
}
