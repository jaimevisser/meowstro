package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestRemoveOwnedRefusesPathsOutsideRoot(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "work")
	outside := filepath.Join(base, "keep")
	inside := filepath.Join(root, "p1")
	for _, d := range []string{inside, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	refused := []struct{ root, dir string }{
		{root, ""},
		{root, "relative/x"},
		{root, root},
		{root, root + "/."},
		{root, filepath.Join(root, "..", "keep")},
		{root, outside},
		{root, filepath.Join(root, "..")},
		{"", inside},
		{"relative-root", filepath.Join("relative-root", "x")},
	}
	for _, c := range refused {
		if err := removeOwned(c.root, c.dir); err == nil {
			t.Errorf("removeOwned(%q, %q) should be refused", c.root, c.dir)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("a refused path was removed: %v", err)
	}
	if err := removeOwned(root, inside); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Fatalf("owned dir not removed: %v", err)
	}
}

func TestDeleteProjectRefusesBadIDs(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	for _, id := range []string{"", ".", "..", "../x", "a/b"} {
		if err := m.DeleteProject(context.Background(), id); err != store.ErrNotFound {
			t.Errorf("DeleteProject(%q) = %v, want not found", id, err)
		}
	}
}
