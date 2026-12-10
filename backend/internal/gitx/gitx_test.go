package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeLifecycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	repo := filepath.Join(dir, "r.git")
	if err := InitBare(ctx, repo, "main"); err != nil {
		t.Fatal(err)
	}
	if DefaultBranch(ctx, repo) != "main" {
		t.Fatal("default branch")
	}
	wt := filepath.Join(dir, "wt")
	base, err := AddWorktree(ctx, repo, wt, "agent/x", "main")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("one\ntwo\n"), 0o644)
	files, err := Changes(ctx, wt, base)
	if err != nil || len(files) != 1 || files[0].Path != "a.txt" || files[0].Added != 2 {
		t.Fatalf("changes %+v %v", files, err)
	}
	d, _ := Diff(ctx, wt, base, "a.txt")
	if !strings.Contains(d, "+one") {
		t.Fatalf("diff %q", d)
	}
	if ok, err := Commit(ctx, wt, "add a"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("one\ntwo\nthree\n"), 0o644)
	files, _ = Changes(ctx, wt, base)
	if len(files) != 1 || files[0].Added != 3 || files[0].Status != "A" {
		t.Fatalf("after commit %+v", files)
	}
	Commit(ctx, wt, "more")
	if err := Merge(ctx, repo, "main", "agent/x"); err != nil {
		t.Fatal(err)
	}
	out, _ := Run(ctx, repo, "show", "main:a.txt")
	if !strings.Contains(out, "three") {
		t.Fatalf("merge result %q", out)
	}
	if err := RemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatal(err)
	}
}
