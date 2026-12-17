package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMergeMoveDirNeverOverwrites(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "old"), filepath.Join(root, "new")
	w := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w(filepath.Join(src, "memory", "a.md"), "old a")
	w(filepath.Join(src, "memory", "MEMORY.md"), "old index")
	w(filepath.Join(src, "sess.jsonl"), "session")
	w(filepath.Join(dst, "memory", "MEMORY.md"), "new index")
	if err := mergeMoveDir(src, dst); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	if read(filepath.Join(dst, "memory", "a.md")) != "old a" || read(filepath.Join(dst, "sess.jsonl")) != "session" {
		t.Fatal("files were not moved")
	}
	if read(filepath.Join(dst, "memory", "MEMORY.md")) != "new index" {
		t.Fatal("an existing file was overwritten")
	}
	if read(filepath.Join(src, "memory", "MEMORY.md")) != "old index" { // the clash stays behind, nothing is lost
		t.Fatal("the conflicting source file must stay")
	}
	if _, err := os.Stat(filepath.Join(src, "sess.jsonl")); err == nil {
		t.Fatal("a moved file must leave the source")
	}
	if err := mergeMoveDir(filepath.Join(root, "missing"), dst); err != nil {
		t.Fatalf("missing source: %v", err)
	}
	// once everything is moved the empty source folders go
	w(filepath.Join(root, "s2", "x", "f"), "1")
	if err := mergeMoveDir(filepath.Join(root, "s2"), filepath.Join(root, "d2")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "s2")); err == nil {
		t.Fatal("empty source left behind")
	}
}
