// Package iw4madmin reads a copy of an IW4MAdmin database and works out what it
// means in HiveOps. It never writes to the copy and never reads the password or
// two-factor columns. Addresses are only compared with those of bans, to find the
// accounts IW4MAdmin blocks along with a banned one; they are not passed on.
//
// Table names, enum values and time handling follow the inspected IW4MAdmin
// source, revision 2500682.
package iw4madmin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type client struct {
	id, network, link, alias int64
	game, level              int64
	masked                   bool
	last                     int64
}
type alias struct {
	id, link int64
	name     string
	added    int64
	address  int64 // 0 when unknown
}
type penalty struct {
	id, offender, punisher, kind int64
	link                         int64 // 0 when the penalty covers no account link
	active                       bool
	when, expires                int64 // expires is 0 for never
	offense, automated           string
}

// identifier is an ID or address that a ban also covers.
type identifier struct{ penalty, network, address int64 }
type note struct {
	client int64
	value  string
}

type message struct {
	id, client, server, at int64
	text                   string
}

// Server is one server IW4MAdmin has known, identified by its own number.
type Server struct {
	ID             int64
	Endpoint, Name string
	Game           int64 // -2 when the source does not say
}
type visit struct{ client, server int64 }

// Snapshot is everything read from the source, in its own terms.
type Snapshot struct {
	Servers   []Server
	clients   []client
	aliases   []alias
	penalties []penalty
	covers    []identifier
	notes     []note
	chat      []message
	stats     map[visit]*figures
	names     names
	visits    map[visit]int64 // when last seen there; 0 when not recorded
	others    map[string]int64
	// OutOfStep means the copy was most likely made while IW4MAdmin was running.
	OutOfStep bool
}

type source struct {
	db       *sql.DB
	tx       *sql.Tx
	provider string
	tables   map[string]string
	cleanup  func()
}

// ReadFile reads a copied SQLite database, or the Database folder holding it.
func ReadFile(ctx context.Context, path string) (*Snapshot, error) {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, "Database.db")
	}
	db, cleanup, err := OpenCopy(ctx, path)
	if err != nil {
		return nil, err
	}
	return read(ctx, &source{db: db, provider: "sqlite", cleanup: cleanup})
}

// OpenCopy opens a copied SQLite database so that nothing can change it. The caller
// closes it and then calls cleanup.
func OpenCopy(ctx context.Context, path string) (*sql.DB, func(), error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, nil, errors.New("there is no IW4MAdmin database file at that path")
	}
	if path, err = filepath.Abs(path); err != nil {
		return nil, nil, err
	}
	cleanup := func() {}
	// IW4MAdmin keeps its newest changes in a -wal file beside the database.
	// Reading that needs a third file, so it happens on a private duplicate.
	if wal, err := os.Stat(path + "-wal"); err == nil && wal.Size() > 0 {
		dir, err := os.MkdirTemp("", "hiveops-import-")
		if err != nil {
			return nil, nil, errors.New("create a private working folder failed; the temporary folder of this system cannot be written (TMPDIR names another one)")
		}
		cleanup = func() { os.RemoveAll(dir) }
		for _, suffix := range []string{"", "-wal"} {
			if err = duplicate(ctx, path+suffix, filepath.Join(dir, "copy.db"+suffix)); err != nil {
				cleanup()
				return nil, nil, errors.New("duplicate the IW4MAdmin database failed; check free disk space")
			}
		}
		path = filepath.Join(dir, "copy.db")
	}
	name := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" {
		name = "/" + name
	}
	u := url.URL{Scheme: "file", Path: name}
	q := url.Values{"mode": {"ro"}, "_pragma": {"query_only(1)"}}
	if _, err := os.Stat(path + "-wal"); err != nil {
		q.Set("immutable", "1")
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		cleanup()
		return nil, nil, errors.New("open the IW4MAdmin database failed")
	}
	db.SetMaxOpenConns(1)
	return db, cleanup, nil
}

// ReadServer reads a restored copy on a database server.
func ReadServer(ctx context.Context, provider, dsn string) (*Snapshot, error) {
	driver := "pgx"
	switch provider {
	case "postgresql":
	case "mysql", "mariadb":
		driver = "mysql"
		c, err := mysql.ParseDSN(dsn)
		if err != nil {
			return nil, errors.New("invalid IW4MAdmin database DSN")
		}
		c.ParseTime, c.Loc, c.MultiStatements, c.Timeout = true, time.UTC, false, 5*time.Second
		dsn = c.FormatDSN()
	default:
		return nil, errors.New("the IW4MAdmin provider must be sqlite, postgresql, mysql or mariadb")
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, errors.New("open the IW4MAdmin database failed")
	}
	db.SetMaxOpenConns(1)
	return read(ctx, &source{db: db, provider: provider, cleanup: func() {}})
}

func duplicate(ctx context.Context, from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		if _, err = io.CopyN(out, in, 16<<20); errors.Is(err, io.EOF) {
			return out.Close()
		} else if err != nil {
			return err
		}
	}
}

// moment accepts how each provider returns a UTC time, as Unix milliseconds.
type moment int64

func (m *moment) Scan(v any) error {
	var text string
	switch v := v.(type) {
	case nil:
		*m = 0
		return nil
	case time.Time:
		*m = moment(at(v))
		return nil
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return errors.New("unexpected time value")
	}
	t, err := parseTime(text)
	*m = moment(at(t))
	return err
}

func parseTime(text string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", time.RFC3339, "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.Parse(layout, text); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("unrecognised time value")
}

// at treats .NET's smallest and largest dates as "not set".
func at(t time.Time) int64 {
	if t.Year() <= 1970 || t.Year() >= 9999 {
		return 0
	}
	return t.UnixMilli()
}

type truth bool

func (b *truth) Scan(v any) error {
	switch v := v.(type) {
	case nil:
		*b = false
	case bool:
		*b = truth(v)
	case int64:
		*b = v != 0
	case []byte:
		*b = len(v) > 0 && v[0] != 0 && v[0] != '0'
	case string:
		*b = v != "" && v != "0"
	default:
		return errors.New("unexpected yes/no value")
	}
	return nil
}

// usable drops the broadcast address, which IW4MAdmin gives to bots.
func usable(address sql.NullInt64) int64 {
	if address.Int64 == -1 {
		return 0
	}
	return address.Int64
}

func (s *source) quote(name string) string {
	if s.provider == "mysql" || s.provider == "mariadb" {
		return "`" + name + "`"
	}
	return `"` + name + `"`
}

func (s *source) listTables(ctx context.Context) error {
	query := map[string]string{
		"sqlite":     `SELECT name FROM sqlite_master WHERE type='table'`,
		"postgresql": `SELECT table_name FROM information_schema.tables WHERE table_schema=current_schema()`,
	}[s.provider]
	if query == "" {
		query = `SELECT table_name FROM information_schema.tables WHERE table_schema=DATABASE()`
	}
	rows, err := s.tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	s.tables = map[string]string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		// MySQL on Windows stores table names in lower case.
		s.tables[strings.ToLower(name)] = name
	}
	return rows.Err()
}

// check looks for damage in the tables read here, which a copy made while
// IW4MAdmin was running can have. Checking the whole file would also reject
// copies that merely hold unused space.
// An index that is out of step loses no rows, so it is only reported, and the
// rows are then read without using any index.
func (s *source) check(ctx context.Context, v *Snapshot) error {
	if s.provider != "sqlite" {
		return nil
	}
	for _, table := range []string{"EFClients", "EFAlias", "EFPenalties", "EFPenaltyIdentifiers", "EFServers", "EFMeta", "EFClientStatistics", "EFClientHitStatistics", "EFClientConnectionHistory", "EFClientMessages"} {
		if !s.has(table) {
			continue
		}
		rows, err := s.tx.QueryContext(ctx, `PRAGMA quick_check('`+table+`')`)
		sound := err == nil
		if sound {
			for rows.Next() {
				var state string
				switch err = rows.Scan(&state); {
				case err != nil:
					sound = false
				case state == "ok":
				case strings.HasPrefix(state, "wrong # of entries in index ") || strings.HasPrefix(state, "row ") && strings.Contains(state, " missing from index "):
					v.OutOfStep = true
				default:
					sound = false
				}
			}
			sound = sound && rows.Err() == nil
			rows.Close()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !sound {
			return fmt.Errorf("the copied database is damaged in %s; stop IW4MAdmin and copy its whole Database folder again", table)
		}
	}
	return nil
}

// from names a table to read. SQLite reads the rows themselves, not an index.
func (s *source) from(table string) string {
	name := ` FROM ` + s.quote(s.tables[strings.ToLower(table)])
	if s.provider == "sqlite" {
		name += " NOT INDEXED"
	}
	return name
}

func (s *source) has(table string) bool { return s.tables[strings.ToLower(table)] != "" }

// each selects columns by name. A column written as name=value is optional, and
// the value stands in when this IW4MAdmin version does not have it yet.
func (s *source) each(ctx context.Context, table, columns, tail string, scan func(*sql.Rows) error) error {
	fail := func(string) error { return fmt.Errorf("reading %s from the IW4MAdmin database failed", table) }
	if !s.has(table) {
		return fmt.Errorf("this is not an IW4MAdmin database: it has no %s table", table)
	}
	rows, err := s.tx.QueryContext(ctx, `SELECT *`+s.from(table)+` WHERE 1=0`)
	if err != nil {
		return fail("columns")
	}
	names, err := rows.Columns()
	rows.Close()
	if err != nil {
		return fail("columns")
	}
	known := map[string]bool{}
	for _, name := range names {
		known[name] = true
	}
	fields := []string{}
	for _, column := range strings.Fields(columns) {
		name, standIn, optional := strings.Cut(column, "=")
		switch {
		case known[name]:
			fields = append(fields, s.quote(name))
		case optional:
			fields = append(fields, standIn)
		default:
			return fmt.Errorf("the IW4MAdmin database is from an unsupported version: %s has no %s column", table, name)
		}
	}
	rows, err = s.tx.QueryContext(ctx, `SELECT `+strings.Join(fields, ",")+s.from(table)+tail)
	if err != nil {
		return fail("rows")
	}
	defer rows.Close()
	for rows.Next() {
		// Driver errors can quote a value, so only the table is named.
		if scan(rows) != nil {
			return fail("row")
		}
	}
	if rows.Err() != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail("rows")
	}
	return nil
}

func read(ctx context.Context, s *source) (*Snapshot, error) {
	defer s.cleanup()
	defer s.db.Close()
	var err error
	if s.tx, err = s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true}); err != nil {
		return nil, errors.New("connect to the IW4MAdmin database failed")
	}
	defer s.tx.Rollback()
	if err = s.listTables(ctx); err != nil {
		return nil, errors.New("list the IW4MAdmin tables failed")
	}
	v := &Snapshot{visits: map[visit]int64{}, others: map[string]int64{}}
	if err = s.check(ctx, v); err != nil {
		return nil, err
	}
	err = s.each(ctx, "EFClients", "ClientId NetworkId AliasLinkId CurrentAliasId GameName=0 Level Masked LastConnection", "", func(r *sql.Rows) error {
		var c client
		var last moment
		err := r.Scan(&c.id, &c.network, &c.link, &c.alias, &c.game, &c.level, (*truth)(&c.masked), &last)
		c.last = int64(last)
		v.clients = append(v.clients, c)
		return err
	})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, "EFAlias", "AliasId LinkId Name DateAdded IPAddress", "", func(r *sql.Rows) error {
		var a alias
		var added moment
		var address sql.NullInt64
		err := r.Scan(&a.id, &a.link, &a.name, &added, &address)
		a.added, a.address = int64(added), usable(address)
		v.aliases = append(v.aliases, a)
		return err
	})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, "EFPenalties", "PenaltyId OffenderId PunisherId LinkId Type Active When Expires Offense AutomatedOffense=NULL", " ORDER BY "+s.quote("PenaltyId"), func(r *sql.Rows) error {
		var p penalty
		var when, expires moment
		var offense, automated sql.NullString
		var link sql.NullInt64
		err := r.Scan(&p.id, &p.offender, &p.punisher, &link, &p.kind, (*truth)(&p.active), &when, &expires, &offense, &automated)
		p.link = link.Int64
		p.when, p.expires, p.offense, p.automated = int64(when), int64(expires), offense.String, automated.String
		v.penalties = append(v.penalties, p)
		return err
	})
	if err != nil {
		return nil, err
	}
	err = s.each(ctx, "EFServers", "ServerId EndPoint=NULL HostName=NULL GameName=NULL", " ORDER BY "+s.quote("ServerId"), func(r *sql.Rows) error {
		var e Server
		var endpoint, name sql.NullString
		var game sql.NullInt64
		err := r.Scan(&e.ID, &endpoint, &name, &game)
		e.Endpoint, e.Name, e.Game = endpoint.String, name.String, -2
		if game.Valid {
			e.Game = game.Int64
		}
		v.Servers = append(v.Servers, e)
		return err
	})
	if err != nil {
		return nil, err
	}
	// Versions before 2022 have no such table and rely on account links alone.
	if s.has("EFPenaltyIdentifiers") {
		err = s.each(ctx, "EFPenaltyIdentifiers", "PenaltyId NetworkId IPv4Address", "", func(r *sql.Rows) error {
			var i identifier
			var address sql.NullInt64
			err := r.Scan(&i.penalty, &i.network, &address)
			i.address = usable(address)
			v.covers = append(v.covers, i)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if s.has("EFMeta") {
		err = s.each(ctx, "EFMeta", "ClientId Value", " WHERE "+s.quote("Key")+"='ClientNotes' AND "+s.quote("ClientId")+" IS NOT NULL", func(r *sql.Rows) error {
			var n note
			err := r.Scan(&n.client, &n.value)
			v.notes = append(v.notes, n)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if err = s.readStats(ctx, v); err != nil {
		return nil, err
	}
	if s.has("EFClientMessages") {
		err = s.each(ctx, "EFClientMessages", "MessageId ClientId ServerId TimeSent Message", " ORDER BY "+s.quote("MessageId"), func(r *sql.Rows) error {
			var m message
			var at moment
			var text sql.NullString
			err := r.Scan(&m.id, &m.client, &m.server, &at, &text)
			m.at, m.text = int64(at), text.String
			v.chat = append(v.chat, m)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	// Three tables tell where a player has been; only two of them tell when.
	for _, t := range []struct{ table, latest string }{{"EFClientStatistics", ""}, {"EFClientConnectionHistory", "CreatedDateTime"}, {"EFClientMessages", "TimeSent"}} {
		if !s.has(t.table) {
			continue
		}
		latest := "NULL"
		if t.latest != "" {
			latest = "MAX(" + s.quote(t.latest) + ")"
		}
		pair := s.quote("ClientId") + "," + s.quote("ServerId")
		rows, err := s.tx.QueryContext(ctx, `SELECT `+pair+`,`+latest+s.from(t.table)+` GROUP BY `+pair)
		if err != nil {
			return nil, fmt.Errorf("reading %s from the IW4MAdmin database failed", t.table)
		}
		for rows.Next() {
			var key visit
			var last moment
			if err = rows.Scan(&key.client, &key.server, &last); err != nil {
				break
			}
			v.visits[key] = max(v.visits[key], int64(last))
		}
		if rows.Err() != nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, fmt.Errorf("reading %s from the IW4MAdmin database failed", t.table)
		}
	}
	// Counted only, so the report can say what stays behind.
	count := func(label, table, where string) error {
		if !s.has(table) {
			return nil
		}
		var n int64
		if err := s.tx.QueryRowContext(ctx, `SELECT COUNT(*)`+s.from(table)+where).Scan(&n); err != nil {
			return fmt.Errorf("counting %s in the IW4MAdmin database failed", table)
		}
		if n > 0 {
			v.others[label] = n
		}
		return nil
	}
	key := s.quote("Key")
	for _, c := range [][3]string{
		{"player tags", "EFMeta", " WHERE " + key + "='ClientTagV2'"},
		{"offline messages", "InboxMessages", ""},
		{"rank and command history entries", "EFChangeHistory", ""},
	} {
		if err = count(c[0], c[1], c[2]); err != nil {
			return nil, err
		}
	}
	return v, nil
}
