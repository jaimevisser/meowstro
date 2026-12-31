package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A plain `git push origin` from a worktree of a guarded replica must fail without touching the upstream;
// the node's PushOrigin still publishes, and fetching from origin keeps working.
func TestGuardPush(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	up := filepath.Join(dir, "upstream.git")
	if err := InitBare(ctx, up, "main"); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "replica.git")
	if err := CloneBare(ctx, up, repo, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := GuardPush(ctx, repo); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := Run(ctx, repo, "config", "--get-all", "remote.origin.pushurl"); v != BlockedPushURL {
		t.Fatalf("pushurl %q", v)
	}
	wt := filepath.Join(dir, "wt")
	if _, err := AddWorktree(ctx, repo, wt, "agent/x", "main"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("a\n"), 0o644)
	if ok, err := Commit(ctx, wt, "add a"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	upHas := func(ref string) bool { _, err := Run(ctx, up, "rev-parse", "--verify", "-q", ref); return err == nil }

	for _, args := range [][]string{{"push", "origin", "agent/x"}, {"push", "-u", "origin", "HEAD"}, {"push", "origin", "HEAD:main"}} {
		_, err := Run(ctx, wt, args...)
		if err == nil || !strings.Contains(err.Error(), "push_branch") {
			t.Fatalf("%v was not refused: %v", args, err)
		}
	}
	if upHas("refs/heads/agent/x") {
		t.Fatal("guarded push reached the upstream")
	}

	if err := PushOrigin(ctx, wt, "agent/x", "agent/x"); err != nil {
		t.Fatal(err)
	}
	if !upHas("refs/heads/agent/x") {
		t.Fatal("PushOrigin did not publish")
	}
	// tracking names origin, never the URL, so a later plain push still meets the guard
	if r, _ := Run(ctx, wt, "config", "--get", "branch.agent/x.remote"); r != "origin" {
		t.Fatalf("branch remote %q", r)
	}
	if _, err := Run(ctx, wt, "push"); err == nil {
		t.Fatal("plain push after PushOrigin was not refused")
	}
	// flags pass through (force-with-lease delete-style refspec)
	if err := PushOrigin(ctx, wt, "", ":refs/heads/agent/x"); err != nil || upHas("refs/heads/agent/x") {
		t.Fatalf("delete via PushOrigin: %v", err)
	}
	if _, err := Fetch(ctx, repo); err != nil {
		t.Fatalf("fetch through a guarded origin: %v", err)
	}

	// a real pushurl the replica had is kept and used by PushOrigin
	up2 := filepath.Join(dir, "push-target.git")
	if err := InitBare(ctx, up2, "main"); err != nil {
		t.Fatal(err)
	}
	repo2 := filepath.Join(dir, "replica2.git")
	if err := CloneBare(ctx, up, repo2, nil); err != nil {
		t.Fatal(err)
	}
	Run(ctx, repo2, "config", "remote.origin.pushurl", up2)
	if err := GuardPush(ctx, repo2); err != nil {
		t.Fatal(err)
	}
	if u, _ := PushURL(ctx, repo2); u != up2 {
		t.Fatalf("saved pushurl %q", u)
	}
	if err := PushOrigin(ctx, repo2, "", "main:refs/heads/copied"); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, up2, "rev-parse", "--verify", "-q", "refs/heads/copied"); err != nil {
		t.Fatal("push did not go to the saved pushurl")
	}

	// a replica without origin is left alone
	local := filepath.Join(dir, "local.git")
	InitBare(ctx, local, "main")
	if err := GuardPush(ctx, local); err != nil {
		t.Fatal(err)
	}
	if v, _ := Run(ctx, local, "config", "--get", "remote.origin.pushurl"); v != "" {
		t.Fatalf("guard without origin: %q", v)
	}
}
