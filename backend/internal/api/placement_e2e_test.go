package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func (e *env) taskOutput(id string) string {
	var out struct {
		Output string `json:"output"`
	}
	e.must("GET", "/tasks/"+id+"/output", nil, &out)
	return out.Output
}

func (e *env) task(id string) store.Task {
	var t store.Task
	e.must("GET", "/tasks/"+id, nil, &t)
	return t
}

func (e *env) waitTask(id, what string, ok func(store.Task) bool) store.Task {
	e.t.Helper()
	var t store.Task
	eventually(e.t, what, func() bool { t = e.task(id); return ok(t) })
	return t
}

// placementRig: node A (origin, a cat with a worktree) and node B (a worker for project "place"), paired.
type placementRig struct {
	a, b *env
	proj store.Project
	cat  store.Agent
	wt   string
}

func newPlacementRig(t *testing.T) *placementRig {
	t.Helper()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · place"}, &acc)
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "place"}, &p)
	repo := filepath.Join(a.m.Cfg.DataDir, "repos", "place.git")
	work := filepath.Join(t.TempDir(), "w")
	gitIn(t, t.TempDir(), "clone", "-q", repo, work)
	for name, body := range map[string]string{"keep.txt": "original\n", "gone.txt": "to be deleted\n", ".gitignore": "ignored.txt\n"} {
		os.WriteFile(filepath.Join(work, name), []byte(body), 0o644)
	}
	gitIn(t, work, "add", "-A")
	gitIn(t, work, "commit", "-q", "-m", "base")
	gitIn(t, work, "push", "-q", "origin", "HEAD:main")
	syncBoth(a, b)
	// the pairing must have registered both keys before a signed job call can work
	eventually(t, "keys registered", func() bool {
		a.syncRun()
		b.syncRun()
		k1, e1 := a.m.DB.GetNodeKey(context.Background(), b.m.NodeID)
		k2, e2 := b.m.DB.GetNodeKey(context.Background(), a.m.NodeID)
		return e1 == nil && e2 == nil && k1.RegSent && k2.RegSent
	})
	b.must("PUT", "/settings/worker", map[string]any{"enabled": true, "projects": []string{p.ID}, "heavy_slots": 2}, nil)
	var cat store.Agent
	a.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Placer", "project_id": p.ID, "account_id": acc.ID, "task": "say hi"}, &cat)
	eventually(t, "cat idle", func() bool { return a.status(cat.ID) == "idle" && a.transcript(cat.ID) != "" })
	a.must("GET", "/agents/"+cat.ID, nil, &cat)
	if cat.WorktreePath == "" {
		t.Fatal("the cat has no worktree")
	}
	return &placementRig{a: a, b: b, proj: p, cat: cat, wt: cat.WorktreePath}
}

func (r *placementRig) place(command string) store.Task {
	r.a.t.Helper()
	tk, err := r.a.m.StartTask(context.Background(), r.cat.ID, core.TaskSpec{Name: "job", Command: command, Node: r.b.m.NodeID})
	if err != nil {
		r.a.t.Fatal(err)
	}
	return tk
}

func TestPlacedTaskRunsOnWorkerWithExactSnapshot(t *testing.T) {
	r := newPlacementRig(t)
	a, b := r.a, r.b
	t.Setenv("SECRET_TOKEN_LEAK", "must-not-reach-the-job")
	w := func(rel, body string) {
		p := filepath.Join(r.wt, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("keep.txt", "edited while placing\n")    // uncommitted edit
	os.Remove(filepath.Join(r.wt, "gone.txt")) // deletion
	w("new.txt", "untracked\n")
	w("ignored.txt", "gitignored\n")
	w(".env", "API_TOKEN=hunter2\n") // secrets: never leave the origin
	w("deploy/server.pem", "PRIVATE")
	w(".claude/settings.json", "{}")
	head := gitIn(t, r.wt, "rev-parse", "HEAD")

	tk := r.place(`find . -path ./.git -prune -o -type f -print | sort; cat keep.txt; echo "HOME=$HOME"; echo "leak=[$SECRET_TOKEN_LEAK]"; git rev-parse HEAD; test -z "$(git status --porcelain)" && echo tree-clean; echo finished`)
	if tk.NodeID != b.m.NodeID || tk.Placement != "pinned" || tk.State != "running" {
		t.Fatalf("placed task: %+v", tk)
	}
	done := a.waitTask(tk.ID, "placed task ends", func(x store.Task) bool { return x.State != "running" })
	out := a.taskOutput(tk.ID)
	if done.State != "exited" || done.ExitCode == nil || *done.ExitCode != 0 {
		t.Fatalf("state %s exit %v reason %q\n%s", done.State, done.ExitCode, done.Reason, out)
	}
	for _, want := range []string{"./keep.txt", "./new.txt", "./.gitignore", "edited while placing", "finished", "leak=[]", "/home"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"gone.txt", "ignored.txt", ".env", "server.pem", ".claude", "hunter2", "must-not-reach"} {
		if strings.Contains(out, bad) {
			t.Fatalf("output has %q:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, done.Snapshot) || done.Snapshot == head || done.BaseHead != head || done.SnapshotDirty != 3 {
		t.Fatalf("snapshot %s base %s dirty %d (head %s)\n%s", done.Snapshot, done.BaseHead, done.SnapshotDirty, head, out)
	}
	if !strings.Contains(out, "tree-clean") { // the checked-out snapshot is clean
		t.Fatalf("worktree on the worker not clean:\n%s", out)
	}
	// the origin worktree was not touched (no write-back, index and HEAD unchanged)
	if gitIn(t, r.wt, "rev-parse", "HEAD") != head || gitIn(t, r.wt, "diff", "--cached", "--name-only") != "" {
		t.Fatal("snapshot changed the origin worktree")
	}
	if got := a.task(tk.ID); got.NodeName == "" {
		t.Fatalf("node_name missing: %+v", got)
	}
	// the cat is poked with where and against what it ran
	eventually(t, "poke", func() bool {
		tr := a.transcript(r.cat.ID)
		return strings.Contains(tr, "against snapshot "+done.Snapshot[:8]) && strings.Contains(tr, "3 uncommitted files")
	})
	// the workspace is disposable, the job row keeps the result
	if _, err := os.Stat(filepath.Join(b.m.Cfg.DataDir, "jobs", tk.ID)); !os.IsNotExist(err) {
		t.Fatalf("workspace not removed: %v", err)
	}
	// a repeated submit of the same job id never starts a second run
	j, err := b.m.DB.GetJob(context.Background(), tk.ID)
	if err != nil || j.State != "exited" {
		t.Fatalf("job %+v %v", j, err)
	}
	again, err := b.m.SubmitJob(context.Background(), a.m.NodeID, core.JobRequest{JobID: tk.ID, Project: r.proj.ID, BaseHead: head, Snapshot: done.Snapshot, Command: "echo second run", Bundle: "AA=="})
	if err != nil || again.State != "exited" || again.Command == "echo second run" || b.count(`SELECT COUNT(*) FROM job`) != 1 {
		t.Fatalf("idempotent submit: %+v %v", again, err)
	}
	// a pairing token or the local token is no credential for jobs
	if code := b.do("POST", "/mesh/jobs", map[string]any{"job_id": "x"}, nil); code != 403 {
		t.Fatalf("local token on /mesh/jobs: %d", code)
	}
}

func TestPlacedTaskCancel(t *testing.T) {
	r := newPlacementRig(t)
	tk := r.place("echo started; sleep 60")
	eventually(t, "job running", func() bool {
		j, err := r.b.m.DB.GetJob(context.Background(), tk.ID)
		return err == nil && j.State == "running" && strings.Contains(r.a.taskOutput(tk.ID), "started")
	})
	r.a.must("POST", "/tasks/"+tk.ID+"/stop", nil, nil)
	got := r.a.waitTask(tk.ID, "killed", func(x store.Task) bool { return x.State != "running" })
	if got.State != "killed" || got.ExitCode != nil {
		t.Fatalf("after stop: %+v", got)
	}
	eventually(t, "job cancelled", func() bool {
		j, _ := r.b.m.DB.GetJob(context.Background(), tk.ID)
		return j.State == "cancelled"
	})
	if out, _ := exec.Command("pgrep", "-f", "sleep 60").Output(); strings.TrimSpace(string(out)) != "" {
		time.Sleep(500 * time.Millisecond)
		if out, _ := exec.Command("pgrep", "-f", "sleep 60").Output(); strings.TrimSpace(string(out)) != "" {
			t.Fatalf("the cancelled job's process still runs: %s", out)
		}
	}
}

func TestPlacedTaskFailsWithReasonNeverRunsElsewhere(t *testing.T) {
	r := newPlacementRig(t)
	// a project the worker does not allow
	var other store.Project
	r.a.must("POST", "/projects", map[string]any{"name": "other"}, &other)
	syncBoth(r.a, r.b)
	// (the cat's project is "place"; unauthorize it)
	r.b.must("PUT", "/settings/worker", map[string]any{"enabled": true, "projects": []string{other.ID}}, nil)
	tk := r.place("echo should-not-run > /tmp/placed-ran-anywhere")
	got := r.a.waitTask(tk.ID, "refused", func(x store.Task) bool { return x.State != "running" })
	if got.State != "failed" || !strings.Contains(got.Reason, "project not authorized on this worker") || got.ExitCode != nil {
		t.Fatalf("unauthorized: %+v", got)
	}
	// not a worker at all
	r.b.must("PUT", "/settings/worker", map[string]any{"enabled": false}, nil)
	tk = r.place("true")
	got = r.a.waitTask(tk.ID, "refused 2", func(x store.Task) bool { return x.State != "running" })
	if got.State != "failed" || !strings.Contains(got.Reason, "not a worker") {
		t.Fatalf("not a worker: %+v", got)
	}
	// worker offline
	r.b.must("PUT", "/settings/worker", map[string]any{"enabled": true, "projects": []string{r.proj.ID}}, nil)
	r.b.stop()
	tk = r.place("echo should-not-run > /tmp/placed-ran-anywhere")
	got = r.a.waitTask(tk.ID, "offline fail", func(x store.Task) bool { return x.State != "running" })
	if got.State != "failed" || !strings.Contains(got.Reason, "unreachable") || !strings.Contains(got.Reason, "Nothing ran") {
		t.Fatalf("offline: %+v", got)
	}
	if _, err := os.Stat("/tmp/placed-ran-anywhere"); err == nil {
		os.Remove("/tmp/placed-ran-anywhere")
		t.Fatal("the pinned task ran on another machine")
	}
	if r.b.count(`SELECT COUNT(*) FROM job`) != 0 {
		t.Fatal("a job reached the worker")
	}
	eventually(t, "cat told", func() bool { return strings.Contains(r.a.transcript(r.cat.ID), "could not run on") })
	// an unknown node is refused up front
	if _, err := r.a.m.StartTask(context.Background(), r.cat.ID, core.TaskSpec{Command: "true", Node: "nowhere"}); err == nil || !strings.Contains(err.Error(), "unknown node") {
		t.Fatalf("unknown node: %v", err)
	}
}

func TestPlacedTaskLostConnectionIsUnknownAndNeverAutoRetried(t *testing.T) {
	r := newPlacementRig(t)
	r.a.m.SetPlacedGrace(1500 * time.Millisecond)
	tk := r.place("echo begun; sleep 4; echo end")
	eventually(t, "job running", func() bool {
		j, err := r.b.m.DB.GetJob(context.Background(), tk.ID)
		return err == nil && j.State == "running" && strings.Contains(r.a.taskOutput(tk.ID), "begun")
	})
	r.b.stop()
	got := r.a.waitTask(tk.ID, "unknown", func(x store.Task) bool { return x.State != "running" })
	if got.State != "unknown" || !strings.Contains(got.Reason, "lost contact") {
		t.Fatalf("lost connection: %+v", got)
	}
	eventually(t, "cat told", func() bool { return strings.Contains(r.a.transcript(r.cat.ID), "UNKNOWN outcome") })
	// the worker comes back: the job finished by itself, the origin does not touch or repeat anything
	r.b.start()
	eventually(t, "job finished on the worker", func() bool {
		j, _ := r.b.m.DB.GetJob(context.Background(), tk.ID)
		return j.State == "exited"
	})
	time.Sleep(2 * time.Second)
	if n := r.b.count(`SELECT COUNT(*) FROM job`); n != 1 {
		t.Fatalf("%d jobs on the worker, want 1 (no automatic retry)", n)
	}
	if again := r.a.task(tk.ID); again.State != "unknown" {
		t.Fatalf("the task changed without a retry: %+v", again)
	}
	// explicit retry: a new task, a new job; the old job is confirmed first
	var nt store.Task
	r.a.must("POST", "/tasks/"+tk.ID+"/retry", nil, &nt)
	if nt.ID == tk.ID || nt.NodeID != r.b.m.NodeID {
		t.Fatalf("retry: %+v", nt)
	}
	done := r.a.waitTask(nt.ID, "retried task ends", func(x store.Task) bool { return x.State != "running" })
	if done.State != "exited" || !strings.Contains(r.a.taskOutput(nt.ID), "end") {
		t.Fatalf("retried: %+v\n%s", done, r.a.taskOutput(nt.ID))
	}
	if n := r.b.count(`SELECT COUNT(*) FROM job`); n != 2 {
		t.Fatalf("%d jobs after the retry, want 2", n)
	}
	if code := r.a.do("POST", "/tasks/"+nt.ID+"/retry", nil, nil); code != 409 { // only unknown/failed can be retried
		t.Fatalf("retry of a finished task: %d", code)
	}
	_ = json.Marshal
	_ = fmt.Sprint
}

// task_start's node argument reaches the placement (by node name), through the cat's MCP tool.
func TestPlacedTaskThroughMCPTool(t *testing.T) {
	r := newPlacementRig(t)
	args, _ := json.Marshal(map[string]any{"name": "viamcp", "command": "echo via-mcp-on-worker", "node": "test"})
	r.a.must("POST", "/agents/"+r.cat.ID+"/messages", map[string]string{"text": "tool task_start " + string(args)}, nil)
	eventually(t, "task done on the worker", func() bool {
		var ts []store.Task
		r.a.must("GET", "/agents/"+r.cat.ID+"/tasks", nil, &ts)
		for _, x := range ts {
			if x.Name == "viamcp" && x.State == "exited" && x.NodeID == r.b.m.NodeID {
				return strings.Contains(r.a.taskOutput(x.ID), "via-mcp-on-worker")
			}
		}
		return false
	})
}

// The worker's own slots apply: with one slot a second job waits there, then runs; both results come back.
func TestPlacedTasksShareWorkerSlots(t *testing.T) {
	r := newPlacementRig(t)
	r.b.must("PUT", "/settings/worker", map[string]any{"enabled": true, "projects": []string{r.proj.ID}, "heavy_slots": 1}, nil)
	t1 := r.place("echo first; sleep 2")
	eventually(t, "first running", func() bool {
		j, err := r.b.m.DB.GetJob(context.Background(), t1.ID)
		return err == nil && j.State == "running"
	})
	t2 := r.place("echo second")
	eventually(t, "second queued on the worker", func() bool {
		j, err := r.b.m.DB.GetJob(context.Background(), t2.ID)
		return err == nil && j.State == "queued"
	})
	// each result reaches the origin on its own, so t2's exit may land there before t1's: wait for both, and
	// judge the single slot by the worker's own job times
	d2 := r.a.waitTask(t2.ID, "second ends", func(x store.Task) bool { return x.State != "running" })
	d1 := r.a.waitTask(t1.ID, "first ends", func(x store.Task) bool { return x.State != "running" })
	if d2.State != "exited" || d1.State != "exited" || !strings.Contains(r.a.taskOutput(t2.ID), "second") {
		t.Fatalf("t1 %+v\nt2 %+v", d1, d2)
	}
	j1, err1 := r.b.m.DB.GetJob(context.Background(), t1.ID)
	j2, err2 := r.b.m.DB.GetJob(context.Background(), t2.ID)
	if err1 != nil || err2 != nil || j1.EndedAt == 0 || j2.StartedAt < j1.EndedAt {
		t.Fatalf("one slot must run the jobs one after the other: j1 %+v (%v)\nj2 %+v (%v)", j1, err1, j2, err2)
	}
	var info struct {
		Node struct {
			Capabilities struct {
				Worker struct {
					Enabled   bool `json:"enabled"`
					SlotsFree int  `json:"slots_free"`
				} `json:"worker"`
			} `json:"capabilities"`
		} `json:"node"`
	}
	r.b.must("GET", "/info", nil, &info)
	if !info.Node.Capabilities.Worker.Enabled || info.Node.Capabilities.Worker.SlotsFree != 1 {
		t.Fatalf("capabilities: %+v", info.Node.Capabilities)
	}
}

// Origin restart: the re-attach routine resumes a running placed task whose job is live on the worker (output and
// exit still arrive), and fails one whose job was never submitted. Run directly on a seeded manager, no real restart.
func TestPlacedTaskReattachAfterOriginRestart(t *testing.T) {
	r := newPlacementRig(t)
	ctx := context.Background()
	a, b := r.a, r.b
	// a live job on the worker, submitted before the "restart"
	tk, err := a.m.DB.CreateTask(ctx, store.Task{AgentID: r.cat.ID, Name: "survivor", Command: "echo before; sleep 2; echo after", Cwd: r.wt,
		WakeOn: json.RawMessage(`{"exit":true}`), NodeID: b.m.NodeID, Placement: "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := gitx.Snapshot(ctx, r.wt, tk.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := gitx.SnapshotBundle(ctx, r.wt, tk.ID, snap.Base)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(bundle)
	os.Remove(bundle)
	if _, err := b.m.SubmitJob(ctx, a.m.NodeID, core.JobRequest{JobID: tk.ID, Project: r.proj.ID, BaseHead: snap.Base, Snapshot: snap.Commit,
		Bundle: base64.StdEncoding.EncodeToString(raw), Command: tk.Command}); err != nil {
		t.Fatal(err)
	}
	if err := a.m.DB.SetTaskSnapshot(ctx, tk.ID, snap.Commit, snap.Base, 0); err != nil {
		t.Fatal(err)
	}
	// a task that crashed before its job was submitted (no snapshot recorded)
	lost, err := a.m.DB.CreateTask(ctx, store.Task{AgentID: r.cat.ID, Name: "never", Command: "true", Cwd: r.wt, NodeID: b.m.NodeID, Placement: "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	a.m.ReattachPlaced()
	got := a.waitTask(tk.ID, "re-attached task ends", func(x store.Task) bool { return x.State != "running" })
	out := a.taskOutput(tk.ID)
	if got.State != "exited" || !strings.Contains(out, "before") || !strings.Contains(out, "after") {
		t.Fatalf("re-attach: %+v\n%s", got, out)
	}
	if n := b.count(`SELECT COUNT(*) FROM job`); n != 1 {
		t.Fatalf("%d jobs on the worker: the re-attach must not submit again", n)
	}
	nv := a.waitTask(lost.ID, "never-submitted fails", func(x store.Task) bool { return x.State != "running" })
	if nv.State != "failed" || !strings.Contains(nv.Reason, "Nothing ran") {
		t.Fatalf("never submitted: %+v", nv)
	}
}
