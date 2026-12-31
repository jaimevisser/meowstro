package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestHeavyTaskQueue(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · q"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "queue"}, &proj)
	spawn := func(name string) store.Agent {
		var ag store.Agent
		e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": name, "task": "say hi"}, &ag)
		return ag
	}
	a, b := spawn("Alfa"), spawn("Bravo")
	gates := t.TempDir()
	gate := func(n string) string { return filepath.Join(gates, n) }
	open := func(n string) { os.WriteFile(gate(n), nil, 0o644) }
	start := func(ag store.Agent, name string, heavy bool) {
		args, _ := json.Marshal(map[string]any{"name": name, "heavy": heavy,
			"command": fmt.Sprintf("while [ ! -f %s ]; do sleep 0.05; done", gate(name))})
		e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "tool task_start " + string(args)}, nil)
	}
	find := func(ag store.Agent, name string) store.Task {
		var got store.Task
		eventually(t, "task "+name, func() bool {
			var ts []store.Task
			e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &ts)
			for _, x := range ts {
				if x.Name == name {
					got = x
					return true
				}
			}
			return false
		})
		return got
	}
	state := func(ag store.Agent, name string) store.Task {
		var ts []store.Task
		e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &ts)
		for _, x := range ts {
			if x.Name == name {
				return x
			}
		}
		return store.Task{}
	}
	waitState := func(ag store.Agent, name, want string) {
		eventually(t, name+" "+want, func() bool { return state(ag, name).State == want })
	}
	e.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 1}, nil)
	if code := e.do("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 0}, nil); code != 400 {
		t.Fatalf("bad limit: %d", code)
	}

	// one runs, the other waits; a light task is not held back
	start(a, "a1", true)
	waitState(a, "a1", "running")
	start(b, "b1", true)
	q := find(b, "b1")
	waitState(b, "b1", "queued")
	q = state(b, "b1")
	if !q.Heavy || q.QueuePos != 1 {
		t.Fatalf("queued task %+v", q)
	}
	var slots struct {
		HeavySlots      int `json:"heavy_slots"`
		Running, Queued int
	}
	e.must("GET", "/node/task-slots", nil, &slots)
	if slots.HeavySlots != 1 || slots.Running != 1 || slots.Queued != 1 {
		t.Fatalf("slots %+v", slots)
	}
	var nodeWide []store.Task
	e.must("GET", "/tasks?state=queued", nil, &nodeWide)
	if len(nodeWide) != 1 || nodeWide[0].ID != q.ID || nodeWide[0].AgentName != "Bravo" {
		t.Fatalf("node-wide %+v", nodeWide)
	}
	open("light")
	start(a, "light", false)
	waitState(a, "light", "exited")
	waitState(b, "b1", "queued")

	// cancelling a queued task: no process, one poke
	e.must("POST", "/tasks/"+q.ID+"/stop", nil, nil)
	waitState(b, "b1", "killed")
	eventually(t, "cancel poke", func() bool { return strings.Contains(e.transcript(b.ID), "cancelled while queued") })
	if n := strings.Count(e.transcript(b.ID), "cancelled while queued"); n != 1 {
		t.Fatalf("pokes: %d", n)
	}

	// when the runner ends, the next one starts and its exit poke arrives
	start(b, "b2", true)
	waitState(b, "b2", "queued")
	open("a1")
	waitState(a, "a1", "exited")
	waitState(b, "b2", "running")
	if strings.Contains(e.transcript(b.ID), "finished with exit code") {
		t.Fatal("premature poke for a queued task")
	}
	open("b2")
	waitState(b, "b2", "exited")
	eventually(t, "exit poke", func() bool { return strings.Contains(e.transcript(b.ID), "finished with exit code") })

	// raising the limit starts queued tasks
	start(a, "a3", true)
	waitState(a, "a3", "running")
	start(b, "b3", true)
	waitState(b, "b3", "queued")
	e.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 2}, nil)
	waitState(b, "b3", "running")
	open("a3")
	open("b3")
	waitState(a, "a3", "exited")
	waitState(b, "b3", "exited")

	// round-robin: Alfa has two waiting, Bravo one; Bravo goes before Alfa's second
	e.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 1}, nil)
	start(a, "a4", true)
	waitState(a, "a4", "running")
	start(a, "a5", true)
	waitState(a, "a5", "queued")
	start(a, "a6", true)
	waitState(a, "a6", "queued")
	start(b, "b4", true)
	waitState(b, "b4", "queued")
	open("a4")
	waitState(b, "b4", "running")
	if s := state(a, "a5").State; s != "queued" {
		t.Fatalf("a5 should still wait, is %s", s)
	}
	open("b4")
	waitState(a, "a5", "running")
	open("a5")
	waitState(a, "a6", "running")
	open("a6")
	waitState(a, "a6", "exited")
}

// A cat with only queued tasks is busy: tasks_running counts them and no idle boop fires until they are gone.
func TestQueuedTasksCountAsActive(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · qa"}, &acc)
	var p1, p2 store.Project
	e.must("POST", "/projects", map[string]any{"name": "idle-home"}, &p1)
	e.must("POST", "/projects", map[string]any{"name": "slot-holder"}, &p2)
	var pv, a, b store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{p1.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": p2.ID, "account_id": acc.ID, "name": "Holder", "task": "say hi"}, &a)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": p1.ID, "account_id": acc.ID, "name": "Waiter", "task": "say hi"}, &b)
	e.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 1}, nil)
	gate := filepath.Join(t.TempDir(), "g")
	start := func(ag store.Agent, name string) {
		args, _ := json.Marshal(map[string]any{"name": name, "heavy": true, "command": fmt.Sprintf("while [ ! -f %s ]; do sleep 0.05; done", gate+name)})
		e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "tool task_start " + string(args)}, nil)
	}
	start(a, "x1")
	eventually(t, "x1 running", func() bool { return e.m.TaskSlots().Running == 1 })
	start(b, "y1")
	eventually(t, "y1 queued", func() bool { return e.m.TaskSlots().Queued == 1 && e.status(b.ID) == "idle" })
	var got store.Agent
	e.must("GET", "/agents/"+b.ID, nil, &got)
	if got.TasksRunning != 1 || got.TasksQueued != 1 {
		t.Fatalf("tasks_running=%d tasks_queued=%d", got.TasksRunning, got.TasksQueued)
	}
	if hv, err := e.m.DB.ActiveHeavyTasks(context.Background(), b.ID); err != nil || len(hv) != 1 || hv[0].State != "queued" {
		t.Fatalf("ActiveHeavyTasks %+v %v", hv, err)
	}
	e.must("POST", "/boops", map[string]any{"name": "Waiter idle", "agent_id": pv.ID, "source": "cat_idle", "config": map[string]any{"agent": b.ID}, "prompt": "go"}, nil)
	e.must("POST", "/boops", map[string]any{"name": "Project quiet", "agent_id": pv.ID, "source": "project_idle", "config": map[string]any{"project": p1.ID}, "prompt": "go"}, nil)
	time.Sleep(800 * time.Millisecond)
	if tr := e.transcript(pv.ID); strings.Contains(tr, "Boop!") {
		t.Fatalf("idle boop fired with a queued task: %s", tr)
	}
	// cancelling the queued task makes the cat idle: both boops fire
	var ts []store.Task
	e.must("GET", "/agents/"+b.ID+"/tasks", nil, &ts)
	e.must("POST", "/tasks/"+ts[0].ID+"/stop", nil, nil)
	eventually(t, "idle boops fired", func() bool { return strings.Count(e.transcript(pv.ID), "Boop!") >= 2 })
	os.WriteFile(gate+"x1", nil, 0o644)
}

// The slot is free by the time the final task.updated (exit or failed start) is published.
func TestHeavySlotReleasedBeforeFinalEvent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · rel"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "release"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Rel", "task": "say hi"}, &ag)
	e.must("PUT", "/settings/task-limits", map[string]int{"heavy_slots": 1}, nil)
	events, unsub := e.m.Bus.Subscribe()
	defer unsub()
	final := func(id string) int { // running slots seen when the final event of task id arrives
		deadline := time.After(waitLimit)
		for {
			select {
			case ev := <-events:
				var p struct {
					TaskID string `json:"task_id"`
					State  string `json:"state"`
				}
				json.Unmarshal(ev.Payload, &p)
				if ev.Type == "task.updated" && p.TaskID == id && (p.State == "exited" || p.State == "failed") {
					var s struct {
						Running int `json:"running"`
					}
					e.must("GET", "/node/task-slots", nil, &s)
					return s.Running
				}
			case <-deadline:
				t.Fatalf("no final event for %s", id)
			}
		}
	}
	ctx := context.Background()
	ok, err := e.m.StartTask(ctx, ag.ID, core.TaskSpec{Command: "sleep 0.3", Heavy: true})
	if err != nil {
		t.Fatal(err)
	}
	if r := final(ok.ID); r != 0 {
		t.Fatalf("running=%d at the exit event", r)
	}
	bad, err := e.m.StartTask(ctx, ag.ID, core.TaskSpec{Command: "true", Heavy: true, Cwd: "no/such/dir"})
	if err != nil {
		t.Fatal(err)
	}
	if r := final(bad.ID); r != 0 {
		t.Fatalf("running=%d at the failed-start event", r)
	}
}

// A heavy task that fails to start publishes exactly one terminal task.updated.
func TestFailedHeavyStartPublishesOneTerminalUpdate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · one"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "one"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "One", "task": "say hi"}, &ag)
	events, unsub := e.m.Bus.Subscribe()
	defer unsub()
	bad, err := e.m.StartTask(context.Background(), ag.ID, core.TaskSpec{Command: "true", Heavy: true, Cwd: "no/such/dir"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	n := 0
	for {
		select {
		case ev := <-events:
			var p struct {
				TaskID string `json:"task_id"`
				State  string `json:"state"`
			}
			json.Unmarshal(ev.Payload, &p)
			if ev.Type == "task.updated" && p.TaskID == bad.ID && p.State == "failed" {
				n++
			}
			continue
		default:
		}
		break
	}
	if n != 1 {
		t.Fatalf("%d terminal updates, want 1", n)
	}
}
