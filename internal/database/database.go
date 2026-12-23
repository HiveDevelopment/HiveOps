package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/HiveSoftware/HiveOps/internal/config"
)

type Store struct {
	DB       *sql.DB
	Provider string
	rules    atomic.Pointer[Rules]
	// Both are nil unless CacheStats was called.
	boards    *memoryCache[statBoard]
	directory *memoryCache[[]PublicPlayer]
}

func Open(ctx context.Context, c config.Config) (*Store, error) {
	s, err := connect(ctx, c)
	if err != nil {
		return nil, err
	}
	if err = s.migrate(ctx); err != nil {
		s.DB.Close()
		return nil, err
	}
	return s, nil
}

func connect(ctx context.Context, c config.Config) (*Store, error) {
	driver, dsn := c.Provider, c.DSN
	switch c.Provider {
	case "sqlite":
		if dsn != "" {
			return nil, errors.New("SQLite uses HIVEOPS_DATA_DIR; custom SQLite DSNs are not supported")
		}
		if err := os.MkdirAll(c.DataDir, 0700); err != nil {
			return nil, errors.New("create data directory failed")
		}
		path, err := filepath.Abs(filepath.Join(c.DataDir, "hiveops.db"))
		if err != nil {
			return nil, err
		}
		uriPath := filepath.ToSlash(path)
		if filepath.VolumeName(path) != "" {
			uriPath = "/" + uriPath
		}
		u := url.URL{Scheme: "file", Path: uriPath}
		q := u.Query()
		q.Add("_pragma", "busy_timeout(5000)")
		q.Add("_pragma", "foreign_keys(1)")
		q.Add("_pragma", "journal_mode(WAL)")
		// 64 MiB, because the directory reads every observation; the usual 2 MiB halve its speed.
		q.Add("_pragma", "cache_size(-65536)")
		// Plugins have a connection of their own. A transaction that writes waits for
		// its turn at the start, because it can no longer wait once it has read.
		q.Set("_txlock", "immediate")
		u.RawQuery = q.Encode()
		dsn = u.String()
	case "postgresql":
		driver = "pgx"
	case "mysql", "mariadb":
		driver = "mysql"
		mc, err := mysql.ParseDSN(dsn)
		if err != nil {
			return nil, errors.New("invalid database DSN")
		}
		mc.MultiStatements = false
		mc.Timeout = 5 * time.Second
		mc.ReadTimeout = 10 * time.Second
		mc.WriteTimeout = 10 * time.Second
		dsn = mc.FormatDSN()
	default:
		return nil, errors.New("unsupported database provider")
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, errors.New("open database failed; verify connection configuration")
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	if c.Provider == "sqlite" {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	}
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, errors.New("database connection failed; verify database availability and credentials")
	}
	s := &Store{DB: db, Provider: c.Provider}
	return s, nil
}

// Bind converts only our static SQL placeholders. Never call this on user SQL.
func (s *Store) Bind(query string) string {
	if s.Provider != "postgresql" {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Store) migrate(ctx context.Context) error {
	// Idempotent DDL is intentional: MySQL/MariaDB implicitly commit DDL. A single
	// application instance owns migrations; version is written after all DDL succeeds.
	statements := []string{
		`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS users (id VARCHAR(64) PRIMARY KEY, username VARCHAR(64) NOT NULL UNIQUE, password_hash VARCHAR(255) NOT NULL, role VARCHAR(32) NOT NULL, created_at BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS sessions (token_hash VARCHAR(64) PRIMARY KEY, user_id VARCHAR(64) NOT NULL, expires_at BIGINT NOT NULL, FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE)`,
		`CREATE TABLE IF NOT EXISTS game_servers (id VARCHAR(64) PRIMARY KEY, name VARCHAR(120) NOT NULL, address VARCHAR(255) NOT NULL, port INTEGER NOT NULL, game VARCHAR(32) NOT NULL, created_at BIGINT NOT NULL, UNIQUE(address,port))`,
		`CREATE TABLE IF NOT EXISTS audit_log (id VARCHAR(64) PRIMARY KEY, actor_id VARCHAR(64) NOT NULL, action VARCHAR(64) NOT NULL, target_id VARCHAR(64) NOT NULL, created_at BIGINT NOT NULL)`,
	}
	if _, err := s.DB.ExecContext(ctx, statements[0]); err != nil {
		return errors.New("initialize migration ledger failed")
	}
	var version int
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&version); err != nil {
		return errors.New("read migration ledger failed")
	}
	if version > CurrentSchemaVersion {
		return errors.New("database schema is newer than this HiveOps executable")
	}
	if version < 1 {
		for _, stmt := range statements[1:] {
			if _, err := s.DB.ExecContext(ctx, s.tableDDL(stmt)); err != nil {
				return errors.New("database schema migration failed")
			}
		}
		if _, err := s.DB.ExecContext(ctx, s.Bind(`INSERT INTO schema_migrations(version,applied_at) VALUES (?,?)`), 1, time.Now().Unix()); err != nil {
			return errors.New("record schema migration failed")
		}
	}
	if version < 2 {
		if err := s.migrateIngestion(ctx); err != nil {
			return err
		}
	}
	if version < 3 {
		if err := s.migratePipeline(ctx); err != nil {
			return err
		}
	}
	if version < 4 {
		if err := s.migrateRCON(ctx); err != nil {
			return err
		}
	}
	if version < 5 {
		if err := s.migrateCommunity(ctx); err != nil {
			return err
		}
	}
	if version < 6 {
		if err := s.migrateRoster(ctx); err != nil {
			return err
		}
	}
	if version < 7 {
		if err := s.migratePopulationMaps(ctx); err != nil {
			return err
		}
	}
	if version < 8 {
		if err := s.migrateAccess(ctx); err != nil {
			return err
		}
	}
	if version < 9 {
		if err := s.migratePlayerHistory(ctx); err != nil {
			return err
		}
	}
	if version < 10 {
		if err := s.migratePublication(ctx); err != nil {
			return err
		}
	}
	if version < 11 {
		if err := s.migratePlayerSessions(ctx); err != nil {
			return err
		}
	}
	if version < 12 {
		if err := s.migratePenalties(ctx); err != nil {
			return err
		}
	}
	if version < 13 {
		if err := s.migrateChat(ctx); err != nil {
			return err
		}
	}
	if version < 14 {
		if err := s.migrateProtection(ctx); err != nil {
			return err
		}
	}
	if version < 15 {
		if err := s.migrateMessages(ctx); err != nil {
			return err
		}
	}
	if version < 16 {
		if err := s.migrateSite(ctx); err != nil {
			return err
		}
	}
	if version < 17 {
		if err := s.migrateScript(ctx); err != nil {
			return err
		}
	}
	if version < 18 {
		if err := s.migratePlugins(ctx); err != nil {
			return err
		}
	}
	if version < 19 {
		if err := s.migrateStats(ctx); err != nil {
			return err
		}
	}
	if version < 20 {
		if err := s.migrateImportedChat(ctx); err != nil {
			return err
		}
	}
	if version < 21 {
		if err := s.migrateImportedStats(ctx); err != nil {
			return err
		}
	}
	if version < 22 {
		if err := s.migrateSiteImages(ctx); err != nil {
			return err
		}
	}
	if version < 23 {
		if err := s.skipMigration(ctx, 23); err != nil {
			return err
		}
	}
	if version < 24 {
		if err := s.migratePluginFiles(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) tableDDL(stmt string) string {
	if s.Provider == "mysql" || s.Provider == "mariadb" {
		stmt = strings.ReplaceAll(stmt, "payload TEXT", "payload LONGTEXT")
		return stmt + " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin"
	}
	return stmt
}

type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	Role         string `json:"role"`
	PasswordHash string `json:"-"`
}
type Server struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Address   string `json:"address"`
	Port      int    `json:"port"`
	Game      string `json:"game"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) UserByName(ctx context.Context, name string) (User, error) {
	var u User
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT id,username,role,password_hash FROM users WHERE username=?`), name).Scan(&u.ID, &u.Username, &u.Role, &u.PasswordHash)
	return u, err
}
func (s *Store) Session(ctx context.Context, hash string) (User, error) {
	var u User
	err := s.DB.QueryRowContext(ctx, s.Bind(`SELECT u.id,u.username,u.role FROM users u JOIN sessions s ON s.user_id=u.id WHERE s.token_hash=? AND s.expires_at>?`), hash, time.Now().Unix()).Scan(&u.ID, &u.Username, &u.Role)
	return u, err
}
func (s *Store) Servers(ctx context.Context) ([]Server, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,address,port,game,created_at FROM game_servers ORDER BY created_at,id LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Server, 0)
	for rows.Next() {
		var v Server
		if err := rows.Scan(&v.ID, &v.Name, &v.Address, &v.Port, &v.Game, &v.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
