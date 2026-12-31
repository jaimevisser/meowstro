// Package storetest opens test databases fast. Migrating a new database runs every migration, which takes most of
// a second under -race; Open migrates one template per test binary and copies it to each new path instead.
package storetest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

var (
	once     sync.Once
	template []byte
	tmplErr  error
)

// Open is store.Open for tests: a path that does not exist yet starts as a copy of a freshly migrated database
// (the same state store.Open would create); an existing one is opened as is.
func Open(path string) (*store.DB, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		once.Do(build)
		if tmplErr != nil {
			return nil, tmplErr
		}
		if err := os.WriteFile(path, template, 0o600); err != nil {
			return nil, err
		}
	}
	return store.Open(path)
}

func build() {
	dir, err := os.MkdirTemp("", "meowstro-storetest-")
	if err != nil {
		tmplErr = err
		return
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "template.db")
	db, err := store.Open(p)
	if err != nil {
		tmplErr = err
		return
	}
	if err := db.Close(); err != nil { // checkpoints the WAL into the main file
		tmplErr = err
		return
	}
	template, tmplErr = os.ReadFile(p)
}
