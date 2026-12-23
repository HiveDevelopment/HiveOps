package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// skipMigration records a version without a change. A preview version of HiveOps used
// 23 for the tables of one plugin. Databases that have those keep them.
func (s *Store) skipMigration(ctx context.Context, version int) error {
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), version, time.Now().Unix()); err != nil {
		return errors.New("record schema migration failed")
	}
	return nil
}

func (s *Store) migratePluginFiles(ctx context.Context) error {
	for _, ddl := range []string{
		// The plugin files that an owner approved, each with the hash of exactly that file.
		`CREATE TABLE IF NOT EXISTS plugin_files(plugin_id VARCHAR(64) PRIMARY KEY,sha256 VARCHAR(64) NOT NULL,approved_by VARCHAR(64) NOT NULL,approved_at BIGINT NOT NULL)`,
		// How far each plugin has prepared tables of its own.
		`CREATE TABLE IF NOT EXISTS plugin_schema(plugin_id VARCHAR(64) PRIMARY KEY,version INTEGER NOT NULL)`,
	} {
		if _, err := s.DB.ExecContext(ctx, s.tableDDL(ddl)); err != nil {
			return errors.New("plugin file migration failed")
		}
	}
	return s.skipMigration(ctx, 24)
}

// ApprovedPlugins maps the approved plugins to the hashes of their files.
func (s *Store) ApprovedPlugins(ctx context.Context) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT plugin_id,sha256 FROM plugin_files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var id, hash string
		if err = rows.Scan(&id, &hash); err != nil {
			return nil, err
		}
		result[id] = hash
	}
	return result, rows.Err()
}

// ApprovePlugin lets HiveOps run one plugin file. Only an owner may.
func (s *Store) ApprovePlugin(ctx context.Context, actor, id, hash string) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM plugin_files WHERE plugin_id=?`), id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO plugin_files(plugin_id,sha256,approved_by,approved_at) VALUES (?,?,?,?)`), id, hash, actor, time.Now().UnixMilli()); err != nil {
		return err
	}
	if err = s.auditTx(ctx, tx, actor, "plugin.approve", id); err != nil {
		return err
	}
	return tx.Commit()
}

// RemovePlugin takes the approval back and turns the plugin off everywhere. Its
// settings and its own tables stay, for when it is added again.
func (s *Store) RemovePlugin(ctx context.Context, actor, id string) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"plugin_files", "plugin_servers"} {
		if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM `+table+` WHERE plugin_id=?`), id); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "plugin.remove", id); err != nil {
		return err
	}
	return tx.Commit()
}

// PluginTables brings the tables of a plugin up to date. Each step is a list of
// statements that can run twice, because MySQL and MariaDB cannot undo a new table.
func (s *Store) PluginTables(ctx context.Context, id string, steps [][]string) error {
	var version int
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT version FROM plugin_schema WHERE plugin_id=?`), id).Scan(&version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return errors.New("read the version of the plugin's tables failed")
	}
	if version > len(steps) {
		return errors.New("the tables of this plugin come from a newer version of it")
	}
	for i := version; i < len(steps); i++ {
		for _, statement := range steps[i] {
			if strings.HasPrefix(statement, "CREATE TABLE") {
				statement = s.tableDDL(statement)
			}
			if _, err = s.DB.ExecContext(ctx, statement); err != nil {
				return errors.New("prepare the plugin's tables failed")
			}
		}
		query := `UPDATE plugin_schema SET version=? WHERE plugin_id=?`
		if i == 0 {
			query = `INSERT INTO plugin_schema(version,plugin_id) VALUES (?,?)`
		}
		if _, err = s.DB.ExecContext(ctx, s.Bind(query), i+1, id); err != nil {
			return errors.New("record the plugin's tables failed")
		}
	}
	return nil
}

// Rules are what owners changed about roles and bots, for a plugin that checks them
// in a program of its own.
func (s *Store) Rules() Rules { return s.currentRules() }
