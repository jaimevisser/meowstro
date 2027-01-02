// Package store is the SQLite persistence layer (one file per node).
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/oklog/ulid/v2"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// DB wraps *sql.DB.
type DB struct {
	*sql.DB
	// Clock stamps the rows whose age the node acts on (usage samples); nil is the wall clock.
	Clock clock.Clock
}

// Open opens (creating if needed) the database at path and applies migrations.
// Use ":memory:" for tests.
func Open(path string) (*DB, error) {
	db, err := openRaw(path)
	if err != nil {
		return nil, err
	}
	if _, err := db.migrate(migrationFiles()); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// openRaw opens the database without applying migrations.
func openRaw(path string) (*DB, error) {
	dsn := path
	if path == ":memory:" {
		dsn = "file::memory:?cache=shared&_pragma=foreign_keys(1)"
	} else {
		dsn = "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite is a single-writer database; one connection avoids "database is locked"
	// and makes :memory: databases coherent.
	sdb.SetMaxOpenConns(1)
	return &DB{DB: sdb}, nil
}

// NewID returns a new ULID.
func NewID() string { return ulid.Make().String() }

// Now returns the current time in unix milliseconds.
func Now() int64 { return time.Now().UnixMilli() }

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Setting helpers.

func (db *DB) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM setting WHERE key=?`, key).Scan(&v)
	return v, notFound(err)
}

// DeleteSetting removes a setting (no error when it is not there).
func (db *DB) DeleteSetting(ctx context.Context, key string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM setting WHERE key=?`, key)
	return err
}

func (db *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO setting(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
