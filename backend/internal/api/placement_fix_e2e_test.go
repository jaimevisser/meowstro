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
	j, err := r.b.m.SubmitJob(ctx, r.a.m.NodeID, core.JobRequest{JobID: id, Project: r.proj.ID, BaseHead: snap.Base, Snapshot: snap.Commit,
		Bundle: base64.StdEncoding.EncodeToString(raw), Command: command})
	if err != nil {
		r.a.t.Fatal(err)
	}
	return j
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

// Retry needs the old job confirmed over, and only one retry of a task can win.
func TestPlacedRetryIsConfirmedAndSingle(t *testing.T) {
	r := newPlacementRig(t)
	tk := r.seedUnknown("echo retried-once")
	var wg sync.WaitGroup
	var ok, conflict, other int32
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch r.a.do("POST", "/tasks/"+tk.ID+"/retry", nil, nil) {
			case 200:
				atomic.AddInt32(&ok, 1)
			case 409:
				atomic.AddInt32(&conflict, 1)
			default:
				atomic.AddInt32(&other, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || conflict != 1 || other != 0 {
		t.Fatalf("two concurrent retries: %d ok, %d conflict, %d other", ok, conflict, other)
	}
	eventually(t, "one retried task", func() bool {
		var ts []store.Task
		r.a.must("GET", "/agents/"+r.cat.ID+"/tasks", nil, &ts)
		n := 0
		for _, x := range ts {
			if x.Command == "echo retried-once" {
				n++
			}
		}
		return n == 2 // the seeded one and exactly one retry
	})
	// a task that was retried is not retried again
	if code := r.a.do("POST", "/tasks/"+tk.ID+"/retry", nil, nil); code != 409 {
		t.Fatalf("second retry after the first finished: %d", code)
	}
	// worker unreachable: the old job cannot be confirmed, so no retry
	tk2 := r.seedUnknown("echo never-retried")
	r.b.stop()
	if code := r.a.do("POST", "/tasks/"+tk2.ID+"/retry", nil, nil); code != 409 {
		t.Fatalf("retry with an unreachable worker: %d", code)
	}
	var ts []store.Task
	r.a.must("GET", "/agents/"+r.cat.ID+"/tasks", nil, &ts)
	for _, x := range ts {
		if x.Command == "echo never-retried" && x.ID != tk2.ID {
			t.Fatal("a retry task was created without confirmation")
		}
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
