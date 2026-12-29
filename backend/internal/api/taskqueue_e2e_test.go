package api_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestHeavyTaskQueue(t *testing.T) {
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
