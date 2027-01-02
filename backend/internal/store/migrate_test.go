package store

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// legacyMigrate is the positional migrator as it was up to schema 36 (a5253a7): files applied by sort
// position against PRAGMA user_version. Kept here to build real pre-upgrade databases.
func legacyMigrate(t *testing.T, db *DB, fsys fs.FS) {
	t.Helper()
	files, err := readMigrations(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	for i, f := range files {
		n := i + 1
		if n <= version {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(string(f.body)); err != nil {
			t.Fatalf("migration %s: %v", f.name, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", n)); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}

// legacyFiles is the embedded 0001..0036 set, as a MapFS that tests can extend with "branch" migrations.
func legacyFiles(t *testing.T) fstest.MapFS {
	t.Helper()
	files, err := readMigrations(migrationFiles())
	if err != nil {
		t.Fatal(err)
	}
	m := fstest.MapFS{}
	for _, f := range files {
		if isLegacyMigration(f.name) {
			m[f.name] = &fstest.MapFile{Data: f.body}
		}
	}
	if len(m) != legacyMigrations {
		t.Fatalf("%d legacy migrations, want %d", len(m), legacyMigrations)
	}
	return m
}

func with(base fstest.MapFS, extra map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for k, v := range base {
		m[k] = v
	}
	for k, v := range extra {
		m[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return m
}

func rawDB(t *testing.T) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := openRaw(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

func userVersion(t *testing.T, db *DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func recorded(t *testing.T, db *DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT name, checksum FROM schema_migrations`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var n, c string
		rows.Scan(&n, &c)
		m[n] = c
	}
	return m
}

func schemaDump(t *testing.T, db *DB) string {
	t.Helper()
	rows, err := db.Query(`SELECT type, name, COALESCE(sql,'') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var ty, n, s string
		rows.Scan(&ty, &n, &s)
		fmt.Fprintf(&b, "%s %s %s\n", ty, n, s)
	}
	return b.String()
}

// The naming guard that replaces the old contiguity test: 0001..0036 are frozen, everything newer is
// YYYYMMDDHHMM_slug.sql with a real date, and no two files share a prefix.
func TestMigrationNames(t *testing.T) {
	t.Parallel()
	files, err := readMigrations(migrationFiles())
	if err != nil {
		t.Fatal(err)
	}
	dated := regexp.MustCompile(`^(\d{12})_[a-z0-9_]+\.sql$`)
	prefixes := map[string]string{}
	legacy := 0
	for _, f := range files {
		p, _, _ := strings.Cut(f.name, "_")
		if prev, ok := prefixes[p]; ok {
			t.Errorf("migrations %s and %s share the prefix %s", prev, f.name, p)
		}
		prefixes[p] = f.name
		if isLegacyMigration(f.name) {
			legacy++
			if want := fmt.Sprintf("%04d_", legacy); !strings.HasPrefix(f.name, want) {
				t.Errorf("legacy migration #%d is %s, want prefix %s", legacy, f.name, want)
			}
			continue
		}
		m := dated.FindStringSubmatch(f.name)
		if m == nil {
			t.Errorf("migration %s: new migrations are named YYYYMMDDHHMM_slug.sql (lowercase slug)", f.name)
			continue
		}
		if _, err := time.Parse("200601021504", m[1]); err != nil {
			t.Errorf("migration %s: %s is not a valid date: %v", f.name, m[1], err)
		}
	}
	if legacy != legacyMigrations {
		t.Errorf("%d NNNN_ migrations, want exactly %d: the 4-digit set is frozen, name new ones YYYYMMDDHHMM_slug.sql", legacy, legacyMigrations)
	}
}

func TestMigrateFreshInstall(t *testing.T) {
	t.Parallel()
	db, _ := rawDB(t)
	files, _ := readMigrations(migrationFiles())
	applied, err := db.migrate(migrationFiles())
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != len(files) {
		t.Fatalf("applied %d of %d", len(applied), len(files))
	}
	rec := recorded(t, db)
	for _, f := range files {
		if rec[f.name] != f.checksum {
			t.Errorf("%s recorded %q, want %q", f.name, rec[f.name], f.checksum)
		}
	}
	if v := userVersion(t, db); v != len(files) {
		t.Fatalf("user_version %d, want %d", v, len(files))
	}
	if again, err := db.migrate(migrationFiles()); err != nil || len(again) != 0 {
		t.Fatalf("second run applied %v, %v", again, err)
	}
}

// A real schema-36 database (built by the positional migrator) upgrades without re-running anything.
func TestMigrateUpgradeFromSchema36(t *testing.T) {
	t.Parallel()
	db, path := rawDB(t)
	legacyMigrate(t, db, legacyFiles(t))
	if v := userVersion(t, db); v != legacyMigrations {
		t.Fatalf("legacy migrator left user_version %d", v)
	}
	ctx := context.Background()
	p, err := db.CreateProject(ctx, Project{Name: "kept"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT 1 FROM schema_migrations`); err == nil {
		t.Fatal("the legacy migrator must not know schema_migrations")
	}
	db.Close()

	db, err = openRaw(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	applied, err := db.migrate(migrationFiles())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range applied {
		if isLegacyMigration(n) {
			t.Fatalf("re-applied %s (applied %v)", n, applied)
		}
	}
	rec := recorded(t, db)
	files, _ := readMigrations(migrationFiles())
	if len(rec) != len(files) {
		t.Fatalf("%d recorded, want %d", len(rec), len(files))
	}
	if v := userVersion(t, db); v != len(files) {
		t.Fatalf("user_version %d, want %d", v, len(files))
	}
	if got, err := db.GetProject(ctx, p.ID); err != nil || got.Name != "kept" {
		t.Fatalf("data lost: %+v %v", got, err)
	}
	// and the normal Open is happy with it
	db.Close()
	db2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	db2.Close()
}

// Two branches each add a dated migration; a node that ran either branch first converges on the merge.
func TestMigrateBranchesConvergeInAnyOrder(t *testing.T) {
	t.Parallel()
	base := legacyFiles(t)
	a := map[string]string{"202612301000_branch_a.sql": `CREATE TABLE branch_a (id TEXT PRIMARY KEY);`}
	b := map[string]string{"202612301100_branch_b.sql": `ALTER TABLE project ADD COLUMN branch_b TEXT NOT NULL DEFAULT '';`}
	merged := with(with(base, a), b)

	run := func(first fstest.MapFS) *DB {
		db, _ := rawDB(t)
		legacyMigrate(t, db, base) // both start from a schema-36 node
		if _, err := db.migrate(first); err != nil {
			t.Fatal(err)
		}
		applied, err := db.migrate(merged)
		if err != nil {
			t.Fatal(err)
		}
		if len(applied) != 1 {
			t.Fatalf("after merge applied %v, want the other branch's one migration", applied)
		}
		return db
	}
	ab, ba := run(with(base, a)), run(with(base, b)) // ba applies branch_a after branch_b: out of name order
	if da, db := schemaDump(t, ab), schemaDump(t, ba); da != db {
		t.Fatalf("schemas differ:\n%s\n---\n%s", da, db)
	}
	ra, rb := recorded(t, ab), recorded(t, ba)
	if len(ra) != legacyMigrations+2 || fmt.Sprint(ra) != fmt.Sprint(rb) {
		t.Fatalf("recorded differ: %v vs %v", ra, rb)
	}
	if userVersion(t, ab) != legacyMigrations+2 || userVersion(t, ba) != legacyMigrations+2 {
		t.Fatal("user_version must count the applied migrations")
	}
}

func TestMigrateDetectsEditedMigration(t *testing.T) {
	t.Parallel()
	base := legacyFiles(t)
	a := map[string]string{"202612301000_branch_a.sql": `CREATE TABLE branch_a (id TEXT PRIMARY KEY);`}
	db, _ := rawDB(t)
	if _, err := db.migrate(with(base, a)); err != nil {
		t.Fatal(err)
	}
	edited := with(base, map[string]string{"202612301000_branch_a.sql": `CREATE TABLE branch_a (id TEXT PRIMARY KEY, x TEXT);`})
	if _, err := db.migrate(edited); err == nil || !strings.Contains(err.Error(), "202612301000_branch_a.sql") || !strings.Contains(err.Error(), "edited") {
		t.Fatalf("edited dated migration: %v", err)
	}
	legacy := with(with(base, a), map[string]string{"0001_init.sql": string(base["0001_init.sql"].Data) + "\n-- tweak\n"})
	if _, err := db.migrate(legacy); err == nil || !strings.Contains(err.Error(), "0001_init.sql") {
		t.Fatalf("edited legacy migration: %v", err)
	}
	// a recorded migration whose file is gone is only a warning
	if applied, err := db.migrate(base); err != nil || len(applied) != 0 {
		t.Fatalf("missing file: %v %v", applied, err)
	}
}

// A positional database from a build with more numbered migrations than this one must not be guessed at.
func TestMigrateRefusesNewerPositionalVersion(t *testing.T) {
	t.Parallel()
	db, _ := rawDB(t)
	if _, err := db.Exec(`PRAGMA user_version = 40`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.migrate(migrationFiles()); err == nil || !strings.Contains(err.Error(), "40") {
		t.Fatalf("want a newer-version error, got %v", err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='schema_migrations'`).Scan(&n)
	if n != 0 {
		t.Fatal("a refused carry-over must leave nothing behind")
	}
}
