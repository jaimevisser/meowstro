package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strings"
)

// Migrations are tracked by NAME in schema_migrations (docs/data-model.md "Migrations"), so two branches
// that each add a migration both apply, in any merge order. The table is created by the migrator itself,
// not by a numbered file. PRAGMA user_version is kept equal to the number of applied migrations so older
// tools still read a sensible value, but it is only consulted once: to carry over a database from the
// positional migrator.

// legacyMigrations is the number of 4-digit migrations (0001..0036) the positional migrator applied by
// PRAGMA user_version. New migrations are named YYYYMMDDHHMM_slug.sql; the list below is frozen.
const legacyMigrations = 36

const schemaMigrationsDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
	name TEXT PRIMARY KEY,
	checksum TEXT NOT NULL,
	applied_at INTEGER NOT NULL
)`

// migrationFiles is the embedded migrations directory.
func migrationFiles() fs.FS {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		panic(err) // the embed pattern guarantees the directory
	}
	return sub
}

type migrationFile struct {
	name, checksum string
	body           []byte
}

// readMigrations returns the *.sql files of fsys in name order.
func readMigrations(fsys fs.FS) ([]migrationFile, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []migrationFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		body, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(body)
		out = append(out, migrationFile{name: e.Name(), checksum: hex.EncodeToString(sum[:]), body: body})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// migrate applies every migration of fsys whose name is not in schema_migrations, in name order, each in
// its own transaction together with its schema_migrations row. It returns the names it applied.
// A recorded migration whose file changed is an error; a recorded name without a file is a warning.
func (db *DB) migrate(fsys fs.FS) ([]string, error) {
	files, err := readMigrations(fsys)
	if err != nil {
		return nil, err
	}
	if err := db.carryOver(files); err != nil {
		return nil, err
	}
	applied := map[string]string{}
	rows, err := db.Query(`SELECT name, checksum FROM schema_migrations`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n, c string
		if err := rows.Scan(&n, &c); err != nil {
			rows.Close()
			return nil, err
		}
		applied[n] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, f := range files {
		present[f.name] = true
		if c, ok := applied[f.name]; ok && c != f.checksum {
			return nil, fmt.Errorf("migration %s was edited after it was applied (checksum %.12s recorded, %.12s now): never edit an applied migration, add a new one", f.name, c, f.checksum)
		}
	}
	var missing []string
	for n := range applied {
		if !present[n] {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		slog.Warn("store: applied migrations have no file in this build (a newer or other branch's build ran here?)", "migrations", strings.Join(missing, ","))
	}
	count := len(applied)
	var done []string
	for _, f := range files {
		if _, ok := applied[f.name]; ok {
			continue
		}
		count++
		if err := db.applyMigration(f, count); err != nil {
			return done, err
		}
		done = append(done, f.name)
	}
	return done, nil
}

func (db *DB) applyMigration(f migrationFile, count int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(string(f.body)); err != nil {
		return fmt.Errorf("migration %s: %w", f.name, err)
	}
	if _, err := tx.Exec(`INSERT INTO schema_migrations(name, checksum, applied_at) VALUES(?,?,?)`, f.name, f.checksum, Now()); err != nil {
		return fmt.Errorf("migration %s: record: %w", f.name, err)
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", count)); err != nil {
		return err
	}
	return tx.Commit()
}

// carryOver creates schema_migrations and, the first time a database of the positional migrator is opened
// (table empty, user_version = N > 0), records the first N files as applied with their current checksums,
// in one transaction, without running them.
func (db *DB) carryOver(files []migrationFile) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schemaMigrationsDDL); err != nil {
		return err
	}
	var rows, version int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&rows); err != nil {
		return err
	}
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if rows == 0 && version > 0 {
		// Only the legacy 4-digit files can have been applied by position; a larger version came from a
		// build with migrations this one does not have, and marking date-named files applied would skip them.
		legacy := 0
		for _, f := range files {
			if isLegacyMigration(f.name) {
				legacy++
			}
		}
		if version > legacy || version > len(files) {
			return fmt.Errorf("database schema version %d is newer than this build's %d numbered migrations: use a newer Meowstro", version, legacy)
		}
		now := Now()
		for _, f := range files[:version] {
			if _, err := tx.Exec(`INSERT INTO schema_migrations(name, checksum, applied_at) VALUES(?,?,?)`, f.name, f.checksum, now); err != nil {
				return err
			}
		}
		slog.Info("store: carried over positional migrations into schema_migrations", "count", version)
	}
	return tx.Commit()
}

// isLegacyMigration reports a 4-digit NNNN_slug.sql name (the positional era).
func isLegacyMigration(name string) bool {
	p, _, ok := strings.Cut(name, "_")
	return ok && len(p) == 4 && strings.Trim(p, "0123456789") == ""
}
