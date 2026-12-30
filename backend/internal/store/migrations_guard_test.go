package store

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// migrate() applies files by sort POSITION (compared with PRAGMA user_version), not by the
// number in the name, so the files must be numbered 0001..N with no gap or duplicate.
func TestMigrationFilesAreContiguous(t *testing.T) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for i, name := range names {
		if want := fmt.Sprintf("%04d_", i+1); !strings.HasPrefix(name, want) {
			t.Fatalf("migration #%d is %q, want prefix %q (contiguous, no gaps)", i+1, name, want)
		}
	}
}
