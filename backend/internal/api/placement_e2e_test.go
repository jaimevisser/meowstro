package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
	// settled, not just idle: a turn still queued would pin its (older) assignment on the tasks a test starts
	a.waitOn("cat idle with its first turn done", func() bool { return a.settled(cat.ID) && a.transcript(cat.ID) != "" })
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
	t.Parallel()
	r := newPlacementRig(t)
	sleeper := fmt.Sprintf("sleep 60.%06d", time.Now().UnixNano()%1000000) // unique: other tests run sleeps too
	tk := r.place("echo started; " + sleeper)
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
	eventually(t, "the cancelled job's process is gone", func() bool {
		out, _ := exec.Command("pgrep", "-f", sleeper).Output()
		return strings.TrimSpace(string(out)) == ""
	})
}

func TestPlacedTaskFailsWithReasonNeverRunsElsewhere(t *testing.T) {
	slowTest(t)
	t.Parallel()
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
	slowTest(t)
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	r := newPlacementRig(t)
	r.b.must("PUT", "/settings/worker", map[string]any{"enabled": true, "projects": []string{r.proj.ID}, "heavy_slots": 1}, nil)
	// the first job holds the slot until the test releases it, so the second is sure to queue behind it
	release := filepath.Join(t.TempDir(), "release")
	t1 := r.place(fmt.Sprintf("echo first; while [ ! -e %q ]; do sleep 0.02; done", release))
	eventually(t, "first running", func() bool {
		j, err := r.b.m.DB.GetJob(context.Background(), t1.ID)
		return err == nil && j.State == "running"
	})
	t2 := r.place("echo second")
	eventually(t, "second queued on the worker", func() bool {
		j, err := r.b.m.DB.GetJob(context.Background(), t2.ID)
		return err == nil && j.State == "queued"
	})
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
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
	t.Parallel()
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

// submitDirect gives the worker a job the way the origin would (a real snapshot bundle), without an origin task.
func (r *placementRig) submitDirect(id, command string) store.Job {
	r.a.t.Helper()
	j, err := r.b.m.SubmitJob(context.Background(), r.a.m.NodeID, r.jobRequest(id, command))
	if err != nil {
		r.a.t.Fatal(err)
	}
	return j
}

// jobRequest is what the origin would POST for job id (a real snapshot bundle of the cat's worktree).
func (r *placementRig) jobRequest(id, command string) core.JobRequest {
	r.a.t.Helper()
	ctx := context.Background()
	snap, err := gitx.Snapshot(ctx, r.wt, id, nil)
	if err != nil {
		r.a.t.Fatal(err)
	}
	defer gitx.DropSnapshot(ctx, r.wt, id)
	bundle, err := gitx.SnapshotBundle(ctx, r.wt, id, snap.Base)
	if err != nil {
		r.a.t.Fatal(err)
	}
	raw, _ := os.ReadFile(bundle)
	os.Remove(bundle)
	return core.JobRequest{JobID: id, Project: r.proj.ID, BaseHead: snap.Base, Snapshot: snap.Commit,
		Bundle: base64.StdEncoding.EncodeToString(raw), Command: command}
}

func (r *placementRig) jobState(id string) string {
	j, err := r.b.m.DB.GetJob(context.Background(), id)
	if err != nil {
		return "none"
	}
	return j.State
}

// seedUnknown makes an `unknown` placed task on the origin (with a snapshot, no job on the worker).
func (r *placementRig) seedUnknown(command string) store.Task {
	r.a.t.Helper()
	ctx := context.Background()
	tk, err := r.a.m.DB.CreateTask(ctx, store.Task{AgentID: r.cat.ID, Name: "seeded", Command: command, Cwd: r.wt, NodeID: r.b.m.NodeID, Placement: "pinned"})
	if err != nil {
		r.a.t.Fatal(err)
	}
	r.a.m.DB.SetTaskSnapshot(ctx, tk.ID, strings.Repeat("a", 40), strings.Repeat("b", 40), 0)
	r.a.m.DB.FinishPlacedTask(ctx, tk.ID, "unknown", nil, "seeded: outcome lost")
	return tk
}

// Cancel racing the promotion of a job never lets the process start, whichever side of the registration it hits.
func TestJobCancelInterleavings(t *testing.T) {
	slowTest(t)
	t.Parallel()
	r := newPlacementRig(t)
	ctx := context.Background()
	peer := r.a.m.NodeID
	dir := t.TempDir()
	cancelAt := func(stage, id string) {
		var once sync.Once
		marked := make(chan struct{})
		r.b.m.SetJobHook(func(st, jid string) {
			if jid != id {
				return
			}
			switch st {
			case "cancel":
				close(marked)
			case stage:
				once.Do(func() {
					go r.b.m.CancelJob(ctx, peer, id)
					select { // the runner stays parked here until the cancel has landed
					case <-marked:
					case <-time.After(waitLimit):
						t.Errorf("%s: the cancel never marked the runner", stage)
					}
				})
			}
		})
	}
	for _, stage := range []string{"promoted", "prepared"} { // before the workspace exists / right before exec
		id := "JOBCANCEL" + strings.ToUpper(stage)
		marker := filepath.Join(dir, stage)
		cancelAt(stage, id)
		r.submitDirect(id, "touch "+marker+"; sleep 30")
		eventually(t, stage+": cancelled (job is "+r.jobState(id)+")", func() bool { return r.jobState(id) == "cancelled" })
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("%s: the job started after it was cancelled", stage)
		}
	}
	r.b.m.SetJobHook(nil)

	// cancel while queued: never started, and it is confirmed in the answer
	r.b.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 1}, nil)
	r.submitDirect("JOBHOLDER", "sleep 30")
	eventually(t, "holder running", func() bool { return r.jobState("JOBHOLDER") == "running" })
	marker := filepath.Join(dir, "queued")
	r.submitDirect("JOBQUEUED", "touch "+marker)
	if s := r.jobState("JOBQUEUED"); s != "queued" {
		t.Fatalf("second job is %s, want queued behind the holder", s)
	}
	j, err := r.b.m.CancelJob(ctx, peer, "JOBQUEUED")
	if err != nil || j.State != "cancelled" {
		t.Fatalf("cancel while queued: %+v %v", j, err)
	}
	if j, err = r.b.m.CancelJob(ctx, peer, "JOBHOLDER"); err != nil || j.State != "cancelled" {
		t.Fatalf("holder: %+v %v", j, err)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil || r.jobState("JOBQUEUED") != "cancelled" {
		t.Fatal("a cancelled queued job started when the slot freed")
	}
	// only the submitting node may cancel
	if _, err := r.b.m.CancelJob(ctx, "someone-else", "JOBHOLDER"); err == nil {
		t.Fatal("a foreign node cancelled the job")
	}
}

func (r *placementRig) tasksNamed(command string) []store.Task {
	r.a.t.Helper()
	var ts, out []store.Task
	r.a.must("GET", "/agents/"+r.cat.ID+"/tasks", nil, &ts)
	for _, x := range ts {
		if x.Command == command {
			out = append(out, x)
		}
	}
	return out
}

// Retry: N concurrent callers (and later ones) get the one replacement; only one job ever exists for it.
func TestPlacedRetryConcurrentAndRepeatedGivesOneReplacement(t *testing.T) {
	t.Parallel()
	r := newPlacementRig(t)
	tk := r.seedUnknown("echo retried-once")
	const n = 6
	ids := make(chan string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var nt store.Task
			if code := r.a.do("POST", "/tasks/"+tk.ID+"/retry", nil, &nt); code != 200 {
				t.Errorf("retry answered %d", code)
			}
			ids <- nt.ID
		}()
	}
	wg.Wait()
	close(ids)
	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first || id == "" || id == tk.ID {
			t.Fatalf("concurrent retries returned different tasks: %q vs %q", id, first)
		}
	}
	done := r.a.waitTask(first, "replacement ends", func(x store.Task) bool { return x.State != "running" })
	if done.State != "exited" || done.RetryOf != tk.ID || !strings.Contains(r.a.taskOutput(first), "retried-once") {
		t.Fatalf("replacement: %+v", done)
	}
	var again store.Task // a later repeat, after the replacement finished, is the same task again
	r.a.must("POST", "/tasks/"+tk.ID+"/retry", nil, &again)
	if again.ID != first || len(r.tasksNamed("echo retried-once")) != 2 {
		t.Fatalf("repeat: %s vs %s, %d tasks", again.ID, first, len(r.tasksNamed("echo retried-once")))
	}
	if r.b.count(`SELECT COUNT(*) FROM job WHERE id=?`, first) != 1 || r.b.count(`SELECT COUNT(*) FROM job WHERE state<>'cancelled'`) != 1 {
		t.Fatal("more than one job was submitted (the old id only holds a cancelled tombstone)")
	}
	// the old task's note is display only
	if old := r.a.task(tk.ID); !strings.Contains(old.Reason, first) {
		t.Fatalf("old task note: %q", old.Reason)
	}
	// worker unreachable: the old job cannot be confirmed, so no replacement is made
	tk2 := r.seedUnknown("echo never-retried")
	r.b.stop()
	if code := r.a.do("POST", "/tasks/"+tk2.ID+"/retry", nil, nil); code != 409 {
		t.Fatalf("retry with an unreachable worker: %d", code)
	}
	if len(r.tasksNamed("echo never-retried")) != 1 {
		t.Fatal("a retry task was created without confirmation")
	}
}

// A crash after the replacement row was written and before it was dispatched: a repeat retry (or the restart
// re-attach) resumes that same task; it never makes another, and the job id (= task id) cannot double-submit.
func TestPlacedRetryResumesAnUndispatchedReplacement(t *testing.T) {
	slowTest(t)
	t.Parallel()
	r := newPlacementRig(t)
	ctx := context.Background()
	for _, via := range []string{"retry", "restart"} {
		old := r.seedUnknown("echo resumed-" + via)
		rep, created, err := r.a.m.DB.CreateRetryTask(ctx, old.ID, store.Task{AgentID: r.cat.ID, Name: "seeded", Command: old.Command, Cwd: r.wt, NodeID: r.b.m.NodeID, Placement: "pinned"})
		if err != nil || !created || rep.Snapshot != "" {
			t.Fatalf("seed replacement: %+v %v %v", rep, created, err)
		}
		time.Sleep(300 * time.Millisecond)
		if got := r.a.task(rep.ID); got.State != "running" || r.jobState(rep.ID) != "none" {
			t.Fatalf("setup: the replacement should be waiting for dispatch: %+v", got)
		}
		if via == "retry" {
			var nt store.Task
			r.a.must("POST", "/tasks/"+old.ID+"/retry", nil, &nt)
			if nt.ID != rep.ID {
				t.Fatalf("repeat retry made %s, want the existing %s", nt.ID, rep.ID)
			}
		} else {
			r.a.m.ReattachPlaced()
		}
		done := r.a.waitTask(rep.ID, via+": replacement ends", func(x store.Task) bool { return x.State != "running" })
		if done.State != "exited" || !strings.Contains(r.a.taskOutput(rep.ID), "resumed-"+via) {
			t.Fatalf("%s: %+v", via, done)
		}
		if n := len(r.tasksNamed(old.Command)); n != 2 {
			t.Fatalf("%s: %d tasks for the command, want the old one and one replacement", via, n)
		}
		if n := r.b.count(`SELECT COUNT(*) FROM job WHERE id=?`, rep.ID); n != 1 {
			t.Fatalf("%s: %d jobs for the replacement", via, n)
		}
	}
}

// The worker restarted and cannot prove the job's process is gone: it reports the job lost-unconfirmed, and the
// origin refuses to retry (the task stays unknown, no replacement).
func TestPlacedRetryRefusedWhenWorkerRestartLeftTheJobUnconfirmed(t *testing.T) {
	t.Parallel()
	r := newPlacementRig(t)
	tk := r.seedUnknown("echo may-still-run")
	// a job row "running" with no runner in this process = what a restart leaves behind
	r.b.sql(`INSERT INTO job(id,origin,project_id,base_head,snapshot,command,state,created_at,started_at) VALUES(?,?,?,?,?,?,'running',1,1)`,
		tk.ID, r.a.m.NodeID, r.proj.ID, strings.Repeat("b", 40), strings.Repeat("a", 40), tk.Command)
	if code := r.a.do("POST", "/tasks/"+tk.ID+"/retry", nil, nil); code != 409 {
		t.Fatalf("retry of an unconfirmed lost job: %d", code)
	}
	j, _ := r.b.m.DB.GetJob(context.Background(), tk.ID)
	if j.State != "lost" || !j.Unconfirmed {
		t.Fatalf("job: %+v", j)
	}
	if got := r.a.task(tk.ID); got.State != "unknown" || len(r.tasksNamed(tk.Command)) != 1 {
		t.Fatalf("task: %+v", got)
	}
}

// drop makes the first POST /mesh/jobs deliver but lose its response, then runs after (the worker goes away).
type dropOnce struct {
	fired atomic.Bool
	after func()
}

// dropVia is one node's transport with the dropOnce fault in front of it (next = the node's mesh transport).
type dropVia struct {
	*dropOnce
	next http.RoundTripper
}

func (d dropVia) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/api/v1/mesh/jobs") && d.fired.CompareAndSwap(false, true) {
		resp, err := d.next.RoundTrip(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		d.after()
		return nil, io.ErrUnexpectedEOF
	}
	return d.next.RoundTrip(req)
}

// A submit whose response was lost may have started the job: even when the worker is then refused connections, the
// task is `unknown`, never "failed, nothing ran".
func TestPlacedLostSubmitResponseThenOfflineIsUnknown(t *testing.T) {
	r := newPlacementRig(t)
	r.a.m.SetPlacedGrace(1500 * time.Millisecond)
	d := &dropOnce{after: func() { go r.b.stop() }}
	overrideTransport(t, func(next http.RoundTripper) http.RoundTripper {
		return dropVia{d, next}
	})
	tk := r.place("echo maybe-ran")
	got := r.a.waitTask(tk.ID, "ends", func(x store.Task) bool { return x.State != "running" })
	if got.State != "unknown" || strings.Contains(got.Reason, "Nothing ran") || !strings.Contains(got.Reason, "may have run") {
		t.Fatalf("lost response then offline: %+v", got)
	}
	if !d.fired.Load() {
		t.Fatal("the response was never dropped")
	}
}

// A placed check passes only on an exact clean match; an edited tree, or a clean tree the snapshot cannot hold
// (tracked secret), stays stale. The end revision is recorded.
func TestPlacedCheckVerification(t *testing.T) {
	slowTest(t)
	t.Parallel()
	r := newPlacementRig(t)
	ctx := context.Background()
	if _, err := r.a.m.OpenAssignment(ctx, r.cat, core.AssignmentSpec{Goal: "g", Checks: []store.AssignmentCheck{{Label: "ok", Command: "echo ok"}}}); err != nil {
		t.Fatal(err)
	}
	run := func() store.Task {
		tk, err := r.a.m.StartTask(ctx, r.cat.ID, core.TaskSpec{Command: "echo ok", Node: r.b.m.NodeID})
		if err != nil {
			t.Fatal(err)
		}
		return r.a.waitTask(tk.ID, "check run ends", func(x store.Task) bool { return x.State != "running" })
	}
	state := func() string {
		v, err := r.a.m.AssignmentVerification(ctx, r.cat.ID)
		if err != nil || len(v.Checks) != 1 {
			t.Fatalf("verification: %+v %v", v, err)
		}
		return v.Checks[0].State
	}
	done := run()
	if done.State != "exited" || done.HeadEnd == "" || done.HeadEnd != done.BaseHead || done.SnapshotDirty != 0 {
		t.Fatalf("clean run: %+v", done)
	}
	if s := state(); s != "passed" {
		t.Fatalf("clean exact match: %s", s)
	}
	// an uncommitted edit: the run saw the edit, the check cannot vouch for HEAD
	os.WriteFile(filepath.Join(r.wt, "keep.txt"), []byte("edited\n"), 0o644)
	run()
	if s := state(); s != "stale" {
		t.Fatalf("edited tree: %s", s)
	}
	gitIn(t, r.wt, "checkout", "keep.txt")
	// a tracked secret: the tree is clean here, but the snapshot cannot contain it
	os.MkdirAll(filepath.Join(r.wt, "deploy"), 0o755)
	os.WriteFile(filepath.Join(r.wt, "deploy", "server.pem"), []byte("KEY"), 0o644)
	gitIn(t, r.wt, "add", "-f", "deploy/server.pem")
	gitIn(t, r.wt, "commit", "-q", "-m", "tracked secret")
	last := run()
	if last.SnapshotDirty == 0 {
		t.Fatalf("the snapshot should differ from HEAD: %+v", last)
	}
	if s := state(); s != "stale" {
		t.Fatalf("tracked secret excluded from the snapshot: %s", s)
	}
}

// One heavy-slot ceiling for the node: an inbound job waits for a local heavy task at limit 1, never runs beside it.
func TestInboundJobsShareHeavySlotsWithLocalTasks(t *testing.T) {
	slowTest(t)
	t.Parallel()
	r := newPlacementRig(t)
	ctx := context.Background()
	var acc store.Account
	r.b.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · b"}, &acc)
	var local store.Agent
	r.b.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Local", "account_id": acc.ID, "task": "say hi"}, &local)
	r.b.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 1}, nil)
	// the local task holds the slot until released: a timed sleep can end under load before the job is seen queued.
	// It records its pid first; the job asks whether that process is still alive when it starts. The slot belongs to
	// the process, and a task row says "running" a while after its process is gone (the end revision is read before
	// the row is finished, git under load takes seconds), so the row is no evidence of an overlap.
	dir := t.TempDir()
	release, pidfile := filepath.Join(dir, "release"), filepath.Join(dir, "pid")
	_, err := r.b.m.StartTask(ctx, local.ID, core.TaskSpec{Name: "localheavy", Command: "echo $$ > " + pidfile + ".tmp && mv " + pidfile + ".tmp " + pidfile +
		"; while [ ! -e " + release + " ]; do sleep 0.05; done", Heavy: true})
	if err != nil {
		t.Fatal(err)
	}
	if s := r.b.m.TaskSlots(); s.Running != 1 {
		t.Fatalf("slots: %v", s)
	}
	eventually(t, "local task wrote its pid", func() bool { _, err := os.Stat(pidfile); return err == nil })
	tk := r.place("if kill -0 $(cat " + pidfile + ") 2>/dev/null; then echo gap=overlap; else echo gap=clear; fi")
	eventually(t, "inbound job queued behind the local task", func() bool { return r.jobState(tk.ID) == "queued" })
	if s := r.b.m.TaskSlots(); s.Running != 1 || s.Queued != 1 {
		t.Fatalf("slots with a job queued: %+v", s)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	done := r.a.waitTask(tk.ID, "inbound ends", func(x store.Task) bool { return x.State != "running" && x.State != "queued" })
	if done.State != "exited" {
		t.Fatalf("inbound: %+v", done)
	}
	if out := r.a.taskOutput(tk.ID); !strings.Contains(out, "gap=clear") || strings.Contains(out, "gap=overlap") {
		t.Fatalf("the job ran beside the local heavy task at limit 1: %q", out)
	}
	// worker settings: heavy_slots is the node limit, not a second one
	r.b.must("PUT", "/settings/worker", map[string]any{"enabled": true, "projects": []string{r.proj.ID}, "heavy_slots": 3}, nil)
	var ts struct {
		HeavySlots int `json:"heavy_slots"`
	}
	r.b.must("GET", "/settings/task-limits", nil, &ts)
	if ts.HeavySlots != 3 {
		t.Fatalf("task-limits after worker heavy_slots: %+v", ts)
	}
}

// A job lost at a worker restart stays unconfirmed however often a cancel is requested (a cancel proves nothing
// about a process that may still run): retry keeps refusing and no replacement task appears.
func TestLostUnconfirmedJobStaysUnconfirmedAfterCancel(t *testing.T) {
	t.Parallel()
	r := newPlacementRig(t)
	ctx := context.Background()
	tk := r.seedUnknown("echo orphan")
	r.b.sql(`INSERT INTO job(id,origin,project_id,base_head,snapshot,command,state,reason,unconfirmed,created_at,started_at,ended_at) VALUES(?,?,?,?,?,?,'lost','worker restarted; the job may still be running',1,1,1,2)`,
		tk.ID, r.a.m.NodeID, r.proj.ID, strings.Repeat("b", 40), strings.Repeat("a", 40), tk.Command)
	for i := 0; i < 2; i++ {
		j, err := r.b.m.CancelJob(ctx, r.a.m.NodeID, tk.ID)
		if err != nil || j.State != "lost" || !j.Unconfirmed {
			t.Fatalf("cancel #%d turned the job into %+v (%v)", i, j, err)
		}
		if code := r.a.do("POST", "/tasks/"+tk.ID+"/retry", nil, nil); code != 409 {
			t.Fatalf("retry #%d after cancel: %d", i, code)
		}
	}
	// the origin's stop path (POST /tasks/{id}/stop) is no way out either: the task is not running, nothing changes
	if code := r.a.do("POST", "/tasks/"+tk.ID+"/stop", nil, nil); code < 400 {
		t.Fatalf("stop of an unknown task answered %d", code)
	}
	if j, _ := r.b.m.DB.GetJob(ctx, tk.ID); j.State != "lost" || !j.Unconfirmed {
		t.Fatalf("job after stop: %+v", j)
	}
	if got := r.a.task(tk.ID); got.State != "unknown" || len(r.tasksNamed(tk.Command)) != 1 {
		t.Fatalf("task %+v, %d tasks", got, len(r.tasksNamed(tk.Command)))
	}
	if _, err := r.a.m.DB.RetryReplacement(ctx, tk.ID); err == nil {
		t.Fatal("a replacement row exists")
	}
}

// The original submit is delayed past a cancel + retry: the cancel leaves a tombstone, the late submit finds it and
// never runs, and only the replacement executes. A worker that answers a bare 404 confirms nothing.
func TestDelayedOriginalSubmitNeverRunsAlongsideTheReplacement(t *testing.T) {
	t.Parallel()
	r := newPlacementRig(t)
	ctx := context.Background()
	ran := filepath.Join(t.TempDir(), "ran")
	cmd := `echo "$MEOWSTRO_JOB_ID" >> ` + ran
	tk := r.seedUnknown(cmd) // the original: a submit of it is still on its way
	req := r.jobRequest(tk.ID, cmd)
	paused, release := make(chan struct{}), make(chan struct{})
	r.b.m.SetJobHook(func(stage, id string) {
		if stage == "submit" && id == tk.ID {
			close(paused)
			<-release
		}
	})
	late := make(chan store.Job, 1)
	go func() {
		j, err := r.b.m.SubmitJob(ctx, r.a.m.NodeID, req)
		if err != nil {
			t.Error(err)
		}
		late <- j
	}()
	<-paused
	var rep store.Task
	r.a.must("POST", "/tasks/"+tk.ID+"/retry", nil, &rep) // cancel -> tombstone -> replacement
	if tomb, err := r.b.m.DB.GetJob(ctx, tk.ID); err != nil || tomb.State != "cancelled" || tomb.Reason != "cancelled before submit" {
		t.Fatalf("tombstone: %+v %v", tomb, err)
	}
	done := r.a.waitTask(rep.ID, "replacement ends", func(x store.Task) bool { return x.State != "running" })
	if done.State != "exited" || rep.ID == tk.ID {
		t.Fatalf("replacement: %+v", done)
	}
	close(release) // now the delayed original arrives
	j := <-late
	if j.State != "cancelled" {
		t.Fatalf("the late submit answered %+v, want the cancelled tombstone", j)
	}
	time.Sleep(800 * time.Millisecond)
	out, _ := os.ReadFile(ran)
	if got := strings.Fields(string(out)); len(got) != 1 || got[0] != rep.ID {
		t.Fatalf("jobs that ran: %v (want only the replacement %s)", got, rep.ID)
	}
	if r.jobState(tk.ID) != "cancelled" || r.b.count(`SELECT COUNT(*) FROM job`) != 2 {
		t.Fatalf("original job %s, %d job rows", r.jobState(tk.ID), r.b.count(`SELECT COUNT(*) FROM job`))
	}
	if o := r.a.task(tk.ID); o.State != "unknown" { // never a made-up "killed"
		t.Fatalf("original task: %+v", o)
	}
	// only the signing origin may tombstone / cancel an id
	if _, err := r.b.m.CancelJob(ctx, "someone-else", tk.ID); err == nil {
		t.Fatal("a foreign node touched the tombstone")
	}
}

// 404 answers (a worker without tombstones) never count as confirmation: no retry, no "killed".
func TestBareNotFoundOnCancelFailsClosed(t *testing.T) {
	r := newPlacementRig(t)
	overrideTransport(t, func(next http.RoundTripper) http.RoundTripper { return notFoundOnCancel{next} })
	tk := r.seedUnknown("echo never")
	if code := r.a.do("POST", "/tasks/"+tk.ID+"/retry", nil, nil); code != 409 {
		t.Fatalf("retry on a bare 404: %d", code)
	}
	if got := r.a.task(tk.ID); got.State != "unknown" || len(r.tasksNamed("echo never")) != 1 {
		t.Fatalf("task %+v", got)
	}
	// and a stop whose cancel the worker only answers with 404 is "unknown", never a made-up "killed"
	tk2 := r.place("sleep 30")
	r.a.must("POST", "/tasks/"+tk2.ID+"/stop", nil, nil)
	got := r.a.waitTask(tk2.ID, "stop settles", func(x store.Task) bool { return x.State != "running" })
	if got.State != "unknown" || !strings.Contains(got.Reason, "could not confirm") {
		t.Fatalf("stop: %+v", got)
	}
}

type notFoundOnCancel struct{ next http.RoundTripper }

func (n notFoundOnCancel) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/cancel") {
		return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"not_found","message":"not found"}}`)), Request: req}, nil
	}
	return n.next.RoundTrip(req)
}
