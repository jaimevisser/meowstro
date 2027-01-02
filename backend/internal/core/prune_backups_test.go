package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/deploy"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

func seedBackups(t *testing.T, dir string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		p := filepath.Join(dir, "meowstro.db.pre-"+string(rune('a'+i))+".bak")
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-time.Duration(i) * time.Hour)
		os.Chtimes(p, mt, mt)
	}
	os.WriteFile(filepath.Join(dir, "meowstro.db.pre-a.bak-wal"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "meowstro.db.pre-zz.bak-shm"), []byte("x"), 0o644)
}

func countBackups(t *testing.T, dir string) int {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "meowstro.db.pre-*"))
	return len(m)
}

func TestCleanStartPrunesBackups(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	seedBackups(t, dir, 6)
	if err := db.SetSetting(t.Context(), deploy.BackupKeepKey, "2"); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{DataDir: dir, NodeName: "test", Version: "test"}, db, events.New(db)); err != nil {
		t.Fatal(err)
	}
	// 2 kept + a.bak-wal (companion of a kept one); the orphan -shm is gone
	if n := countBackups(t, dir); n != 3 {
		t.Errorf("%d backup files left, want 3", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "m.db")); err != nil {
		t.Errorf("live db: %v", err)
	}
}

func TestFailedStartKeepsBackups(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	seedBackups(t, dir, 6)
	before := countBackups(t, dir)
	if err := os.Mkdir(filepath.Join(dir, "node.key"), 0o755); err != nil { // loadKey fails
		t.Fatal(err)
	}
	if _, err := New(Config{DataDir: dir, NodeName: "test", Version: "test"}, db, events.New(db)); err == nil {
		t.Fatal("start should fail")
	}
	if n := countBackups(t, dir); n != before {
		t.Errorf("%d backup files, had %d: a failed start must not prune", n, before)
	}
}
