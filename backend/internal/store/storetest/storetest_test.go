package storetest

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenCopiesAMigratedTemplate(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetSetting(ctx, "k", "a"); err != nil {
		t.Fatal(err)
	}
	a.Close()
	b, err := Open(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := b.GetSetting(ctx, "k"); err == nil {
		t.Fatal("a copy shares state with another database")
	}
	again, err := Open(filepath.Join(dir, "a.db")) // an existing file is opened, not replaced
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if v, err := again.GetSetting(ctx, "k"); err != nil || v != "a" {
		t.Fatalf("reopened: %q %v", v, err)
	}
}
