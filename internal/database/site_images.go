package database

import (
	"context"
	"encoding/base64"
	"errors"
	"time"
)

// The payload column is TEXT, so the picture is stored as base64. That keeps one
// statement for every provider and puts the logo into ordinary backups.
func (s *Store) migrateSiteImages(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, s.tableDDL(`CREATE TABLE IF NOT EXISTS site_images(kind VARCHAR(16) PRIMARY KEY,payload TEXT NOT NULL,updated_at BIGINT NOT NULL)`)); err != nil {
		return errors.New("website logo migration failed")
	}
	if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 22, time.Now().Unix()); err != nil {
		return errors.New("record website logo migration failed")
	}
	return nil
}

// SiteImages returns the owner's own pictures by kind.
func (s *Store) SiteImages(ctx context.Context) (map[string][]byte, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT kind,payload FROM site_images`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]byte{}
	for rows.Next() {
		var kind, payload string
		if err = rows.Scan(&kind, &payload); err != nil {
			return nil, err
		}
		if result[kind], err = base64.StdEncoding.DecodeString(payload); err != nil {
			return nil, err
		}
	}
	return result, rows.Err()
}

// SaveSiteImage replaces one picture. Empty data removes it.
func (s *Store) SaveSiteImage(ctx context.Context, actor, kind string, data []byte) error {
	tx, _, err := s.ownerTx(ctx, actor)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, s.Bind(`DELETE FROM site_images WHERE kind=?`), kind); err != nil {
		return err
	}
	if len(data) > 0 {
		if _, err = tx.ExecContext(ctx, s.Bind(`INSERT INTO site_images(kind,payload,updated_at) VALUES (?,?,?)`), kind, base64.StdEncoding.EncodeToString(data), time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	if err = s.auditTx(ctx, tx, actor, "site.logo", kind); err != nil {
		return err
	}
	return tx.Commit()
}
