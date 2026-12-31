package gitx

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// syncEnv is an upstream, a bare replica cloned from it, and a scratch clone to make upstream commits with.
type syncEnv struct {
	t           *testing.T
	ctx         context.Context
	up, replica string
	work        string
}

func newSyncEnv(t *testing.T) *syncEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	e := &syncEnv{t: t, ctx: ctx, up: filepath.Join(dir, "upstream.git"), replica: filepath.Join(dir, "replica.git"), work: filepath.Join(dir, "work")}
	if err := InitBare(ctx, e.up, "main"); err != nil {
		t.Fatal(err)
	}
	if err := CloneBare(ctx, e.up, e.replica, nil); err != nil {
		t.Fatal(err)
	}
	e.git(dir, "clone", e.up, e.work)
	return e
}

func (e *syncEnv) git(dir string, args ...string) string {
	e.t.Helper()
	out, err := Run(e.ctx, dir, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// upCommit commits a file on branch in upstream (the branch is created from main when it does not exist yet).
func (e *syncEnv) upCommit(branch, file string) {
	e.t.Helper()
	e.git(e.work, "fetch", "origin")
	if _, err := Run(e.ctx, e.work, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+branch); err == nil {
		e.git(e.work, "checkout", "-B", branch, "origin/"+branch)
	} else {
		e.git(e.work, "checkout", "-B", branch, "origin/main")
	}
	os.WriteFile(filepath.Join(e.work, file), []byte(file+"\n"), 0o644)
	if ok, err := Commit(e.ctx, e.work, "add "+file); !ok || err != nil {
		e.t.Fatal(ok, err)
	}
	e.git(e.work, "push", "origin", branch)
}

// localCommit commits a file on a local branch of the replica through a temporary worktree (created if missing).
func (e *syncEnv) localCommit(branch, file string) {
	e.t.Helper()
	wt := filepath.Join(e.t.TempDir(), "wt")
	if _, err := Run(e.ctx, e.replica, "rev-parse", "--verify", "-q", "refs/heads/"+branch); err != nil {
		e.git(e.replica, "branch", branch, "main")
	}
	e.git(e.replica, "worktree", "add", wt, branch)
	os.WriteFile(filepath.Join(wt, file), []byte(file+"\n"), 0o644)
	if ok, err := Commit(e.ctx, wt, "add "+file); !ok || err != nil {
		e.t.Fatal(ok, err)
	}
	e.git(e.replica, "worktree", "remove", "--force", wt)
}

func (e *syncEnv) head(repo, ref string) string {
	e.t.Helper()
	out, err := Run(e.ctx, repo, "rev-parse", "--verify", "-q", ref)
	if err != nil {
		return ""
	}
	return out
}

func (e *syncEnv) fetch() SyncResult {
	e.t.Helper()
	res, err := Fetch(e.ctx, e.replica)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func TestFetchKeepsLocalMainAhead(t *testing.T) {
	e := newSyncEnv(t)
	e.localCommit("main", "landed.txt") // landed, never pushed
	want := e.head(e.replica, "refs/heads/main")
	e.upCommit("other", "o.txt")
	res := e.fetch()
	if got := e.head(e.replica, "refs/heads/main"); got != want {
		t.Fatalf("local main was reset: %s, want %s", got, want)
	}
	if !reflect.DeepEqual(res.Ahead, []string{"main"}) || res.Summary() == "" {
		t.Fatalf("ahead not reported: %+v", res)
	}
	if e.head(e.replica, "refs/remotes/origin/other") != e.head(e.up, "refs/heads/other") {
		t.Fatal("origin/other not fetched")
	}
}

func TestFetchKeepsLocalOnlyBranch(t *testing.T) {
	e := newSyncEnv(t)
	e.localCommit("agent/x", "x.txt")
	want := e.head(e.replica, "refs/heads/agent/x")
	e.upCommit("main", "m.txt")
	e.fetch()
	if got := e.head(e.replica, "refs/heads/agent/x"); got != want {
		t.Fatalf("local-only branch lost or moved: %q, want %q", got, want)
	}
	// a second run, and a plain `git fetch origin` in a worktree, are as harmless
	e.fetch()
	wt := filepath.Join(t.TempDir(), "wt")
	e.git(e.replica, "worktree", "add", "--detach", wt, "main")
	e.git(wt, "fetch", "--prune", "origin")
	if got := e.head(e.replica, "refs/heads/agent/x"); got != want {
		t.Fatalf("plain git fetch --prune removed the branch: %q", got)
	}
}

func TestFetchFastForwardsBehindBranch(t *testing.T) {
	e := newSyncEnv(t)
	e.upCommit("main", "m.txt")
	res := e.fetch()
	if got, want := e.head(e.replica, "refs/heads/main"), e.head(e.up, "refs/heads/main"); got != want {
		t.Fatalf("main %s, want %s", got, want)
	}
	if !reflect.DeepEqual(res.FastForwarded, []string{"main"}) {
		t.Fatalf("%+v", res)
	}
	if res2 := e.fetch(); res2.Summary() != "" { // level now
		t.Fatalf("second sync: %+v", res2)
	}
}

func TestFetchLeavesDivergedBranch(t *testing.T) {
	e := newSyncEnv(t)
	e.localCommit("main", "local.txt")
	want := e.head(e.replica, "refs/heads/main")
	e.upCommit("main", "up.txt")
	res := e.fetch()
	if got := e.head(e.replica, "refs/heads/main"); got != want {
		t.Fatalf("diverged main was touched: %s, want %s", got, want)
	}
	if !reflect.DeepEqual(res.Diverged, []string{"main"}) {
		t.Fatalf("%+v", res)
	}
	if e.head(e.replica, "refs/remotes/origin/main") != e.head(e.up, "refs/heads/main") {
		t.Fatal("origin/main not fetched")
	}
}

func TestFetchSkipsBranchCheckedOutInWorktree(t *testing.T) {
	e := newSyncEnv(t)
	e.git(e.replica, "branch", "feat", "main")
	wt := filepath.Join(t.TempDir(), "wt")
	e.git(e.replica, "worktree", "add", wt, "feat")
	before := e.head(e.replica, "refs/heads/feat")
	e.upCommit("feat", "f.txt")
	res := e.fetch()
	if e.head(e.replica, "refs/heads/feat") != before || !reflect.DeepEqual(res.CheckedOut, []string{"feat"}) {
		t.Fatalf("%+v", res)
	}
}

func TestFetchDoesNotResurrectDeletedLocalBranch(t *testing.T) {
	e := newSyncEnv(t)
	e.upCommit("agent/done", "d.txt") // pushed earlier; the local branch was deleted after the merge
	e.fetch()
	if e.head(e.replica, "refs/heads/agent/done") != "" {
		t.Fatal("an upstream-only branch was created locally")
	}
	if e.head(e.replica, "refs/remotes/origin/agent/done") == "" {
		t.Fatal("origin/agent/done missing")
	}
}

func TestFetchPrunesOnlyRemoteRefs(t *testing.T) {
	e := newSyncEnv(t)
	e.upCommit("gone", "g.txt")
	e.git(e.replica, "branch", "gone", "refs/heads/main") // a local branch with the same name
	e.fetch()
	e.git(e.up, "branch", "-D", "gone")
	e.fetch()
	if e.head(e.replica, "refs/remotes/origin/gone") != "" {
		t.Fatal("deleted upstream branch not pruned from origin/*")
	}
	if e.head(e.replica, "refs/heads/gone") == "" {
		t.Fatal("prune deleted a local branch")
	}
}

func TestEnsureFetchRefspecMigratesOldReplica(t *testing.T) {
	e := newSyncEnv(t)
	e.localCommit("main", "landed.txt")
	e.localCommit("agent/x", "x.txt")
	// an old replica: mirror refspec, branches and origin refs as they were
	e.git(e.replica, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	snap := func() string { return e.git(e.replica, "for-each-ref", "--format=%(refname) %(objectname)") }
	before := snap()
	for i := 0; i < 2; i++ { // idempotent
		if err := EnsureFetchRefspec(e.ctx, e.replica); err != nil {
			t.Fatal(err)
		}
		if got := e.git(e.replica, "config", "--get-all", "remote.origin.fetch"); got != SafeFetchRefspec {
			t.Fatalf("refspec %q", got)
		}
		if snap() != before {
			t.Fatal("the migration touched refs")
		}
	}
	// no remote.origin.fetch at all (git clone --bare leaves none) gets it too
	e.git(e.replica, "config", "--unset-all", "remote.origin.fetch")
	if err := EnsureFetchRefspec(e.ctx, e.replica); err != nil {
		t.Fatal(err)
	}
	if got := e.git(e.replica, "config", "--get-all", "remote.origin.fetch"); got != SafeFetchRefspec {
		t.Fatalf("refspec %q", got)
	}
	// and now a plain fetch in the replica keeps the unpushed work
	main := e.head(e.replica, "refs/heads/main")
	e.git(e.replica, "fetch", "--prune", "origin")
	if e.head(e.replica, "refs/heads/main") != main || e.head(e.replica, "refs/heads/agent/x") == "" {
		t.Fatal("plain fetch after migration lost local work")
	}
}

func TestEnsureFetchRefspecNoOriginIsNoop(t *testing.T) {
	ctx := context.Background()
	repo := filepath.Join(t.TempDir(), "r.git")
	if err := InitBare(ctx, repo, "main"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureFetchRefspec(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if v, _ := Run(ctx, repo, "config", "--get-all", "remote.origin.fetch"); v != "" {
		t.Fatalf("a replica without origin got %q", v)
	}
	if res, err := Fetch(ctx, repo); err != nil || res.Summary() != "" {
		t.Fatal(res, err)
	}
}

func TestCloneBareUsesSafeRefspecAndSeedsOrigin(t *testing.T) {
	e := newSyncEnv(t)
	if got := e.git(e.replica, "config", "--get-all", "remote.origin.fetch"); got != SafeFetchRefspec {
		t.Fatalf("refspec %q", got)
	}
	if e.head(e.replica, "refs/remotes/origin/main") != e.head(e.replica, "refs/heads/main") {
		t.Fatal("origin/main not seeded")
	}
}

func TestAddWorktreeFromUpstreamOnlyBranch(t *testing.T) {
	e := newSyncEnv(t)
	e.upCommit("release", "r.txt")
	e.fetch()
	wt := filepath.Join(t.TempDir(), "wt")
	sha, err := AddWorktree(e.ctx, e.replica, wt, "agent/y", "release")
	if err != nil || sha != e.head(e.up, "refs/heads/release") {
		t.Fatal(sha, err)
	}
}
