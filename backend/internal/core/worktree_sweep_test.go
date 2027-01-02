package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

type sweepFixture struct {
	t    *testing.T
	m    *Manager
	clk  *clock.Fake
	ctx  context.Context
	data string
	repo string
	proj store.Project
	acc  store.Account
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e.x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e.x")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newSweepFixture(t *testing.T) *sweepFixture {
	t.Helper()
	data := t.TempDir()
	db, err := storetest.Open(filepath.Join(data, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Now())
	m, err := New(Config{DataDir: data, NodeName: "test", Version: "test", Clock: clk, DockerProbe: noDocker}, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.Close()
		m.wts.mu.Lock() // an in-flight sweep finishes before the temp dir goes
		m.wts.mu.Unlock()
		db.Close()
	})
	ctx := context.Background()
	f := &sweepFixture{t: t, m: m, clk: clk, ctx: ctx, data: data, repo: filepath.Join(data, "repos", "p.git")}
	os.MkdirAll(filepath.Dir(f.repo), 0o755)
	gitT(t, data, "init", "-q", "--bare", "-b", "main", f.repo)
	seed := filepath.Join(t.TempDir(), "seed")
	gitT(t, data, "init", "-q", "-b", "main", seed)
	os.WriteFile(filepath.Join(seed, ".gitignore"), []byte("build/\n.dart_tool/\n.env\n"), 0o644)
	gitT(t, seed, "add", "-A")
	gitT(t, seed, "commit", "-q", "-m", "init")
	gitT(t, seed, "push", "-q", f.repo, "main")
	if f.proj, err = db.CreateProject(ctx, store.Project{Name: "p"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetReplica(ctx, f.proj.ID, m.NodeID, f.repo, true); err != nil {
		t.Fatal(err)
	}
	if f.acc, err = db.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"}); err != nil {
		t.Fatal(err)
	}
	return f
}

// cat makes a cat with a worktree at <data>/work/p/<name> on a new branch from main.
func (f *sweepFixture) cat(name, kind string) (store.Agent, string) {
	f.t.Helper()
	a, err := f.m.DB.CreateAgent(f.ctx, store.Agent{Name: name, Kind: kind, ProjectID: f.proj.ID, NodeID: f.m.NodeID, AccountID: f.acc.ID})
	if err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(f.data, "work", "p", strings.ToLower(name))
	branch := "agent/" + strings.ToLower(name)
	sha, err := gitx.AddWorktree(f.ctx, f.repo, path, branch, "main")
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.m.DB.CreateWorktree(f.ctx, store.Worktree{ProjectID: f.proj.ID, AgentID: a.ID, NodeID: f.m.NodeID, Path: path, Branch: branch, BaseRef: sha}); err != nil {
		f.t.Fatal(err)
	}
	return a, path
}

func (f *sweepFixture) commit(wt, file string) string {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(wt, file), []byte(file+"\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	gitT(f.t, wt, "add", "-A")
	gitT(f.t, wt, "commit", "-q", "-m", file)
	return gitT(f.t, wt, "rev-parse", "HEAD")
}

// land merges the worktree's HEAD into main with a --no-ff merge commit, like land_work.
func (f *sweepFixture) land(wt string) {
	f.t.Helper()
	head := gitT(f.t, wt, "rev-parse", "HEAD")
	tmp := filepath.Join(f.t.TempDir(), "land")
	gitT(f.t, f.repo, "worktree", "add", "-q", "--detach", tmp, "main")
	gitT(f.t, tmp, "merge", "-q", "--no-ff", "-m", "land", head)
	gitT(f.t, f.repo, "update-ref", "refs/heads/main", gitT(f.t, tmp, "rev-parse", "HEAD"))
	gitT(f.t, f.repo, "worktree", "remove", "--force", tmp)
}

func (f *sweepFixture) archive(a store.Agent) {
	f.t.Helper()
	if err := f.m.ArchiveAgent(f.ctx, a.ID); err != nil {
		f.t.Fatal(err)
	}
}

func (f *sweepFixture) reasons() map[string]WorktreeStatus {
	out := map[string]WorktreeStatus{}
	for _, s := range f.m.WorktreeReport(f.ctx).Worktrees {
		out[s.Path] = s
	}
	return out
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestWorktreeSweepRemovesOnlyMergedCleanArchivedIdle(t *testing.T) {
	t.Parallel()
	f := newSweepFixture(t)

	merged, mergedWT := f.cat("Merged", "agent") // landed, archived, clean, with an ignored build folder
	f.commit(mergedWT, "merged.txt")
	f.land(mergedWT)
	os.MkdirAll(filepath.Join(mergedWT, "build"), 0o755)
	os.WriteFile(filepath.Join(mergedWT, "build", "out.bin"), make([]byte, 4096), 0o644)
	os.MkdirAll(filepath.Join(mergedWT, "frontend", ".dart_tool"), 0o755)
	os.WriteFile(filepath.Join(mergedWT, "frontend", ".dart_tool", "cache"), []byte("c"), 0o644)
	os.WriteFile(filepath.Join(mergedWT, ".DS_Store"), []byte("c"), 0o644)
	f.archive(merged)

	secret, secretWT := f.cat("Secret", "agent") // merged and clean, but an ignored .env that git would delete
	f.commit(secretWT, "secret.txt")
	f.land(secretWT)
	os.WriteFile(filepath.Join(secretWT, ".env"), []byte("TOKEN=keep"), 0o600)
	f.archive(secret)

	nothing, nothingWT := f.cat("Nothing", "agent") // never committed: its branch is main's tip
	f.archive(nothing)

	unmerged, unmergedWT := f.cat("Unmerged", "agent")
	f.commit(unmergedWT, "unmerged.txt")
	f.archive(unmerged)

	dirty, dirtyWT := f.cat("Dirty", "agent") // merged, but an untracked file
	f.commit(dirtyWT, "dirty.txt")
	f.land(dirtyWT)
	os.WriteFile(filepath.Join(dirtyWT, "notes.md"), []byte("keep me"), 0o644)
	f.archive(dirty)

	modified, modifiedWT := f.cat("Modified", "agent") // merged, but a modified tracked file
	f.commit(modifiedWT, "mod.txt")
	f.land(modifiedWT)
	os.WriteFile(filepath.Join(modifiedWT, "mod.txt"), []byte("changed"), 0o644)
	f.archive(modified)

	detached, detachedWT := f.cat("Detached", "agent") // branch merged, but HEAD moved to an unmerged detached commit
	f.commit(detachedWT, "d1.txt")
	f.land(detachedWT)
	gitT(t, detachedWT, "checkout", "-q", "--detach")
	f.commit(detachedWT, "d2.txt")
	f.archive(detached)

	_, activeWT := f.cat("Active", "agent") // merged and clean, not archived
	f.land(activeWT)

	pv, pvWT := f.cat("Boss", "purrvisor") // a Purrvisor's worktree, even archived
	f.archive(pv)

	gone, goneWT := f.cat("Gone", "agent") // archived, folder deleted by hand
	f.archive(gone)
	os.RemoveAll(goneWT)

	stray := filepath.Join(f.data, "work", "p", "stray") // an orphan folder with no row
	os.MkdirAll(stray, 0o755)
	os.WriteFile(filepath.Join(stray, "file"), []byte("x"), 0o644)

	outside := filepath.Join(t.TempDir(), "elsewhere") // a worktree row outside <data>/work
	out, err := f.m.DB.CreateAgent(f.ctx, store.Agent{Name: "Out", Kind: "agent", ProjectID: f.proj.ID, NodeID: f.m.NodeID, AccountID: f.acc.ID})
	if err != nil {
		t.Fatal(err)
	}
	gitx.AddWorktree(f.ctx, f.repo, outside, "agent/out", "main")
	f.m.DB.CreateWorktree(f.ctx, store.Worktree{ProjectID: f.proj.ID, AgentID: out.ID, NodeID: f.m.NodeID, Path: outside, Branch: "agent/out"})
	f.archive(out)

	if r := f.reasons()[goneWT]; r.Reason != WorktreeMissing {
		t.Fatalf("a deleted folder is reported missing: %+v", r)
	}
	// inside the grace period nothing goes (the gone folder's row is forgotten and git's entry pruned)
	sw := f.m.SweepWorktrees(f.ctx)
	if len(sw.Removed) != 0 {
		t.Fatalf("nothing may be removed inside the grace period: %+v", sw.Removed)
	}
	r := f.reasons()
	if r[mergedWT].Reason != WorktreeGrace || r[nothingWT].Reason != WorktreeGrace {
		t.Fatalf("grace: %+v / %+v", r[mergedWT], r[nothingWT])
	}

	f.clk.Advance(25 * time.Hour)
	r = f.reasons()
	want := map[string]string{
		mergedWT: WorktreeEligible, nothingWT: WorktreeEligible, unmergedWT: WorktreeUnmerged, dirtyWT: WorktreeDirty,
		modifiedWT: WorktreeDirty, detachedWT: WorktreeUnmerged, activeWT: WorktreeActiveCat, pvWT: WorktreePurrvisor,
		stray: WorktreeOrphan, outside: WorktreeOutsideWork, secretWT: WorktreeIgnored,
	}
	for p, reason := range want {
		if r[p].Reason != reason {
			t.Errorf("%s: reason %q (%s), want %q", filepath.Base(p), r[p].Reason, r[p].Detail, reason)
		}
	}
	if r[mergedWT].Bytes < 4096 {
		t.Errorf("size should count the ignored build folder: %d", r[mergedWT].Bytes)
	}
	if !exists(mergedWT) {
		t.Fatal("a report must not remove anything")
	}

	sw = f.m.SweepWorktrees(f.ctx)
	if len(sw.Removed) != 2 || sw.BytesFreed < 4096 {
		t.Fatalf("expected Merged and Nothing removed: %+v", sw)
	}
	for _, p := range []string{mergedWT, nothingWT} {
		if exists(p) {
			t.Errorf("%s should be gone", p)
		}
	}
	if !strings.Contains(r[secretWT].Detail, ".env") {
		t.Errorf("ignored detail names the file: %q", r[secretWT].Detail)
	}
	for _, p := range []string{unmergedWT, dirtyWT, modifiedWT, detachedWT, activeWT, pvWT, stray, outside, secretWT} {
		if !exists(p) {
			t.Errorf("%s must be kept", p)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dirtyWT, "notes.md")); err != nil || string(b) != "keep me" {
		t.Fatal("the untracked file was touched")
	}
	wl := gitT(t, f.repo, "worktree", "list", "--porcelain")
	if strings.Contains(wl, "/merged\n") || strings.Contains(wl, "/gone\n") {
		t.Fatalf("git still lists removed/missing worktrees:\n%s", wl)
	}
	if gitT(t, f.repo, "rev-parse", "--verify", "refs/heads/agent/merged") == "" {
		t.Fatal("the merged branch is kept")
	}
	r = f.reasons()
	for _, p := range []string{mergedWT, nothingWT, goneWT} {
		if _, ok := r[p]; ok {
			t.Errorf("%s should no longer be reported: %+v", p, r[p])
		}
	}
	rep := f.m.WorktreeReport(f.ctx)
	if rep.LastSweep == nil || len(rep.LastSweep.Removed) != 2 || rep.GraceHours != 24 {
		t.Fatalf("report: %+v", rep)
	}
}

func TestWorktreeSweepGraceSettingAndActivity(t *testing.T) {
	t.Parallel()
	f := newSweepFixture(t)
	a, wt := f.cat("Late", "agent")
	f.archive(a)

	f.m.DB.SetSetting(f.ctx, WorktreeGraceKey, "0") // off: reported as eligible, never removed
	f.clk.Advance(48 * time.Hour)
	if sw := f.m.SweepWorktrees(f.ctx); len(sw.Removed) != 0 || !exists(wt) {
		t.Fatal("grace 0 turns removal off")
	}
	f.m.DB.SetSetting(f.ctx, WorktreeGraceKey, "72")
	if sw := f.m.SweepWorktrees(f.ctx); len(sw.Removed) != 0 {
		t.Fatal("72h grace not reached after 48h")
	}
	if r := f.reasons()[wt]; r.Reason != WorktreeGrace {
		t.Fatalf("reason %+v", r)
	}
	f.clk.Advance(25 * time.Hour)
	if sw := f.m.SweepWorktrees(f.ctx); len(sw.Removed) != 1 || exists(wt) {
		t.Fatalf("past 72h it goes: %+v", sw)
	}
}

func TestWorktreeSweepOrphanRowAndInsideDir(t *testing.T) {
	t.Parallel()
	f := newSweepFixture(t)
	// a worktree row whose agent row does not exist: reported, kept
	path := filepath.Join(f.data, "work", "p", "ghost")
	sha, err := gitx.AddWorktree(f.ctx, f.repo, path, "agent/ghost", "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.CreateWorktree(f.ctx, store.Worktree{ProjectID: f.proj.ID, NodeID: f.m.NodeID, Path: path, Branch: "agent/ghost", BaseRef: sha}); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(100 * time.Hour)
	f.m.SweepWorktrees(f.ctx)
	if r := f.reasons()[path]; r.Reason != WorktreeNoAgent || !exists(path) {
		t.Fatalf("no agent: %+v", r)
	}

	work := filepath.Join(f.data, "work")
	link := filepath.Join(work, "p", "link")
	os.Symlink(t.TempDir(), link)
	for _, p := range []string{work, filepath.Join(work, ".."), filepath.Join(work, "..", "repos"), link, link + "/x", "relative"} {
		if insideDir(work, p) {
			t.Errorf("insideDir(%q) should be false", p)
		}
	}
	if !insideDir(work, filepath.Join(work, "p", "x")) || !insideDir(work, filepath.Join(work, "p", "missing", "deeper")) {
		t.Error("paths inside work")
	}
}

func TestIsBuildCache(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{
		"frontend/build/": true, "frontend/.dart_tool/": true, "a/node_modules/": true, ".DS_Store": true, "x/y.log": true,
		"macos/Flutter/ephemeral/": true, ".env": false, "data/m.db": false, ".claude/settings.local.json": false,
		"build": false, // a file named build is not the cache folder
	} {
		if got := isBuildCache(p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
	if got := nonCacheIgnored("!! frontend/build/\n!! .env\n?? x"); len(got) != 1 || got[0] != ".env" {
		t.Errorf("%v", got)
	}
}
