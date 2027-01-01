package api_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core/deploy"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// fakeInstaller stands in for scripts/install-mac.sh: it records the spec and writes what a successful run logs.
type fakeInstaller struct {
	mu    sync.Mutex
	specs []deploy.InstallSpec
}

func (f *fakeInstaller) install(ctx context.Context, spec deploy.InstallSpec) (deploy.Process, error) {
	f.mu.Lock()
	f.specs = append(f.specs, spec)
	f.mu.Unlock()
	log := "==> Installing to /Applications/Meowstro.app\nrestarted node: pid 100, started now\nrestarted UI: pid 101, started now\n"
	return deploy.Process{}, os.WriteFile(spec.LogPath, []byte(log), 0o600)
}

func (f *fakeInstaller) calls() []deploy.InstallSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]deploy.InstallSpec(nil), f.specs...)
}

// commitInstallScript adds scripts/install-mac.sh to the project's default branch (plumbing in the bare repo) and
// returns the new tip.
func commitInstallScript(t *testing.T, repo string) string {
	t.Helper()
	ctx := context.Background()
	must := func(args ...string) string {
		out, err := gitx.Run(ctx, repo, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	f := filepath.Join(t.TempDir(), "install-mac.sh")
	os.WriteFile(f, []byte("#!/bin/sh\necho install\n"), 0o755)
	blob := must("hash-object", "-w", f)
	sub := mktree(t, repo, "100755 blob "+blob+"\tinstall-mac.sh\n")
	root := mktree(t, repo, "040000 tree "+sub+"\tscripts\n")
	c := must("commit-tree", root, "-p", "main", "-m", "add installer")
	must("update-ref", "refs/heads/main", c)
	return c
}

// mktree writes a tree object from ls-tree formatted entries (git mktree reads them on stdin).
func mktree(t *testing.T, repo, entries string) string {
	t.Helper()
	cmd := exec.Command("git", "mktree")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader(entries)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func (e *env) deploys(states ...string) []store.Deploy {
	ds, _ := e.m.DB.DeploysIn(context.Background(), states...)
	return ds
}

func (e *env) openFeed(agentID, prefix string) (store.FeedItem, bool) {
	items, _ := e.m.DB.ListFeed(context.Background(), "open")
	for _, f := range items {
		if f.AgentID == agentID && strings.HasPrefix(f.Title, prefix) {
			return f, true
		}
	}
	return store.FeedItem{}, false
}

// TestDeployRequestFlow: two Purrvisor requests are batched; a cat mid-turn holds the Hairball back; the yes backs up
// the DB, checks out local main and starts the installer; the next node start on the same data verifies the
// restart and tells both requesters.
func TestDeployRequestFlow(t *testing.T) {
	t.Parallel()
	inst := &fakeInstaller{}
	hooks := deploy.Hooks{Install: inst.install, AuthCheck: func(context.Context) (string, error) { return "Logged in", nil }}
	dir := t.TempDir()
	e := newEnvOpts(t, envOpts{dataDir: dir, deployHooks: hooks})
	ctx := context.Background()

	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "meowstro"}, &proj)
	p, _ := e.m.DB.GetProject(ctx, proj.ID)
	if len(p.Replicas) == 0 {
		t.Fatal("project has no repo")
	}
	tip := commitInstallScript(t, p.Replicas[0].RepoPath)

	// a busy kitten: mid-turn until cancelled
	var busy store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Busy", "account_id": acc.ID, "task": "sleep 60000"}, &busy)
	e.waitOn("busy cat mid-turn", func() bool { return e.m.LoopBusyForTest(busy.ID) })

	var a, b store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool request_deploy {"reason":"ship the backlog titles"}`}, &a)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Tabby", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool request_deploy {"reason":"keep-awake fix"}`}, &b)
	e.waitSettled(a.ID)
	e.waitSettled(b.ID)
	if tr := e.transcript(a.ID); !strings.Contains(tr, "queued") {
		t.Fatalf("request_deploy result: %s", tr)
	}

	e.m.Deploy.Tick(ctx)
	if _, ok := e.openFeed(a.ID, "Restart now?"); ok || len(e.deploys(store.DeployAsking)) != 0 {
		t.Fatal("asked while a cat is mid-turn")
	}
	e.must("POST", "/agents/"+busy.ID+"/cancel", nil, nil)
	e.waitSettled(busy.ID)

	e.m.Deploy.Tick(ctx)
	f, ok := e.openFeed(a.ID, "Restart now?")
	if !ok {
		t.Fatal("no Restart now? Hairball")
	}
	if !strings.Contains(f.Title, "2 requests") || !strings.Contains(f.Title, tip[:7]) || !strings.Contains(f.Body, "keep-awake fix") || !strings.Contains(f.Body, "ship the backlog titles") {
		t.Fatalf("Hairball: %q\n%s", f.Title, f.Body)
	}
	if st := e.status(a.ID); st != "idle" {
		t.Fatalf("the Hairball must not make the requester wait (it would count as busy): %s", st)
	}
	if len(inst.calls()) != 0 {
		t.Fatal("installed before the yes")
	}

	e.must("POST", "/feed/"+f.ID+"/answer", map[string]string{"answer": deploy.AnswerRestart}, nil)
	e.m.Deploy.Wait()
	ds := e.deploys(store.DeployInstalling)
	if len(ds) != 1 {
		t.Fatalf("want one installing deploy, got %+v", e.deploys(store.DeployFailed))
	}
	d := ds[0]
	calls := inst.calls()
	if len(calls) != 1 {
		t.Fatalf("installer calls: %d", len(calls))
	}
	spec := calls[0]
	wt := filepath.Join(dir, "scratch", "install-main")
	if spec.Dir != wt || spec.Script != filepath.Join(wt, "scripts", "install-mac.sh") {
		t.Fatalf("spec: %+v", spec)
	}
	for _, kv := range spec.Env {
		if strings.Contains(kv, "hooks-bin") || strings.HasPrefix(kv, "XDG_CONFIG_HOME=") || strings.HasPrefix(kv, "MEOWSTRO_CAT_TOKEN=") {
			t.Fatalf("installer env leaks %q", kv)
		}
	}
	if head, _ := gitx.Run(ctx, wt, "rev-parse", "HEAD"); head != tip {
		t.Fatalf("deploy checkout at %s, want %s", head, tip)
	}
	if bad, err := store.IntegrityCheck(ctx, d.BackupPath); err != nil || bad != "" || filepath.Dir(d.BackupPath) != dir {
		t.Fatalf("backup %s: %v %s", d.BackupPath, err, bad)
	}

	// the next node start: same data, the new version
	e.srv.Close()
	e.m.Close()
	e.m.DB.Close()
	e2 := newEnvOpts(t, envOpts{dataDir: dir, deployHooks: hooks, version: "0.0.0-local." + tip[:7]})
	e2.m.Deploy.Tick(ctx)
	got, err := e2.m.DB.GetDeploy(ctx, d.ID)
	if err != nil || got.State != store.DeployVerified || len(got.Checks) != 4 {
		t.Fatalf("after restart: %v %+v", err, got)
	}
	e2.waitTranscript(a.ID, "verified")
	e2.waitTranscript(b.ID, "verified")
	if f, ok := e2.openFeed(a.ID, "Deploy "+tip[:7]+" FAILED"); ok {
		t.Fatalf("a verified deploy raised a Hairball: %s", f.Title)
	}
	if _, ok := e2.openFeed(a.ID, "Deployed "+tip[:7]); !ok {
		t.Fatal("no purr for the verified deploy")
	}
}

// TestDeployFailedBackupAborts: the backup failing stops the deploy before the checkout or the installer, loudly.
func TestDeployFailedBackupAborts(t *testing.T) {
	t.Parallel()
	inst := &fakeInstaller{}
	e := newEnvOpts(t, envOpts{deployHooks: deploy.Hooks{Install: inst.install,
		Backup: func(context.Context, string) error {
			return errors.New("integrity check: database disk image is malformed")
		}}})
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "meowstro"}, &proj)
	p, _ := e.m.DB.GetProject(ctx, proj.ID)
	commitInstallScript(t, p.Replicas[0].RepoPath)
	var a store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool request_deploy {"reason":"r"}`}, &a)
	e.waitSettled(a.ID)
	e.m.Deploy.Tick(ctx)
	f, ok := e.openFeed(a.ID, "Restart now?")
	if !ok {
		t.Fatal("no Hairball")
	}
	e.must("POST", "/feed/"+f.ID+"/answer", map[string]string{"answer": deploy.AnswerRestart}, nil)
	e.m.Deploy.Wait()
	if len(inst.calls()) != 0 {
		t.Fatal("installer ran after a failed backup")
	}
	ds := e.deploys(store.DeployFailed)
	if len(ds) != 1 || !strings.Contains(ds[0].Error, "backup failed") {
		t.Fatalf("deploys: %+v", ds)
	}
	if _, ok := e.openFeed(a.ID, "Deploy did not start"); !ok {
		t.Fatal("no loud Hairball")
	}
	e.waitTranscript(a.ID, "malformed")
}

// TestDeployVerifyFailureIsLoud: a node that comes back on the old version reports the deploy failed.
func TestDeployVerifyFailureIsLoud(t *testing.T) {
	t.Parallel()
	e := newEnvOpts(t, envOpts{version: "0.0.0-local.aaaaaaa",
		deployHooks: deploy.Hooks{AuthCheck: func(context.Context) (string, error) { return "Logged in", nil }}})
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": e.pvProject(), "account_id": acc.ID}, &pv)
	agentID := pv.ID
	// what the previous node left: an installing deploy whose installer reported FAILED
	log := filepath.Join(t.TempDir(), "deploy.log")
	os.WriteFile(log, []byte("FAILED: the new build is installed in /Applications/Meowstro.app but the restart did not take:\n"), 0o600)
	if _, err := e.m.DB.AddDeployRequest(ctx, agentID, "r"); err != nil {
		t.Fatal(err)
	}
	d, _ := e.m.DB.CreateDeploy(ctx, store.Deploy{SHA: strings.Repeat("b", 40), FeedID: "x"})
	d.State, d.StartedAt, d.LogPath = store.DeployInstalling, 1, log
	if err := e.m.DB.UpdateDeploy(ctx, d); err != nil {
		t.Fatal(err)
	}
	e.m.Deploy.Tick(ctx)
	got, _ := e.m.DB.GetDeploy(ctx, d.ID)
	if got.State != store.DeployFailed {
		t.Fatalf("state %s", got.State)
	}
	if _, ok := e.openFeed(agentID, "Deploy bbbbbbb FAILED verification"); !ok {
		t.Fatal("no loud Hairball")
	}
	e.waitTranscript(agentID, "FAILED verification")
}
