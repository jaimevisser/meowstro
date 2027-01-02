package core

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// A cat_idle boop judged after a task's row is finished but before its exit notification is queued must not fire:
// the cat has a wake turn coming. The hook runs the evaluation exactly in that window (TasksRunning already 0).
func TestCatIdleQuietWhileTaskExitIsTold(t *testing.T) {
	t.Parallel()
	m, db, kid, parent := newAssignmentFixture(t)
	defer m.Close()
	ctx := context.Background()
	acc, err := m.NewAccount(ctx, store.Account{Provider: "fake", Label: "fake here"}, "") // a login on this node
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE agent SET account_id=? WHERE id IN (?, ?)`, acc.ID, kid.ID, parent.ID); err != nil {
		t.Fatal(err)
	}
	exit := true
	type seen struct {
		tasks int
		fires int
	}
	got := make(chan seen, 1)
	ids := make(chan string, 1) // the boop id reaches the hook goroutine
	m.taskHook = func(stage, _ string) {
		if stage != "finished" {
			return
		}
		boopID := <-ids
		m.evalWatchBoops(kid.ID) // a watch evaluation (agent.updated, scheduler tick) lands in the window
		a, _ := m.DB.GetAgent(ctx, kid.ID)
		b, _ := m.DB.GetBoop(ctx, boopID)
		got <- seen{tasks: a.TasksRunning, fires: b.FireCount}
	}
	tk, err := m.StartTask(ctx, kid.ID, TaskSpec{Name: "nap", Command: "read x", WakeOn: WakeOn{Exit: &exit}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"agent": kid.ID, "once": false})
	b, err := m.CreateBoop(ctx, BoopSpec{Name: "idle", AgentID: parent.ID, Source: "cat_idle", Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if b.FireCount != 0 {
		t.Fatal("fired while the task runs")
	}
	ids <- b.ID
	if err := m.TaskInput(tk.ID, "go\n"); err != nil { // the task ends only now, after the boop is armed
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if s.tasks != 0 {
			t.Fatalf("hook ran with %d tasks running; want the finished row", s.tasks)
		}
		if s.fires != 0 {
			t.Fatal("cat_idle fired between the task's finish and its exit notification")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("task never finished")
	}
}

// The same window for a task placed on a worker: the origin finishes the row when the worker reports the end, and
// a watch evaluation before the cat's wake is queued must not see an idle cat.
func TestCatIdleQuietWhilePlacedTaskExitIsTold(t *testing.T) {
	t.Parallel()
	m, db, kid, parent := newAssignmentFixture(t)
	defer m.Close()
	ctx := context.Background()
	acc, err := m.NewAccount(ctx, store.Account{Provider: "fake", Label: "fake here"}, "") // the wake turn may run
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE agent SET account_id=? WHERE id IN (?, ?)`, acc.ID, kid.ID, parent.ID); err != nil {
		t.Fatal(err)
	}
	wake, _ := json.Marshal(WakeOn{Exit: func() *bool { b := true; return &b }()})
	tk, err := db.CreateTask(ctx, store.Task{AgentID: kid.ID, Name: "remote", Command: "true", WakeOn: wake}) // running
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"agent": kid.ID, "once": false})
	b, err := m.CreateBoop(ctx, BoopSpec{Name: "idle", AgentID: parent.ID, Source: "cat_idle", Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if b.FireCount != 0 {
		t.Fatal("fired while the placed task runs")
	}
	tasks, fires := -1, -1
	m.taskHook = func(stage, _ string) { // endPlaced runs on this goroutine
		if stage != "finished" {
			return
		}
		m.evalWatchBoops(kid.ID)
		a, _ := db.GetAgent(ctx, kid.ID)
		g, _ := db.GetBoop(ctx, b.ID)
		tasks, fires = a.TasksRunning, g.FireCount
	}
	code := 0
	m.endPlaced(tk.ID, store.Node{Name: "worker"}, "exited", &code, "")
	if tasks != 0 {
		t.Fatalf("hook ran with %d tasks running; want the finished row", tasks)
	}
	if fires != 0 {
		t.Fatal("cat_idle fired between the placed task's finish and its exit notification")
	}
}
