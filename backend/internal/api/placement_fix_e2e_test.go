package api_test

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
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
	r := newPlacementRig(t)
	ctx := context.Background()
	peer := r.a.m.NodeID
	dir := t.TempDir()
	cancelAt := func(stage, id string) {
		var once sync.Once
		r.b.m.SetJobHook(func(st, jid string) {
			if st == stage && jid == id {
				once.Do(func() {
					go r.b.m.CancelJob(ctx, peer, id)
					time.Sleep(400 * time.Millisecond) // the cancel lands while the runner is parked here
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
		time.Sleep(300 * time.Millisecond)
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

func (d *dropOnce) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/api/v1/mesh/jobs") && d.fired.CompareAndSwap(false, true) {
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		d.after()
		return nil, io.ErrUnexpectedEOF
	}
	return http.DefaultTransport.RoundTrip(req)
}

// A submit whose response was lost may have started the job: even when the worker is then refused connections, the
// task is `unknown`, never "failed, nothing ran".
func TestPlacedLostSubmitResponseThenOfflineIsUnknown(t *testing.T) {
	r := newPlacementRig(t)
	r.a.m.SetPlacedGrace(1500 * time.Millisecond)
	old := http.DefaultClient.Transport
	d := &dropOnce{after: func() { go r.b.stop() }}
	http.DefaultClient.Transport = d
	t.Cleanup(func() { http.DefaultClient.Transport = old })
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
	r := newPlacementRig(t)
	ctx := context.Background()
	var acc store.Account
	r.b.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · b"}, &acc)
	var local store.Agent
	r.b.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Local", "account_id": acc.ID, "task": "say hi"}, &local)
	r.b.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 1}, nil)
	lt, err := r.b.m.StartTask(ctx, local.ID, core.TaskSpec{Name: "localheavy", Command: "sleep 2", Heavy: true})
	if err != nil {
		t.Fatal(err)
	}
	if s := r.b.m.TaskSlots(); s["running"] != 1 {
		t.Fatalf("slots: %v", s)
	}
	tk := r.place("echo inbound")
	eventually(t, "inbound job queued behind the local task", func() bool { return r.jobState(tk.ID) == "queued" })
	for end := time.Now().Add(15 * time.Second); r.jobState(tk.ID) != "exited" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if s := r.b.m.TaskSlots(); s["running"] > 1 {
			t.Fatalf("more than one heavy slot in use: %v", s)
		}
		if cur, _ := r.b.m.DB.GetTask(ctx, lt.ID); cur.State == "running" && r.jobState(tk.ID) == "running" {
			t.Fatal("the job ran beside the local heavy task at limit 1")
		}
	}
	if done := r.a.waitTask(tk.ID, "inbound ends", func(x store.Task) bool { return x.State != "running" }); done.State != "exited" {
		t.Fatalf("inbound: %+v", done)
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
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = notFoundOnCancel{}
	t.Cleanup(func() { http.DefaultClient.Transport = old })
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

type notFoundOnCancel struct{}

func (notFoundOnCancel) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/cancel") {
		return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"not_found","message":"not found"}}`)), Request: req}, nil
	}
	return http.DefaultTransport.RoundTrip(req)
}
