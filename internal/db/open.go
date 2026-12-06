// Package db opens the pure-Go SQLite database and applies embedded migrations.
package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"modernc.org/sqlite"

	"github.com/torrflix/torrflix/ent"
)

var registerOnce sync.Once

// RegisterDriver registers modernc sqlite as "sqlite3" so ent/atlas dialects work.
func RegisterDriver() {
	registerOnce.Do(func() {
		for _, n := range sql.Drivers() {
			if n == "sqlite3" {
				return
			}
		}
		sql.Register("sqlite3", &sqlite.Driver{})
	})
}

// DSN builds the file DSN with the pragmas from the plan.
func DSN(path string) string {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	return "file:" + filepath.ToSlash(path) + "?" + q.Encode()
}

// DB bundles the sql pool and the ent client.
type DB struct {
	SQL    *sql.DB
	Client *ent.Client
	Path   string
}

// Open opens (creating if needed) <dataDir>/torrflix.db. It does not migrate.
func Open(dataDir string) (*DB, error) {
	RegisterDriver()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "torrflix.db")
	return OpenDSN(DSN(path), path)
}

// OpenDSN opens an arbitrary DSN (used by tests with in-memory DBs).
func OpenDSN(dsn, path string) (*DB, error) {
	RegisterDriver()
	sdb, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	// Simple and safe for SQLite: a single pool, WAL. Serialising keeps "database is locked" away.
	sdb.SetMaxOpenConns(1)
	if err := sdb.Ping(); err != nil {
		sdb.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	drv := entsql.OpenDB(dialect.SQLite, sdb)
	return &DB{SQL: sdb, Client: ent.NewClient(ent.Driver(drv)), Path: path}, nil
}

// OpenMemory opens an isolated in-memory database (tests, dev diff).
func OpenMemory() (*DB, error) {
	return OpenDSN("file:"+fmt.Sprintf("mem%p", new(int))+"?mode=memory&cache=shared&_pragma=foreign_keys(1)", "")
}

// Close closes the ent client and pool.
func (d *DB) Close() error { return d.Client.Close() }
