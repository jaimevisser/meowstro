package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
)

// SyncProject on a project with a git upstream: the replica's unpushed main and local-only branches survive, a
// behind branch is fast-forwarded, and a replica made with the old mirror refspec is migrated at node start.
func TestSyncProjectKeepsLocalWork(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitx.Run(ctx, dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	up := filepath.Join(t.TempDir(), "up.git")
	if err := gitx.InitBare(ctx, up, "main"); err != nil {
		t.Fatal(err)
	}
	p, err := m.CreateProject(ctx, "sync-me", "git", up)
	if err != nil {
		t.Fatal(err)
	}
	repo := p.Replicas[0].RepoPath
	if got := git(repo, "config", "--get-all", "remote.origin.fetch"); got != gitx.SafeFetchRefspec {
		t.Fatalf("new clone refspec %q", got)
	}

	// local work: a landed main and a local-only agent branch
	wt := filepath.Join(t.TempDir(), "wt")
	git(repo, "worktree", "add", wt, "main")
	os.WriteFile(filepath.Join(wt, "landed.txt"), []byte("x\n"), 0o644)
	if ok, err := gitx.Commit(ctx, wt, "landed"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	git(repo, "worktree", "remove", "--force", wt)
	git(repo, "branch", "agent/local-only", "main")
	main, agent := git(repo, "rev-parse", "main"), git(repo, "rev-parse", "agent/local-only")

	// upstream moves another branch ahead of the replica's copy of it
	git(repo, "branch", "release", "refs/remotes/origin/main")
	git(repo, "push", up, "refs/remotes/origin/main:refs/heads/release")
	work := filepath.Join(t.TempDir(), "work")
	git("", "clone", up, work)
	git(work, "checkout", "release")
	os.WriteFile(filepath.Join(work, "r.txt"), []byte("r\n"), 0o644)
	if ok, err := gitx.Commit(ctx, work, "r"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	git(work, "push", "origin", "release")

	// make the replica look old: mirror refspec
	git(repo, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	m.migrateFetchRefspecs(ctx)
	if got := git(repo, "config", "--get-all", "remote.origin.fetch"); got != gitx.SafeFetchRefspec {
		t.Fatalf("migration left %q", got)
	}

	res, err := m.SyncProjectReport(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if git(repo, "rev-parse", "main") != main || git(repo, "rev-parse", "agent/local-only") != agent {
		t.Fatal("sync rewrote or deleted local work")
	}
	if git(repo, "rev-parse", "release") != git(up, "rev-parse", "release") {
		t.Fatal("behind branch not fast-forwarded")
	}
	if !strings.Contains(res.Summary(), "kept, ahead of upstream: main") || !strings.Contains(res.Summary(), "fast-forwarded: release") {
		t.Fatalf("summary %q", res.Summary())
	}
}
