package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
	"github.com/jaimevisser/meowstro/backend/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.Clean()
	os.Exit(m.Run())
}

// harness is a Service on a real store and a real git repo, with every node dependency recorded.
type harness struct {
	t       *testing.T
	s       *Service
	db      *store.DB
	clk     *clock.Fake
	dir     string
	repo    string
	sha     string
	version string

	mu       sync.Mutex
	idle     bool
	asks     []string // titles
	askBody  []string
	alarms   []string
	purrs    []string
	pokes    map[string][]string
	notes    map[string][]string
	installs []InstallSpec
	done     chan error
	backupFn func(ctx context.Context, dst string) error
	authErr  error
	alive    bool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "meowstro.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h := &harness{t: t, db: db, dir: dir, idle: true, pokes: map[string][]string{}, notes: map[string][]string{}, version: "0.0.0-local.0000000",
		clk: clock.NewFake(time.Unix(1_800_000_000, 0))}
	h.repo, h.sha = gitRepo(t, dir)
	h.s = h.build()
	return h
}

// build makes the Service (again: a new one is "the next node start").
func (h *harness) build() *Service {
	return New(Deps{
		DB: h.db, Clock: h.clk,
		Hooks: Hooks{
			Install: func(ctx context.Context, spec InstallSpec) (Process, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.installs = append(h.installs, spec)
				return Process{PID: 4242, Done: h.done}, nil
			},
			Backup: func(ctx context.Context, dst string) error {
				if h.backupFn != nil {
					return h.backupFn(ctx, dst)
				}
				return nil
			},
			AuthCheck: func(ctx context.Context) (string, error) { return "Logged in to github.com", h.authErr },
			Alive:     func(pid int) bool { h.mu.Lock(); defer h.mu.Unlock(); return h.alive },
		},
		Version: func() string { return h.version },
		DataDir: h.dir, LogDir: filepath.Join(h.dir, "logs"),
		Target: func(ctx context.Context) (Target, error) {
			return Target{Project: "meowstro", Repo: h.repo, Branch: "main", Worktree: filepath.Join(h.dir, "scratch", "install-main")}, nil
		},
		Git: gitx.Run,
		Idle: func(ctx context.Context) (bool, string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.idle, "mid-turn: Busy"
		},
		InstallEnv: func() []string { return []string{"HOME=/h", "PATH=/usr/bin"} },
		CatName:    func(ctx context.Context, id string) string { return "cat-" + id },
		Ask: func(ctx context.Context, agentID, title, body string, options []string) (string, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.asks = append(h.asks, title)
			h.askBody = append(h.askBody, body)
			return "feed-" + store.NewID(), nil
		},
		Alarm: func(ctx context.Context, agentID, title, body string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.alarms = append(h.alarms, title+"\n"+body)
		},
		Purr: func(ctx context.Context, agentID, title, body string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.purrs = append(h.purrs, title)
		},
		Poke: func(agentID, text string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.pokes[agentID] = append(h.pokes[agentID], text)
		},
		Note: func(ctx context.Context, agentID, text string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.notes[agentID] = append(h.notes[agentID], text)
		},
	})
}

// gitRepo makes a bare repo whose main has scripts/install-mac.sh; returns it and main's sha.
func gitRepo(t *testing.T, dir string) (string, string) {
	t.Helper()
	ctx := context.Background()
	src := filepath.Join(dir, "src")
	repo := filepath.Join(dir, "repos", "meowstro.git")
	must := func(d string, args ...string) string {
		out, err := gitx.Run(ctx, d, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	os.MkdirAll(filepath.Join(src, "scripts"), 0o755)
	os.WriteFile(filepath.Join(src, "scripts", "install-mac.sh"), []byte("#!/bin/sh\necho hi\n"), 0o755)
	must(src, "init", "-q", "-b", "main")
	must(src, "add", ".")
	must(src, "commit", "-q", "-m", "init")
	must(dir, "clone", "-q", "--bare", src, repo)
	return repo, must(repo, "rev-parse", "main")
}

func (h *harness) request(agent, reason string) {
	h.t.Helper()
	if _, err := h.s.Request(context.Background(), agent, reason); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) setIdle(v bool) { h.mu.Lock(); h.idle = v; h.mu.Unlock() }

func (h *harness) snapshot() (asks, alarms []string, installs int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.asks...), append([]string(nil), h.alarms...), len(h.installs)
}

func (h *harness) only(states ...string) store.Deploy {
	h.t.Helper()
	ds, err := h.db.DeploysIn(context.Background(), states...)
	if err != nil || len(ds) != 1 {
		h.t.Fatalf("deploys in %v: %v %+v", states, err, ds)
	}
	return ds[0]
}

// waitState waits for the service's background work (the run a yes starts) and checks the deploy's state.
func (h *harness) waitState(id, state string) store.Deploy {
	h.t.Helper()
	h.s.Wait()
	d, _ := h.db.GetDeploy(context.Background(), id)
	if d.State != state {
		h.t.Fatalf("deploy %s: want %s, have %s (%s)", id, state, d.State, d.Error)
	}
	return d
}

func TestBatchingAsksOnceForAllRequests(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.request("A", "backlog titles")
	h.request("B", "keep-awake fix")
	h.s.Tick(ctx)
	h.s.Tick(ctx) // a second pass must not ask again while the Hairball is open
	asks, _, _ := h.snapshot()
	if len(asks) != 1 {
		t.Fatalf("want one Hairball, got %v", asks)
	}
	if !strings.Contains(asks[0], "Restart now? 2 requests") || !strings.Contains(asks[0], "main "+h.sha[:7]) || !strings.Contains(asks[0], "running "+h.version) {
		t.Fatalf("title: %q", asks[0])
	}
	if b := h.askBody[0]; !strings.Contains(b, "cat-A**: backlog titles") || !strings.Contains(b, "cat-B**: keep-awake fix") {
		t.Fatalf("body: %s", b)
	}
	d := h.only(store.DeployAsking)
	if reqs, _ := h.db.DeployRequests(ctx, d.ID); len(reqs) != 2 {
		t.Fatalf("requests on the deploy: %+v", reqs)
	}
	// a request while the Hairball is open rides along with the yes
	h.request("C", "late one")
	if !h.s.Answer(ctx, d.FeedID, AnswerRestart) {
		t.Fatal("not recognised as a deploy Hairball")
	}
	d = h.waitState(d.ID, store.DeployInstalling)
	if reqs, _ := h.db.DeployRequests(ctx, d.ID); len(reqs) != 3 {
		t.Fatalf("want all 3 requests in the deploy, got %+v", reqs)
	}
	if _, _, n := h.snapshot(); n != 1 {
		t.Fatalf("installs: %d", n)
	}
	h.mu.Lock()
	spec := h.installs[0]
	gotNotes := len(h.notes["A"]) + len(h.notes["C"])
	pokes := len(h.pokes)
	h.mu.Unlock()
	if spec.Script != filepath.Join(h.dir, "scratch", "install-main", "scripts", "install-mac.sh") || spec.Dir == "" || len(spec.Env) != 2 {
		t.Fatalf("spec: %+v", spec)
	}
	if head, _ := gitx.Run(ctx, spec.Dir, "rev-parse", "HEAD"); head != h.sha {
		t.Fatalf("worktree at %s, want %s", head, h.sha)
	}
	if d.SHA != h.sha || d.InstallerPID != 4242 || !strings.HasSuffix(d.BackupPath, "meowstro.db.pre-"+h.sha[:7]+".bak") || d.LogPath == "" {
		t.Fatalf("deploy: %+v", d)
	}
	if gotNotes < 2 || pokes != 0 {
		t.Fatalf("requesters get transcript notes (no turn) before the install: notes %v pokes %v", h.notes, h.pokes)
	}
}

func TestMidTurnWaitsBeforeAsking(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.setIdle(false)
	h.request("A", "r")
	h.s.Tick(ctx)
	if asks, _, _ := h.snapshot(); len(asks) != 0 {
		t.Fatalf("asked while busy: %v", asks)
	}
	h.setIdle(true)
	h.s.Tick(ctx)
	if asks, _, _ := h.snapshot(); len(asks) != 1 {
		t.Fatalf("want a Hairball once idle, got %v", asks)
	}
}

func TestApprovedWaitsForIdle(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.request("A", "r")
	h.s.Tick(ctx)
	d := h.only(store.DeployAsking)
	h.setIdle(false) // a cat started a turn after the Hairball went up
	h.s.Answer(ctx, d.FeedID, AnswerRestart)
	h.s.Tick(ctx)
	if _, _, n := h.snapshot(); n != 0 {
		t.Fatal("installed while a cat is mid-turn")
	}
	if got, _ := h.db.GetDeploy(ctx, d.ID); got.State != store.DeployApproved {
		t.Fatalf("state %s", got.State)
	}
	h.setIdle(true)
	h.s.Tick(ctx)
	h.waitState(d.ID, store.DeployInstalling)
}

func TestLaterKeepsRequestsUntilTheNextOne(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.request("A", "r1")
	h.s.Tick(ctx)
	d := h.only(store.DeployAsking)
	h.s.Answer(ctx, d.FeedID, AnswerLater)
	if got, _ := h.db.GetDeploy(ctx, d.ID); got.State != store.DeployLater {
		t.Fatalf("state %s", got.State)
	}
	if pend, _ := h.db.PendingDeployRequests(ctx); len(pend) != 1 {
		t.Fatalf("request back to pending: %+v", pend)
	}
	h.s.Tick(ctx)
	if asks, _, _ := h.snapshot(); len(asks) != 1 {
		t.Fatalf("re-asked without a new request: %v", asks)
	}
	if h.s.Answer(ctx, d.FeedID, AnswerRestart); h.only(store.DeployLater).ID != d.ID {
		t.Fatal("a late yes revived a Later")
	}
	h.request("B", "r2")
	h.s.Tick(ctx)
	asks, _, _ := h.snapshot()
	if len(asks) != 2 || !strings.Contains(asks[1], "2 requests") {
		t.Fatalf("want a new Hairball for both: %v", asks)
	}
	if _, _, n := h.snapshot(); n != 0 {
		t.Fatal("nothing installs without a yes")
	}
}

func TestFailedBackupAborts(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.backupFn = func(ctx context.Context, dst string) error { return errors.New("integrity check: page 7 is bad") }
	h.request("A", "r")
	h.s.Tick(ctx)
	d := h.only(store.DeployAsking)
	h.s.Answer(ctx, d.FeedID, AnswerRestart)
	d = h.waitState(d.ID, store.DeployFailed)
	_, alarms, installs := h.snapshot()
	if installs != 0 {
		t.Fatal("the installer ran after a failed backup")
	}
	if !strings.Contains(d.Error, "backup failed") || len(alarms) != 1 || !strings.Contains(alarms[0], "page 7") {
		t.Fatalf("error %q alarms %v", d.Error, alarms)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "scratch", "install-main")); err == nil {
		t.Fatal("the checkout was touched before the backup succeeded")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pokes["A"]) != 1 {
		t.Fatalf("requester poked: %v", h.pokes)
	}
}

func TestRealBackupIsIntegrityChecked(t *testing.T) {
	h := newHarness(t)
	h.s.d.Hooks.Backup = nil // the real VACUUM INTO + integrity_check
	ctx := context.Background()
	h.request("A", "r")
	h.s.Tick(ctx)
	d := h.only(store.DeployAsking)
	h.s.Answer(ctx, d.FeedID, AnswerRestart)
	d = h.waitState(d.ID, store.DeployInstalling)
	bad, err := store.IntegrityCheck(ctx, d.BackupPath)
	if err != nil || bad != "" {
		t.Fatalf("backup %s: %v %s", d.BackupPath, err, bad)
	}
	// a second deploy of the same sha never overwrites the first backup
	p, _ := h.s.backupPath(h.sha)
	if p == d.BackupPath || !strings.HasSuffix(p, "-2.bak") {
		t.Fatalf("next backup path %s", p)
	}
}

func TestDirtyCheckoutStopsTheDeploy(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	wt := filepath.Join(h.dir, "scratch", "install-main")
	if _, err := gitx.Run(ctx, h.repo, "worktree", "add", "--detach", wt, h.sha); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wt, "scripts", "install-mac.sh"), []byte("#!/bin/sh\necho local edit\n"), 0o755)
	h.request("A", "r")
	h.s.Tick(ctx)
	d := h.only(store.DeployAsking)
	h.s.Answer(ctx, d.FeedID, AnswerRestart)
	d = h.waitState(d.ID, store.DeployFailed)
	if !strings.Contains(d.Error, "local changes") {
		t.Fatalf("error %q", d.Error)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "scripts", "install-mac.sh")); !strings.Contains(string(b), "local edit") {
		t.Fatal("the local edit was discarded")
	}
}

func TestInstallerFailingWhileNodeRunsIsLoud(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.done = make(chan error, 1)
	h.request("A", "r")
	h.s.Tick(ctx)
	d := h.only(store.DeployAsking)
	h.s.Answer(ctx, d.FeedID, AnswerRestart)
	h.s.Tick(ctx) // the run after the yes (Tick waits for it); the exit watcher is now blocked on done
	if got, _ := h.db.GetDeploy(ctx, d.ID); got.State != store.DeployInstalling {
		t.Fatalf("state %s", got.State)
	}
	h.done <- errors.New("exit status 1")
	d = h.waitState(d.ID, store.DeployFailed)
	if !strings.Contains(d.Error, "installer failed") {
		t.Fatalf("error %q", d.Error)
	}
	if _, alarms, _ := h.snapshot(); len(alarms) != 1 || !strings.Contains(alarms[0], "FAILED") {
		t.Fatalf("alarms %v", alarms)
	}
}

// installedBefore seeds a deploy the "previous node" started, with its log.
func (h *harness) installedBefore(log string) store.Deploy {
	h.t.Helper()
	ctx := context.Background()
	h.request("A", "r1")
	h.request("B", "r2")
	d, err := h.db.CreateDeploy(ctx, store.Deploy{SHA: h.sha, RunningVersion: "0.0.0-local.1111111", FeedID: "f"})
	if err != nil {
		h.t.Fatal(err)
	}
	d.State, d.StartedAt, d.InstallerPID = store.DeployInstalling, 1, 999
	d.LogPath = filepath.Join(h.dir, "deploy.log")
	d.BackupPath = filepath.Join(h.dir, "meowstro.db.pre-x.bak")
	os.WriteFile(d.LogPath, []byte(log), 0o600)
	if err := h.db.UpdateDeploy(ctx, d); err != nil {
		h.t.Fatal(err)
	}
	return d
}

const goodLog = "==> Installing to /Applications/Meowstro.app\ninstalled\nrestarted node: pid 100, started Fri Jan  1 10:00:00 2027\nrestarted UI: pid 101, started Fri Jan  1 10:00:01 2027\n"

func TestVerifyAfterRestartSuccess(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	d := h.installedBefore(goodLog)
	h.version = "0.0.0-local." + h.sha[:7]
	h.alive = true // the previous installer still follows its log: wait for it
	h.s = h.build()
	h.s.Tick(ctx)
	if got, _ := h.db.GetDeploy(ctx, d.ID); got.State != store.DeployInstalling {
		t.Fatalf("verified before the installer finished: %s", got.State)
	}
	h.mu.Lock()
	h.alive = false
	h.mu.Unlock()
	h.s.Tick(ctx)
	got, _ := h.db.GetDeploy(ctx, d.ID)
	if got.State != store.DeployVerified || len(got.Checks) != 4 || got.FinishedAt == 0 {
		t.Fatalf("deploy: %+v", got)
	}
	for _, c := range got.Checks {
		if !c.OK {
			t.Fatalf("check %+v", c)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pokes["A"]) != 1 || len(h.pokes["B"]) != 1 || !strings.Contains(h.pokes["A"][0], "verified") {
		t.Fatalf("pokes %v", h.pokes)
	}
	if len(h.purrs) != 1 || len(h.alarms) != 0 {
		t.Fatalf("purrs %v alarms %v", h.purrs, h.alarms)
	}
}

func TestVerifyAfterRestartFailure(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	d := h.installedBefore("==> Installing\nFAILED: the new build is installed in /Applications/Meowstro.app but the restart did not take:\n  - UI is not running\n")
	h.version = "0.0.0-local.1111111" // the old node came back
	h.authErr = errors.New("exit status 1")
	h.s = h.build()
	h.s.Tick(ctx)
	got, _ := h.db.GetDeploy(ctx, d.ID)
	if got.State != store.DeployFailed || got.Error == "" {
		t.Fatalf("deploy: %+v", got)
	}
	failed := map[string]bool{}
	for _, c := range got.Checks {
		if !c.OK {
			failed[c.Name] = true
		}
	}
	if !failed["install log"] || !failed["version"] || !failed["gh auth"] || failed["schema"] {
		t.Fatalf("checks %+v", got.Checks)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.alarms) != 1 || !strings.Contains(h.alarms[0], "FAILED verification") || len(h.purrs) != 0 {
		t.Fatalf("alarms %v purrs %v", h.alarms, h.purrs)
	}
	if len(h.pokes["A"]) != 1 || len(h.pokes["B"]) != 1 {
		t.Fatalf("pokes %v", h.pokes)
	}
}

func TestVerifyWaitsAtMostVerifyWait(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	d := h.installedBefore(goodLog)
	h.version = "0.0.0-local." + h.sha[:7]
	h.alive = true
	h.s = h.build()
	h.s.Tick(ctx)
	h.clk.Advance(VerifyWait)
	h.s.Tick(ctx)
	if got, _ := h.db.GetDeploy(ctx, d.ID); got.State != store.DeployVerified {
		t.Fatalf("state %s", got.State)
	}
}

func TestRequestNeedsReason(t *testing.T) {
	h := newHarness(t)
	if _, err := h.s.Request(context.Background(), "A", "  "); err == nil {
		t.Fatal("empty reason accepted")
	}
}

func TestVersionMatches(t *testing.T) {
	sha := "108f3901234567890123456789012345678901ab"
	for v, want := range map[string]bool{"0.0.0-local.108f390": true, "0.0.0-local.108f3901": true, "0.0.0-local.a45f433": false, "test": false, "0.0.0-local.108f": false} {
		if got := versionMatches(v, sha); got != want {
			t.Errorf("%s: %v", v, got)
		}
	}
}
