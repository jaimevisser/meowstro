package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMergeMoveDirNeverOverwrites(t *testing.T) {
	t.Parallel()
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

func TestProviderMemoryDirKeysOnGitCommonRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e.x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e.x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	bare, wt1, wt2, plain, scratch := filepath.Join(root, "repos", "p.git"), filepath.Join(root, "work", "p", "a"), filepath.Join(root, "work", "p", "b"), filepath.Join(root, "plain"), filepath.Join(root, "scratch", "x")
	os.MkdirAll(filepath.Dir(bare), 0o755)
	run(root, "init", "-q", "--bare", "-b", "main", bare)
	seed := filepath.Join(root, "seed")
	run(root, "init", "-q", "-b", "main", seed)
	run(seed, "commit", "-q", "--allow-empty", "-m", "init")
	run(seed, "push", "-q", bare, "main")
	run(bare, "worktree", "add", "-q", "-b", "ba", wt1, "main")
	run(bare, "worktree", "add", "-q", "-b", "bb", wt2, "main")
	run(root, "init", "-q", plain)
	os.MkdirAll(scratch, 0o755)

	const home = "/h"
	resolved := func(p string) string { r, _ := filepath.EvalSymlinks(p); return r } // git reports real paths
	key := func(p string) string {
		return filepath.Join(home, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(p), "memory")
	}
	want := key(resolved(bare))
	if got := providerMemoryDir("claude-headless", home, wt1); got != want {
		t.Fatalf("worktree memory dir %q, want %q", got, want)
	}
	if got := providerMemoryDir("claude-headless", home, wt2); got != want {
		t.Fatalf("all worktrees share it: %q", got)
	}
	if got := providerMemoryDir("claude-headless", home, plain); got != key(plain) {
		t.Fatalf("plain checkout: %q", got)
	}
	if got := providerMemoryDir("claude-headless", home, scratch); got != key(scratch) {
		t.Fatalf("non-git folder: %q", got)
	}
	if got := providerSessionDir("claude-headless", home, wt1); got != filepath.Dir(key(wt1)) {
		t.Fatalf("sessions stay keyed by cwd: %q", got)
	}
	if providerMemoryDir("copilot-cli", home, wt1) != "" {
		t.Fatal("unknown provider")
	}
}
