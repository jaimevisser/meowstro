package api_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// A kitten's worktree shares the replica's origin (the upstream). A plain `git push origin` from it must be
// refused so nothing is published by accident; push_branch still publishes.
func TestWorktreePushGuard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	up := filepath.Join(t.TempDir(), "upstream.git")
	if err := gitx.InitBare(ctx, up, "main"); err != nil {
		t.Fatal(err)
	}
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · guard"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "guarded", "upstream_kind": "git", "upstream_url": up}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &ag)
	if ag.WorktreePath == "" {
		t.Fatalf("agent %+v", ag)
	}
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", ag.WorktreePath, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		return string(out), err
	}
	os.WriteFile(filepath.Join(ag.WorktreePath, "a.txt"), []byte("a\n"), 0o644)
	if out, err := git("add", "-A"); err != nil {
		t.Fatal(out)
	}
	if out, err := git("commit", "-m", "feat: a"); err != nil {
		t.Fatal(out)
	}
	onUpstream := func(ref string) bool {
		return exec.Command("git", "-C", up, "rev-parse", "--verify", "-q", ref).Run() == nil
	}
	for _, args := range [][]string{{"push", "origin", ag.Branch}, {"push", "origin", "HEAD:main"}} {
		if out, err := git(args...); err == nil || !strings.Contains(out, "push_branch") {
			t.Fatalf("git %v was not refused: %v %s", args, err, out)
		}
	}
	if onUpstream("refs/heads/" + ag.Branch) {
		t.Fatal("plain push reached the upstream")
	}
	if out, err := git("fetch", "origin"); err != nil {
		t.Fatalf("fetch must still work: %s", out)
	}

	eventually(t, "agent idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "idle"
	})
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "tool push_branch {}"}, nil)
	eventually(t, "push_branch published", func() bool { return onUpstream("refs/heads/" + ag.Branch) })
	if out, err := git("push"); err == nil {
		t.Fatalf("plain push after push_branch was not refused: %s", out)
	}
}
