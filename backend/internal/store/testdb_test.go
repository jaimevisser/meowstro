package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// The in-package twin of storetest.Open (which this package cannot import): migrating a new database runs every
// migration, most of a second under -race, so the tests migrate one template per test binary (with the real Open)
// and copy it to each new path.
var (
	tmplOnce  sync.Once
	tmplBytes []byte
	tmplErr   error
)

// openTest is Open for tests: a path that does not exist yet starts as a copy of a freshly migrated database (the
// state Open would create there); an existing one is opened as is, so reopening a test database runs Open as usual.
func openTest(path string) (*DB, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		tmplOnce.Do(buildTemplate)
		if tmplErr != nil {
			return nil, tmplErr
		}
		if err := os.WriteFile(path, tmplBytes, 0o600); err != nil {
			return nil, err
		}
	}
	return Open(path)
}

func buildTemplate() {
	dir, err := os.MkdirTemp("", "meowstro-store-template-")
	if err != nil {
		tmplErr = err
		return
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "template.db")
	db, err := Open(p)
	if err != nil {
		tmplErr = err
		return
	}
	if err := db.Close(); err != nil { // checkpoints the WAL into the main file
		tmplErr = err
		return
	}
	tmplBytes, tmplErr = os.ReadFile(p)
}
