package api_test

import (
	"sync"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/core/keepawake"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// awakeProc is a fake caffeinate: it lives until it is killed.
type awakeProc struct {
	once sync.Once
	done chan struct{}
}

func (p *awakeProc) Kill() error           { p.once.Do(func() { close(p.done) }); return nil }
func (p *awakeProc) Done() <-chan struct{} { return p.done }

// awakeStarter records the children the node starts.
type awakeStarter struct {
	mu    sync.Mutex
	procs []*awakeProc
}

func (s *awakeStarter) start(pid int) (keepawake.Process, error) {
	p := &awakeProc{done: make(chan struct{})}
	s.mu.Lock()
	s.procs = append(s.procs, p)
	s.mu.Unlock()
	return p, nil
}

func (s *awakeStarter) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.procs)
}

type keepAwakeSetting struct {
	KeepAwake    bool `json:"keep_awake"`
	KeepingAwake bool `json:"keeping_awake"`
}

func (e *env) keepingAwake() bool {
	var info struct {
		KeepingAwake bool `json:"keeping_awake"`
	}
	e.must("GET", "/info", nil, &info)
	return info.KeepingAwake
}

// A running background task holds the assertion (shown in GET /info), the node keeps it through the grace
// period after the task ends, and releases it after.
func TestKeepAwakeFollowsTasks(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	st := &awakeStarter{}
	e := newEnvOpts(t, envOpts{clock: clk, keepAwake: st.start})
	var set keepAwakeSetting
	e.must("GET", "/settings/keep-awake", nil, &set)
	if !set.KeepAwake || set.KeepingAwake {
		t.Fatalf("fresh node: %+v, want on and not holding", set)
	}
	if e.keepingAwake() {
		t.Fatal("holding the Mac awake on an idle node")
	}

	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "demo"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": `tool task_start {"name":"nap","command":"sleep 300"}`}, &ag)
	e.waitOn("the node holds the assertion", e.keepingAwake)
	e.waitSettled(ag.ID) // the turn is over; only the task keeps the node busy
	var tasks []store.Task
	e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
	if len(tasks) != 1 || tasks[0].State != "running" {
		t.Fatalf("tasks %+v", tasks)
	}
	e.m.Awake.Check()
	if !e.keepingAwake() {
		t.Fatal("released while a task runs")
	}
	if n := st.count(); n != 1 {
		t.Fatalf("%d children started, want one", n)
	}

	e.must("POST", "/tasks/"+tasks[0].ID+"/stop", nil, nil)
	e.waitTaskEnded(tasks[0].ID) // a stopped task does not wake the cat
	e.m.Awake.Check()            // idle now: the grace period starts
	if err := clk.WaitTimer(keepawake.Grace, waitLimit); err != nil {
		t.Fatal(err)
	}
	if !e.keepingAwake() {
		t.Fatal("released before the grace period ended")
	}
	clk.Advance(keepawake.Grace)
	e.waitOn("the assertion is released", func() bool { return !e.keepingAwake() })
	if n := st.count(); n != 1 {
		t.Fatalf("%d children started, want one", n)
	}
}

func TestKeepAwakeOptOut(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	st := &awakeStarter{}
	e := newEnvOpts(t, envOpts{clock: clk, keepAwake: st.start})
	var set keepAwakeSetting
	e.must("PUT", "/settings/keep-awake", map[string]any{"keep_awake": false}, &set)
	if set.KeepAwake {
		t.Fatalf("setting not saved: %+v", set)
	}
	e.must("GET", "/settings/keep-awake", nil, &set)
	if set.KeepAwake {
		t.Fatalf("setting not kept: %+v", set)
	}

	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "demo"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": `tool task_start {"name":"nap","command":"sleep 300"}`}, &ag)
	e.waitSettled(ag.ID)
	var tasks []store.Task
	e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
	if len(tasks) != 1 || tasks[0].State != "running" {
		t.Fatalf("tasks %+v", tasks)
	}
	e.m.Awake.Check()
	if st.count() != 0 || e.keepingAwake() {
		t.Fatal("asserted with keep_awake off")
	}

	// switching it on while the task runs takes the assertion at once; off again releases it at once
	e.must("PUT", "/settings/keep-awake", map[string]any{"keep_awake": true}, &set)
	if !set.KeepAwake || !set.KeepingAwake || st.count() != 1 {
		t.Fatalf("after switching on: %+v, %d children", set, st.count())
	}
	e.must("PUT", "/settings/keep-awake", map[string]any{"keep_awake": false}, &set)
	if set.KeepingAwake {
		t.Fatalf("still holding after switching off: %+v", set)
	}
	e.must("POST", "/tasks/"+tasks[0].ID+"/stop", nil, nil)
}
