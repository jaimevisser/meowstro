package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// queueFixture is a cat with a git worktree and one heavy slot.
func queueFixture(t *testing.T) (*Manager, *store.DB, store.Agent, string) {
	t.Helper()
	m, db, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	proj, err := db.CreateProject(ctx, store.Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetAccountNode(ctx, kid.AccountID, m.NodeID, t.TempDir(), "ok"); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	os.MkdirAll(wt, 0o755)
	// registered after the worktree's TempDir, so it runs first: a task cancelled while queued pokes the cat, and the
	// turn that starts runs in the worktree; Close waits for it before the directory is removed
	t.Cleanup(m.Close)
	git := func(args ...string) {
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		c.Dir = wt
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "one")
	if _, err := db.CreateWorktree(ctx, store.Worktree{ProjectID: proj.ID, AgentID: kid.ID, NodeID: m.NodeID, Path: wt, Branch: "b", BaseRef: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetHeavySlots(ctx, 1); err != nil {
		t.Fatal(err)
	}
	kid, _ = db.GetAgent(ctx, kid.ID)
	return m, db, kid, wt
}

func waitTask(t *testing.T, db *store.DB, id string, ok func(store.Task) bool) store.Task {
	t.Helper()
	var cur store.Task
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		cur, _ = db.GetTask(context.Background(), id)
		if ok(cur) {
			return cur
		}
	}
	t.Fatalf("task %s stuck in state %q", id, cur.State)
	return cur
}

// A task that cannot start must not strand the tasks queued behind it, and its cat hears about it.
func TestPumpHeavyFailedStartDoesNotStrandQueue(t *testing.T) {
	t.Parallel()
	m, db, kid, wt := queueFixture(t)
	ctx := context.Background()
	holder, err := m.StartTask(ctx, kid.ID, TaskSpec{Command: "sleep 30", Heavy: true})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(wt, "gone"), 0o755)
	b, err := m.StartTask(ctx, kid.ID, TaskSpec{Name: "bad", Command: "true", Heavy: true, Cwd: "gone"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := m.StartTask(ctx, kid.ID, TaskSpec{Name: "good", Command: "true", Heavy: true})
	if err != nil {
		t.Fatal(err)
	}
	if b.State != "queued" || c.State != "queued" {
		t.Fatalf("states %s %s", b.State, c.State)
	}
	// B cannot start: its working directory vanished while it waited.
	if err := os.RemoveAll(b.Cwd); err != nil {
		t.Fatal(err)
	}
	if err := m.StopTask(holder.ID); err != nil {
		t.Fatal(err)
	}
	waitTask(t, db, b.ID, func(x store.Task) bool { return x.State == "failed" })
	waitTask(t, db, c.ID, func(x store.Task) bool { return x.State == "exited" })
	if _, running, queued := m.hq.positions(); running != 0 || queued != 0 {
		t.Fatalf("slots running=%d queued=%d", running, queued)
	}
}

// Stopping a queued task that is being promoted at that moment never reports success while the process lives on.
func TestStopTaskRacingPromotion(t *testing.T) {
	t.Parallel()
	m, db, kid, _ := queueFixture(t)
	ctx := context.Background()
	for i := 0; i < 25; i++ {
		holder, err := m.StartTask(ctx, kid.ID, TaskSpec{Command: "sleep 30", Heavy: true})
		if err != nil {
			t.Fatal(err)
		}
		q, err := m.StartTask(ctx, kid.ID, TaskSpec{Command: "sleep 30", Heavy: true})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- m.StopTask(q.ID) }()
		m.StopTask(holder.ID)
		stopErr := <-done
		if stopErr != nil {
			t.Fatalf("round %d: StopTask: %v", i, stopErr)
		}
		got := waitTask(t, db, q.ID, func(x store.Task) bool { return x.State != "queued" && x.State != "running" })
		if got.State != "killed" {
			t.Fatalf("round %d: state %s", i, got.State)
		}
		waitTask(t, db, holder.ID, func(x store.Task) bool { return x.State != "running" })
		waitFor(t, "the heavy slot is free again", func() bool { _, running, _ := m.hq.positions(); return running == 0 })
	}
}

// An assignment check is heavy; its revision is the one it starts at, not the one it was queued at.
func TestQueuedCheckTaskRecordsStartRevision(t *testing.T) {
	t.Parallel()
	m, db, kid, wt := queueFixture(t)
	ctx := context.Background()
	if _, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "g", Checks: []store.AssignmentCheck{{Label: "ok", Command: "true"}}}); err != nil {
		t.Fatal(err)
	}
	holder, err := m.StartTask(ctx, kid.ID, TaskSpec{Command: "sleep 30", Heavy: true})
	if err != nil {
		t.Fatal(err)
	}
	q, err := m.StartTask(ctx, kid.ID, TaskSpec{Command: "true"}) // the check command => heavy
	if err != nil {
		t.Fatal(err)
	}
	if !q.Heavy || q.State != "queued" {
		t.Fatalf("check task not queued as heavy: %+v", q)
	}
	// the worktree changes while it waits
	git := func(args ...string) {
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		c.Dir = wt
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("commit", "-q", "--allow-empty", "-m", "two")
	os.WriteFile(filepath.Join(wt, "scratch.txt"), []byte("x"), 0o644)
	obs, err := gitx.Observe(ctx, wt)
	if err != nil || obs.Head == "" || obs.Head == q.HeadStart {
		t.Fatalf("head did not move: %q vs %q (%v)", obs.Head, q.HeadStart, err)
	}
	m.StopTask(holder.ID)
	got := waitTask(t, db, q.ID, func(x store.Task) bool { return x.State == "exited" })
	if got.HeadStart != obs.Head || got.DirtyStart != obs.DirtyFiles || got.DirtyStart == q.DirtyStart {
		t.Fatalf("start revision %s/%d, want %s/%d (queued at %s/%d)", got.HeadStart, got.DirtyStart, obs.Head, obs.DirtyFiles, q.HeadStart, q.DirtyStart)
	}
	if !strings.HasPrefix(got.HeadEnd, got.HeadStart[:7]) {
		t.Fatalf("end head %s", got.HeadEnd)
	}
}
