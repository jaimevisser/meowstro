package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Purrvisor work queues: explicit completion advances, nothing else does; queue_drained and project_idle boops;
// pause; restart safety.
func TestWorkQueue(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "queue-home"}, &proj)
	var pv, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Second", "account_id": acc.ID}, &other)
	var kit, kit2 store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID, "parent_id": pv.ID}, &kit)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kat", "account_id": acc.ID, "parent_id": pv.ID}, &kit2)

	var qd store.Boop
	count := func(agent, s string) int { return strings.Count(e.transcript(agent), s) }
	dispatches := func() int { return count(pv.ID, "Work queue: your next item") }
	drained := func() int { // how often the standing queue_drained boop fired
		b, err := e.m.DB.GetBoop(ctx, qd.ID)
		if err != nil {
			return -1
		}
		return b.FireCount
	}
	add := func(text, mode string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text, "mode": mode}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	complete := func(id string) (store.WorkItem, bool) {
		var out struct {
			Item    store.WorkItem
			Changed bool
		}
		e.must("POST", "/work/"+id+"/complete", map[string]any{"receipt": map[string]any{"outcome": "done " + id}}, &out)
		return out.Item, out.Changed
	}
	quiet := func() { time.Sleep(400 * time.Millisecond) }
	setStatus := func(a store.Agent, st string) {
		e.m.DB.SetAgentStatus(ctx, a.ID, st, "")
		e.m.Bus.Publish("agent.updated", a.ID, proj.ID, events.AgentPatch{Status: events.Ptr(st), StatusText: events.Ptr("")})
	}

	// a standing queue_drained boop on Boss; a note never dispatches; validation
	e.must("POST", "/boops", map[string]any{"name": "Queue empty", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": pv.ID, "once": false}, "prompt": "see what is next"}, &qd)
	quiet()
	if drained() != 0 {
		t.Fatal("queue_drained fired for an empty queue at creation")
	}
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": kit.ID}}, nil); code != 400 {
		t.Fatalf("a kitten has no queue: %d", code)
	}
	if code := e.do("POST", "/agents/"+kit.ID+"/work", map[string]any{"text": "x"}, nil); code != 400 {
		t.Fatalf("kitten queue: %d", code)
	}
	note := add("remember the milk", "queue")
	var nw store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "just a thought", "intent": "note", "mode": "now"}, &nw)
	if nw.State != "saved" || nw.Intent != "note" || get(note.ID).State != "queued" && get(note.ID).State != "active" {
		t.Fatalf("note %+v", nw)
	}
	quiet()
	if nw = get(nw.ID); nw.State != "saved" {
		t.Fatalf("a note was dispatched: %+v", nw)
	}
	e.must("DELETE", "/work/"+nw.ID, nil, nil)
	complete(note.ID)
	// that completion drained the queue: one drained boop, and only one
	eventually(t, "first drain", func() bool { return drained() == 1 })

	// 1. A runs; B and C queue up behind it
	a := add("task A", "queue")
	b := add("task B", "queue")
	c := add("task C", "queue")
	eventually(t, "A dispatched", func() bool { return count(pv.ID, "task A") >= 1 })
	if a = get(a.ID); a.State != "active" || get(b.ID).State != "queued" || get(c.ID).State != "queued" {
		t.Fatalf("A %s B %s C %s", a.State, get(b.ID).State, get(c.ID).State)
	}
	if code := e.do("POST", "/work/"+a.ID+"/transfer", map[string]any{"agent_id": other.ID}, nil); code != 400 {
		t.Fatalf("transfer of the active item: %d", code)
	}

	// 2. A waits on kittens and its turn ends: nothing advances
	eventually(t, "A consumed by a turn", func() bool { return !get(a.ID).DispatchPending })
	setStatus(kit, "working")
	// the baseline counts the fake's echo of the dispatch too, which lands at the end of the turn: take it once the
	// turn is over (status idle alone can read before a queued turn has started)
	e.waitSettled(pv.ID)
	base := dispatches()
	setStatus(kit, "idle")
	quiet()
	if get(a.ID).State != "active" || get(b.ID).State != "queued" || dispatches() != base {
		t.Fatalf("advanced without a completion: A %s B %s, %d dispatches (was %d)", get(a.ID).State, get(b.ID).State, dispatches(), base)
	}
	// cancelling the turn does not advance either
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "say working on it"}, nil)
	e.must("POST", "/agents/"+pv.ID+"/cancel", nil, nil)
	quiet()
	if get(a.ID).State != "active" || get(b.ID).State != "queued" {
		t.Fatal("cancel advanced the queue")
	}

	// 3. A completes: B starts, no queue_drained
	if w, changed := complete(a.ID); !changed || w.State != "done" || !strings.Contains(string(w.Receipt), "done "+a.ID) {
		t.Fatalf("complete A %+v changed=%v", w, changed)
	}
	eventually(t, "B dispatched", func() bool { return count(pv.ID, "task B") >= 1 })
	if get(b.ID).State != "active" || get(c.ID).State != "queued" {
		t.Fatal("B should be active, C queued")
	}
	// duplicate completion events are no-ops
	e.waitSettled(pv.ID) // B's turn and its echo are over
	n := dispatches()
	for i := 0; i < 2; i++ {
		if w, changed := complete(a.ID); changed || w.State != "done" {
			t.Fatalf("duplicate completion changed %+v", w)
		}
	}
	quiet()
	if dispatches() != n || get(b.ID).State != "active" || get(c.ID).State != "queued" || drained() != 1 {
		t.Fatalf("a duplicate completion moved the queue: %d dispatches, drained %d", dispatches(), drained())
	}

	// 4. restart: a new Manager on the same database never dispatches again
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.ResumeQueues()
	m2.ResumeQueues()
	quiet()
	if dispatches() != n || get(b.ID).State != "active" || get(c.ID).State != "queued" {
		t.Fatalf("restart re-dispatched: %d dispatches (was %d)", dispatches(), n)
	}

	// 5. pause: B finishes, C stays queued until resumed
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	complete(b.ID)
	quiet()
	if get(c.ID).State != "queued" || drained() != 1 {
		t.Fatalf("paused queue advanced: C %s, drained %d", get(c.ID).State, drained())
	}
	var q core.WorkQueue
	e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
	if !q.Paused || len(q.Items) != 1 || len(q.Finished) < 2 {
		t.Fatalf("queue %+v", q)
	}
	e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil)
	eventually(t, "C dispatched after resume", func() bool { return get(c.ID).State == "active" })

	// 6. C completes with nothing next: exactly one more queue_drained
	complete(c.ID)
	eventually(t, "second drain", func() bool { return drained() == 2 })
	complete(c.ID)
	quiet()
	if drained() != 2 {
		t.Fatalf("drained %d", drained())
	}

	// 7. blocking parks an item and starts the next independent one; a blocked-only queue is not drained
	g := add("task G", "queue")
	h := add("task H", "queue")
	eventually(t, "G active", func() bool { return get(g.ID).State == "active" })
	var bl store.WorkItem
	e.must("POST", "/work/"+g.ID+"/block", map[string]any{"reason": "needs the API key"}, &bl)
	if bl.State != "waiting" || bl.BlockedReason != "needs the API key" {
		t.Fatalf("blocked %+v", bl)
	}
	eventually(t, "H active", func() bool { return get(h.ID).State == "active" })
	complete(h.ID)
	quiet()
	if drained() != 2 || get(g.ID).State != "waiting" {
		t.Fatalf("blocked-only queue drained=%d G %s", drained(), get(g.ID).State)
	}
	e.must("PATCH", "/work/"+g.ID, map[string]any{"state": "queued"}, nil) // unblocked: it runs again
	eventually(t, "G active again", func() bool { return get(g.ID).State == "active" })
	e.must("POST", "/work/"+g.ID+"/block", map[string]any{"reason": "blocked again"}, nil)
	// a waiting item can be completed directly (TestWorkParkedItemFinishAndResume has the details)
	if _, changed := complete(g.ID); !changed || get(g.ID).State != "done" {
		t.Fatalf("completing a waiting item: %s", get(g.ID).State)
	}
	eventually(t, "third drain", func() bool { return drained() == 3 })

	// 8. completion respects a linked assignment's requirements
	asg, err := e.m.OpenAssignment(ctx, kit, core.AssignmentSpec{Goal: "look into it", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	var gated store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "gated", "assignment_id": asg.ID}, &gated)
	if code := e.do("POST", "/work/"+gated.ID+"/complete", map[string]any{}, nil); code != 400 || get(gated.ID).State != "active" {
		t.Fatalf("gated completion: %d %s", code, get(gated.ID).State)
	}
	if _, err := e.m.AckAssignment(ctx, kit.ID, asg.ID, "user", "ok"); err != nil {
		t.Fatal(err)
	}
	if _, changed := complete(gated.ID); !changed {
		t.Fatal("completion after the review gate was met")
	}
	eventually(t, "fourth drain", func() bool { return drained() == 4 })
	e.must("DELETE", "/boops/"+qd.ID, nil, nil)
	if !strings.Contains(e.transcript(pv.ID), "work queue is drained") {
		t.Fatal("drained boop text missing")
	}

	// 9. reorder, edit, transfer, the MCP tools
	x1 := add("x1", "later")
	x2 := add("x2", "later")
	if x1.State != "saved" {
		t.Fatalf("later: %+v", x1)
	}
	e.must("PATCH", "/work/"+x2.ID, map[string]any{"text": "x2 edited", "state": "queued"}, nil)
	eventually(t, "x2 active", func() bool { return get(x2.ID).State == "active" })
	e.must("POST", "/work/"+x1.ID+"/transfer", map[string]any{"agent_id": other.ID}, &x1)
	if x1.AgentID != other.ID || x1.State != "saved" {
		t.Fatalf("transfer %+v", x1)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool work_add {"text":"from a tool","mode":"next"}`}, nil)
	eventually(t, "tool-added item", func() bool {
		e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
		return len(q.Items) == 2 && q.Items[1].Text == "from a tool"
	})
	e.must("POST", "/agents/"+pv.ID+"/work/reorder", map[string]any{"ids": []string{q.Items[1].ID}}, &q)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool work_complete {"item":"` + x2.ID + `","receipt":{"outcome":"by tool"}}`}, nil)
	eventually(t, "tool completion started the next", func() bool { return get(x2.ID).State == "done" && get(q.Items[1].ID).State == "active" })

	// 10. project_idle waits for every other working cat on the project
	setStatus(kit, "working")
	setStatus(kit2, "working")
	var pi store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Project quiet", "agent_id": pv.ID, "source": "project_idle", "config": map[string]any{"project": "queue-home"}, "prompt": "review"}, &pi)
	idleFired := func() int { return count(pv.ID, "is idle: no cat is working on it.") } // 2 per poke: system note + prompt
	quiet()
	setStatus(kit, "idle")
	quiet()
	if idleFired() != 0 {
		t.Fatal("project_idle fired while another cat still works on the project")
	}
	// a background task keeps the project busy (blue dot in the UI): it starts before kit2 goes idle, so the project
	// never looks idle in between (any event in that gap would rightly fire project_idle)
	tk, err := e.m.DB.CreateTask(ctx, store.Task{AgentID: kit2.ID, Name: "bg", Command: "sleep", State: "running"})
	if err != nil {
		t.Fatal(err)
	}
	e.m.Bus.Publish("task.updated", kit2.ID, proj.ID, events.TaskUpdate{TaskID: tk.ID, State: "running"})
	setStatus(kit2, "idle")
	quiet()
	if idleFired() != 0 {
		t.Fatal("project_idle fired with a background task running")
	}
	e.m.DB.FinishTask(ctx, tk.ID, "done", nil)
	e.m.Bus.Publish("task.updated", kit2.ID, proj.ID, events.TaskUpdate{TaskID: tk.ID, State: "done"})
	eventually(t, "project idle", func() bool { return idleFired() >= 1 })
	eventually(t, "once boop deleted", func() bool { _, err := e.m.DB.GetBoop(ctx, pi.ID); return err != nil })
}

// Work queue hardening: completion needs the active item, the assignment gate fails closed, a cancel hold is
// durable, now/next never preempt, and a dispatch is acknowledged only when its turn starts.
func TestWorkQueueHardening(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "hard-home"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	var kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID, "parent_id": pv.ID}, &kit)
	var qd store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Drained", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": pv.ID, "once": false}}, &qd)
	drained := func() int { b, _ := e.m.DB.GetBoop(ctx, qd.ID); return b.FireCount }
	add := func(text, mode string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text, "mode": mode}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	state := func(id string) string { return get(id).State }
	quiet := func() { time.Sleep(400 * time.Millisecond) }
	queue := func() core.WorkQueue {
		var q core.WorkQueue
		e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
		return q
	}
	finish := func(id string) { e.must("POST", "/work/"+id+"/complete", map[string]any{}, nil) }

	// 1. a saved note never completes nor fires queue_drained; a queued item completes without touching the active one
	var note store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "a note", "intent": "note"}, &note)
	if code := e.do("POST", "/work/"+note.ID+"/complete", map[string]any{}, nil); code != 400 || state(note.ID) != "saved" {
		t.Fatalf("completing a saved note: %d %s", code, state(note.ID))
	}
	a := add("A", "queue")
	q := add("Q", "queue")
	b := add("B", "queue")
	if code := e.do("POST", "/work/"+q.ID+"/complete", map[string]any{}, nil); code != 200 || state(q.ID) != "done" {
		t.Fatalf("completing a queued item: %d %s", code, state(q.ID))
	}
	quiet()
	if drained() != 0 || state(a.ID) != "active" || state(b.ID) != "queued" {
		t.Fatalf("drained %d, A %s, B %s", drained(), state(a.ID), state(b.ID))
	}

	// 2. the gate fails closed: stale link (superseded assignment) and a lookup error both refuse
	asg, err := e.m.OpenAssignment(ctx, kit, core.AssignmentSpec{Goal: "one", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	e.must("PATCH", "/work/"+a.ID, map[string]any{"assignment_id": asg.ID}, nil)
	if _, err := e.m.OpenAssignment(ctx, kit, core.AssignmentSpec{Goal: "two", Kind: "research"}); err != nil { // closes "one"
		t.Fatal(err)
	}
	if code := e.do("POST", "/work/"+a.ID+"/complete", map[string]any{}, nil); code != 400 || state(a.ID) != "active" {
		t.Fatalf("superseded link completed: %d %s", code, state(a.ID))
	}
	if _, err := e.m.DB.Exec(`UPDATE work_item SET assignment_id='01NOSUCHASSIGNMENT0000000' WHERE id=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if code := e.do("POST", "/work/"+a.ID+"/complete", map[string]any{}, nil); code != 400 || state(a.ID) != "active" {
		t.Fatalf("dangling link completed: %d %s", code, state(a.ID))
	}
	e.must("PATCH", "/work/"+a.ID, map[string]any{"assignment_id": ""}, nil) // cleared by the user: completes
	finish(a.ID)
	eventually(t, "B active", func() bool { return state(b.ID) == "active" })

	// 3. cancel hold is durable: B cancelled, C queued behind it, a restart and a new item start nothing
	c := add("C", "queue")
	e.must("PATCH", "/work/"+b.ID, map[string]any{"state": "cancelled"}, nil)
	if q := queue(); !q.Hold {
		t.Fatalf("no hold after cancelling the active item: %+v", q)
	}
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.ResumeQueues()
	d := add("D", "queue")
	quiet()
	if state(c.ID) != "queued" || state(d.ID) != "queued" {
		t.Fatalf("hold lost: C %s D %s", state(c.ID), state(d.ID))
	}
	// "now"/"next" never touch the active item, and respect the user's pause
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	if code := e.do("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool work_next {}`}, nil); code >= 300 {
		t.Fatal(code)
	}
	eventually(t, "work_next refused while paused", func() bool { return strings.Contains(e.transcript(pv.ID), "paused your queue") })
	if state(c.ID) != "queued" {
		t.Fatal("MCP work_next started an item of a paused queue")
	}
	e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil) // resume lifts the hold and starts C
	eventually(t, "C active", func() bool { return state(c.ID) == "active" })
	now := add("now item", "now")
	if state(c.ID) != "active" || state(now.ID) != "queued" || queue().Items[1].ID != now.ID {
		t.Fatalf("now preempted or misplaced: C %s now %s", state(c.ID), state(now.ID))
	}
	finish(c.ID)
	eventually(t, "now item runs first", func() bool { return state(now.ID) == "active" })
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	finish(now.ID)
	e2 := add("paused now", "now")
	quiet()
	if state(e2.ID) != "queued" {
		t.Fatal("now ignored the user's pause")
	}
	e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil)
	eventually(t, "resumed", func() bool { return state(e2.ID) == "active" })

	// 4. the dispatch is acknowledged by its turn, not by queuing it
	finish(e2.ID)
	eventually(t, "queue runs", func() bool { return state(d.ID) == "active" })
	finish(d.ID)
	e.waitSettled(pv.ID)
	// crash before the ack: the item is active, nothing is in memory (as after a restart)
	f := add("F", "later")
	e.must("PATCH", "/work/"+f.ID, map[string]any{"state": "saved"}, nil)
	if _, err := e.m.DB.Exec(`UPDATE work_item SET state='queued' WHERE id=?`, f.ID); err != nil {
		t.Fatal(err)
	}
	if w, ok, err := e.m.DB.ClaimNextWork(ctx, pv.ID, false, false); err != nil || !ok || w.ID != f.ID {
		t.Fatalf("claim: %v %v %+v", err, ok, w)
	}
	if !get(f.ID).DispatchPending {
		t.Fatal("a claimed but undelivered item is not flagged dispatch_pending")
	}
	sent := func() int { return strings.Count(e.transcript(pv.ID), "(id "+f.ID+",") }
	e.m.ResumeQueues()
	e.m.ResumeQueues() // a second start finds the message queued or consumed: never a second copy
	eventually(t, "turn started on it", func() bool { return !get(f.ID).DispatchPending })
	// the ack is at the start of the turn; the fake echoes the prompt at its end ("You said: ..."), so count the
	// copies once the turn is over
	e.waitSettled(pv.ID)
	n := sent()
	e.m.ResumeQueues()
	var out struct{ Queued bool }
	e.must("POST", "/work/"+f.ID+"/redeliver", nil, &out)
	quiet()
	e.waitSettled(pv.ID) // a wrongly queued copy would have run by now
	if out.Queued || sent() != n || n == 0 {
		t.Fatalf("duplicate after the ack: queued=%v copies %d (was %d)", out.Queued, sent(), n)
	}
	// cancel before the turn starts loses the in-memory message: flagged, then re-delivered on request, once
	finish(f.ID)
	g := add("G", "queue")
	eventually(t, "G active and consumed", func() bool { w := get(g.ID); return w.State == "active" && !w.DispatchPending })
	finish(g.ID)
	h := add("H", "queue")
	if w, _ := e.m.DB.GetWorkItem(ctx, h.ID); w.State == "active" {
		e.m.DB.Exec(`UPDATE work_item SET dispatched_at=0 WHERE id=?`, h.ID) // the turn had not started
		e.m.Cancel(pv.ID)
	}
	e.m.DB.Exec(`UPDATE work_item SET dispatched_at=0 WHERE id=?`, h.ID)
	if !get(h.ID).DispatchPending {
		t.Fatal("not flagged after a cancel")
	}
	e.must("POST", "/work/"+h.ID+"/redeliver", nil, &out)
	if !out.Queued {
		t.Fatal("redeliver did not queue")
	}
	eventually(t, "H consumed", func() bool { return !get(h.ID).DispatchPending })
	if code := e.do("POST", "/work/"+b.ID+"/redeliver", nil, nil); code != 400 {
		t.Fatalf("redeliver of a cancelled item: %d", code)
	}
}

// project_idle counts its recipient like any cat, and a recurring boop does not loop on its own wake.
func TestProjectIdleRecipient(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "idle-home"}, &proj)
	var pv, kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID}, &kit)
	set := func(a store.Agent, st string) {
		e.m.DB.SetAgentStatus(ctx, a.ID, st, "")
		e.m.Bus.Publish("agent.updated", a.ID, proj.ID, events.AgentPatch{Status: events.Ptr(st), StatusText: events.Ptr("")})
	}
	fires := func(id string) int {
		b, err := e.m.DB.GetBoop(ctx, id)
		if err != nil {
			return -1
		}
		return b.FireCount
	}

	// the owner working alone holds the boop back; it fires once the owner stops
	set(pv, "working")
	var once store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Quiet", "agent_id": pv.ID, "source": "project_idle", "config": map[string]any{"project": proj.ID}}, &once)
	time.Sleep(400 * time.Millisecond)
	if _, err := e.m.DB.GetBoop(ctx, once.ID); err != nil {
		t.Fatal("fired while its owner was working")
	}
	set(pv, "idle")
	eventually(t, "fired when the owner stopped", func() bool { _, err := e.m.DB.GetBoop(ctx, once.ID); return err != nil })

	// the wake's turn is over: "Quiet" is in the transcript (the poke's system line) and the status reads idle
	// before that turn has even started, and a late turn would re-arm the recurring boop below
	e.waitOn("first wake finished", func() bool { return strings.Contains(e.transcript(pv.ID), "Quiet") && e.settled(pv.ID) })
	// recurring: its own wake (the owner works, then idles) must not fire it again
	var rec store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Again", "agent_id": pv.ID, "source": "project_idle", "config": map[string]any{"project": proj.ID, "once": false}, "prompt": "go"}, &rec)
	eventually(t, "first fire", func() bool { return fires(rec.ID) == 1 })
	e.waitOn("wake finished", func() bool { return strings.Contains(e.transcript(pv.ID), "go") && e.settled(pv.ID) })
	time.Sleep(600 * time.Millisecond) // nothing more may fire (a negative check)
	if fires(rec.ID) != 1 {
		t.Fatalf("looped on its own wake: %d fires", fires(rec.ID))
	}
	// real activity re-arms it
	set(kit, "working")
	time.Sleep(300 * time.Millisecond)
	set(kit, "idle")
	eventually(t, "re-armed by another cat", func() bool { return fires(rec.ID) == 2 })
}

// The dispatch message reaches the provider only through the atomic ack: cancelled, blocked or completed items
// are dropped from the batch while chat is kept; the ack publishes work.updated; cancel + hold is one transaction.
func TestWorkDispatchGuard(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	add := func(text string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	// what the provider actually saw: the Fake echoes unscripted prompts as assistant text
	assistant := func() string {
		var ms []store.Message
		e.must("GET", "/agents/"+pv.ID+"/messages", nil, &ms)
		var sb strings.Builder
		for _, m := range ms {
			if m.Role == "assistant" {
				sb.WriteString(string(m.Content) + "\n")
			}
		}
		return sb.String()
	}
	// busy starts a turn that holds until the returned release is called: a timed sleep can end under load before
	// the test has queued its work behind it
	nbusy := 0
	busy := func() (release func()) {
		nbusy++
		file := filepath.Join(t.TempDir(), "release")
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf("await %s\nsay busy-%d", file, nbusy)}, nil)
		e.waitOn("busy turn running", func() bool { return e.status(pv.ID) == "working" })
		return func() {
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	resume := func() { e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil) }

	for i, how := range []string{"cancel", "block", "complete"} {
		secret := "SECRET-" + how
		chat := "plain-chat-" + how
		release := busy()
		w := add(secret)
		if !get(w.ID).DispatchPending {
			t.Fatalf("%s: not dispatch_pending behind a running turn", how)
		}
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": chat}, nil) // queued after the work prompt
		switch how {
		case "cancel":
			e.must("PATCH", "/work/"+w.ID, map[string]any{"state": "cancelled"}, nil)
		case "block":
			e.must("POST", "/work/"+w.ID+"/block", map[string]any{"reason": "later"}, nil)
		case "complete":
			e.must("POST", "/work/"+w.ID+"/complete", map[string]any{}, nil)
		}
		release()
		e.waitOn(how+": chat reached the provider", func() bool { return strings.Contains(assistant(), "You said: "+chat) })
		e.waitSettled(pv.ID)
		if strings.Contains(assistant(), secret) {
			t.Fatalf("%s: the dropped item's text reached the provider:\n%s", how, assistant())
		}
		if strings.Contains(assistant(), "Work queue: your next item") {
			t.Fatalf("%s: a dispatch prompt reached the provider", how)
		}
		_ = i
		resume() // lift the hold of the cancel round
	}
	// a batch of only dropped prompts runs no turn at all
	before := strings.Count(assistant(), "You said:")
	release := busy()
	w := add("SECRET-alone")
	e.must("PATCH", "/work/"+w.ID, map[string]any{"state": "cancelled"}, nil)
	release()
	e.waitSettled(pv.ID)
	if strings.Count(assistant(), "You said:") != before || strings.Contains(assistant(), "SECRET-alone") {
		t.Fatal("an empty batch ran a provider turn")
	}
	resume()

	// the ack reaches the provider and publishes work.updated with dispatch_pending cleared
	ch, cancel := e.m.Bus.Subscribe()
	defer cancel()
	release = busy()
	p := add("PROVIDER-SEES-THIS")
	release()
	got := false
	deadline := time.After(waitLimit)
	for !got {
		select {
		case ev := <-ch:
			var q core.WorkQueue
			if ev.Type == "work.updated" && json.Unmarshal(ev.Payload, &q) == nil {
				for _, it := range q.Items {
					got = got || it.ID == p.ID && it.State == "active" && !it.DispatchPending
				}
			}
		case <-deadline:
			t.Fatal("no work.updated after the ack")
		}
	}
	eventually(t, "provider got the item", func() bool { return strings.Contains(assistant(), "PROVIDER-SEES-THIS") })
	e.must("POST", "/work/"+p.ID+"/complete", map[string]any{}, nil)

	// cancel + hold is one transaction: a concurrent enqueue never starts anything, and neither does a restart
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	for i := 0; i < 15; i++ {
		a := add(fmt.Sprintf("A%d", i))
		c := add(fmt.Sprintf("C%d", i))
		var wg sync.WaitGroup
		var d store.WorkItem
		wg.Add(2)
		go func() { defer wg.Done(); e.do("PATCH", "/work/"+a.ID, map[string]any{"state": "cancelled"}, nil) }()
		go func() {
			defer wg.Done()
			e.do("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": fmt.Sprintf("D%d", i)}, &d)
		}()
		wg.Wait()
		m2.ResumeQueues()
		e.m.ResumeQueues()
		// D may have been claimed before the cancel (then it is the active item, and A is not): the invariant is
		// that after the cancel nothing new starts
		var q core.WorkQueue
		e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
		active := 0
		for _, it := range q.Items {
			if it.State == "active" {
				active++
			}
		}
		if get(a.ID).State != "cancelled" || active > 1 || (get(c.ID).State == "active") || (!q.Hold && active == 0) {
			t.Fatalf("round %d: A %s C %s active %d hold %v", i, get(a.ID).State, get(c.ID).State, active, q.Hold)
		}
		// clean up for the next round
		for _, it := range q.Items {
			if it.State == "active" {
				e.must("PATCH", "/work/"+it.ID, map[string]any{"state": "cancelled"}, nil)
			} else {
				e.must("DELETE", "/work/"+it.ID, nil, nil)
			}
		}
		resume()
		eventually(t, "round clean", func() bool { e.must("GET", "/agents/"+pv.ID+"/work", nil, &q); return len(q.Items) == 0 })
	}

	// self-transfer is refused before any change: order stays, nothing dispatches, no work.updated
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	t1, t2, t3 := add("T1"), add("T2"), add("T3")
	ch2, cancel2 := e.m.Bus.Subscribe()
	defer cancel2()
	if code := e.do("POST", "/work/"+t1.ID+"/transfer", map[string]any{"agent_id": pv.ID}, nil); code != 400 {
		t.Fatalf("self-transfer: %d", code)
	}
	var q core.WorkQueue
	e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
	if len(q.Items) != 3 || q.Items[0].ID != t1.ID || q.Items[1].ID != t2.ID || q.Items[2].ID != t3.ID || q.Items[0].State != "queued" {
		t.Fatalf("order changed: %+v", q.Items)
	}
	select {
	case ev := <-ch2:
		if ev.Type == "work.updated" {
			t.Fatal("work.updated after a refused self-transfer")
		}
	case <-time.After(300 * time.Millisecond):
	}
	_ = ctx
}

// Blocking a dispatch-pending item and requeueing it (edited) while the previous turn still runs: the stale
// generation is dropped, the new one is queued, and only the edited text reaches the provider, once.
func TestWorkRequeueWhilePending(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	assistant := func() string {
		var ms []store.Message
		e.must("GET", "/agents/"+pv.ID+"/messages", nil, &ms)
		var sb strings.Builder
		for _, m := range ms {
			if m.Role == "assistant" {
				sb.WriteString(string(m.Content) + "\n")
			}
		}
		return sb.String()
	}
	// the busy turn holds until released: a timed sleep can end under load before the edits below are made
	release := filepath.Join(t.TempDir(), "release")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "await " + release + "\nsay busy"}, nil)
	e.waitOn("busy", func() bool { return e.status(pv.ID) == "working" })
	var b store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "OLD-B-TEXT"}, &b)
	if !get(b.ID).DispatchPending {
		t.Fatal("not pending behind the busy turn")
	}
	startedBefore := get(b.ID).StartedAt
	e.must("POST", "/work/"+b.ID+"/block", map[string]any{"reason": "think"}, nil)
	e.must("PATCH", "/work/"+b.ID, map[string]any{"text": "NEW-B-TEXT", "state": "queued"}, nil)
	if w := get(b.ID); w.State != "active" || !w.DispatchPending || w.StartedAt <= startedBefore {
		t.Fatalf("requeued item %+v (started before %d)", w, startedBefore)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.waitOn("consumed without manual redelivery", func() bool { return !get(b.ID).DispatchPending })
	e.waitOn("edited text reached the provider", func() bool { return strings.Contains(assistant(), "NEW-B-TEXT") })
	e.waitSettled(pv.ID)
	if strings.Contains(assistant(), "OLD-B-TEXT") || strings.Count(assistant(), "NEW-B-TEXT") != 1 {
		t.Fatalf("provider input wrong:\n%s", assistant())
	}
	if get(b.ID).State != "active" {
		t.Fatal("B is not active")
	}
}

// A work item captured from a text selection keeps its extended source_ref (agent_id, quote, quote_truncated)
// byte for byte, whitespace and unicode included; old {kind,id} refs and edits of the text leave it alone.
func TestWorkSourceRefSelection(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	quote := "  keep  this\n\texactly é 🐾  " + strings.Repeat("x", 990)
	ref := map[string]any{"kind": "message", "id": "M1", "agent_id": pv.ID, "quote": quote, "quote_truncated": true}
	var w store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "  selected text\n", "mode": "later", "source_ref": ref}, &w)
	var got store.WorkItem
	e.must("GET", "/work/"+w.ID, nil, &got)
	if got.Text != "  selected text\n" || w.Text != got.Text {
		t.Fatalf("the brief must be stored exactly as given, got %q (post answered %q)", got.Text, w.Text)
	}
	var back map[string]any
	if err := json.Unmarshal(got.SourceRef, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, ref) {
		t.Fatalf("source_ref changed on the way: %v", back)
	}
	e.must("PATCH", "/work/"+w.ID, map[string]any{"text": "\tedited brief\n  indented\n"}, &got)
	if got.Text != "\tedited brief\n  indented\n" {
		t.Fatalf("an edit must keep the text exactly, got %q", got.Text)
	}
	e.must("GET", "/work/"+w.ID, nil, &got)
	if got.Text != "\tedited brief\n  indented\n" {
		t.Fatalf("stored edit changed: %q", got.Text)
	}
	if code := e.do("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": " \n\t "}, nil); code != 400 {
		t.Fatalf("blank brief: want 400 got %d", code)
	}
	if code := e.do("PATCH", "/work/"+w.ID, map[string]any{"text": "  \n"}, nil); code != 400 {
		t.Fatalf("blank brief: want 400 got %d", code)
	}
	if !reflect.DeepEqual(mustJSONMap(t, got.SourceRef), ref) {
		t.Fatalf("editing the text must keep the source: %s", got.SourceRef)
	}
	// an old-format ref is still accepted as is
	var old store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "old", "mode": "later", "source_ref": map[string]any{"kind": "purr", "id": "P1"}}, &old)
	if !reflect.DeepEqual(mustJSONMap(t, old.SourceRef), map[string]any{"kind": "purr", "id": "P1"}) {
		t.Fatalf("old ref: %s", old.SourceRef)
	}
}

// A queued selection (code, indentation, trailing newline) is stored and dispatched byte for byte.
func TestWorkTextKeptExactlyAndDispatched(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	text := "    if x {\n        return 1\n    }\n"
	var w store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text, "mode": "queue"}, &w)
	var got store.WorkItem
	e.must("GET", "/work/"+w.ID, nil, &got)
	if got.Text != text {
		t.Fatalf("stored %q, want %q", got.Text, text)
	}
	enc, _ := json.Marshal(text)
	want := string(enc[1 : len(enc)-1])
	eventually(t, "the dispatch carries the brief byte for byte", func() bool {
		return strings.Contains(e.transcript(pv.ID), "your next item (id "+w.ID+", intent: do).\\n\\n"+want+"\\n\\n")
	})
}

func mustJSONMap(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// A parked (waiting) item can be finished by its Purrvisor without disturbing the active item, and work_next
// resumes a parked item once the active slot is free (named with item, or the oldest one when nothing is queued).
func TestWorkParkedItemFinishAndResume(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "parked-home"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	var qd store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Drained", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": pv.ID, "once": false}}, &qd)
	drained := func() int { b, _ := e.m.DB.GetBoop(ctx, qd.ID); return b.FireCount }
	add := func(text string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	state := func(id string) string { return get(id).State }
	tool := func(line string) { // one MCP call by Boss, in its own turn
		n := strings.Count(e.transcript(pv.ID), "tool_result")
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool " + line}, nil)
		eventually(t, "tool ran: "+line, func() bool { return strings.Count(e.transcript(pv.ID), "tool_result") > n })
		eventually(t, "boss idle", func() bool { return e.status(pv.ID) == "idle" })
	}
	quiet := func() { time.Sleep(400 * time.Millisecond) }

	// A runs, B queues; Boss parks A: B starts
	a := add("item A")
	b := add("item B")
	eventually(t, "A active", func() bool { return state(a.ID) == "active" })
	tool(`work_block {"item":"` + a.ID + `","reason":"waiting on CI"}`)
	eventually(t, "B active", func() bool { return state(a.ID) == "waiting" && state(b.ID) == "active" })

	// the parked A is finished by Boss while B is active: A done with its receipt, B untouched
	tool(`work_complete {"item":"` + a.ID + `","receipt":{"outcome":"CI went green"}}`)
	if w := get(a.ID); w.State != "done" || !strings.Contains(string(w.Receipt), "CI went green") {
		t.Fatalf("parked item not completed: %+v", w)
	}
	quiet()
	if state(b.ID) != "active" || drained() != 0 {
		t.Fatalf("completing a parked item disturbed the queue: B %s drained %d", state(b.ID), drained())
	}

	// C is parked straight from the queue; it cannot be resumed while B holds the slot
	c := add("item C")
	tool(`work_block {"item":"` + c.ID + `","reason":"needs a decision"}`)
	if state(c.ID) != "waiting" {
		t.Fatalf("C %s", state(c.ID))
	}
	tool(`work_next {"item":"` + c.ID + `"}`)
	if !strings.Contains(e.transcript(pv.ID), "is active: complete or block it before resuming another") || state(c.ID) != "waiting" {
		t.Fatalf("resumed while another item is active: C %s", state(c.ID))
	}

	// B completes: nothing queued, and a parked item is never resumed automatically (nor is the queue drained)
	e.must("POST", "/work/"+b.ID+"/complete", map[string]any{}, nil)
	quiet()
	if state(c.ID) != "waiting" || drained() != 0 {
		t.Fatalf("after B: C %s drained %d", state(c.ID), drained())
	}
	// work_next with nothing queued resumes the oldest parked item and dispatches it
	tool(`work_next {}`)
	if w := get(c.ID); w.State != "active" || w.BlockedReason != "" {
		t.Fatalf("work_next did not resume C: %+v", w)
	}
	eventually(t, "C dispatched", func() bool { return strings.Contains(e.transcript(pv.ID), "Work queue: your next item (id "+c.ID) })

	// a named item wins over the queue order: park C and D (D queued behind C), resume D by name
	d := add("item D")
	tool(`work_block {"item":"` + c.ID + `","reason":"still needs a decision"}`)
	eventually(t, "D active", func() bool { return state(d.ID) == "active" })
	tool(`work_block {"item":"` + d.ID + `","reason":"waiting on review"}`)
	tool(`work_next {"item":"` + d.ID + `"}`)
	if state(d.ID) != "active" || state(c.ID) != "waiting" {
		t.Fatalf("named resume: C %s D %s", state(c.ID), state(d.ID))
	}
	// completing the last items drains the queue once; a done item cannot be resumed
	tool(`work_complete {"item":"` + d.ID + `"}`)
	tool(`work_complete {"item":"` + c.ID + `"}`)
	eventually(t, "drained once", func() bool { return drained() == 1 })
	tool(`work_next {"item":"` + a.ID + `"}`)
	if !strings.Contains(e.transcript(pv.ID), "only a waiting or queued item of this queue") || state(a.ID) != "done" {
		t.Fatalf("resumed a done item: A %s", state(a.ID))
	}
	if code := e.do("POST", "/agents/"+pv.ID+"/work/next", nil, nil); code != 200 {
		t.Fatalf("next on an empty queue: %d", code)
	}
}

// A saved item (kept for later) can be finished by work_complete with its receipt, e.g. when a kitten already did it.
func TestWorkCompleteSavedItem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "saved-home"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	var w store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "later thing", "mode": "later"}, &w)
	if w.State != "saved" {
		t.Fatalf("want saved, got %s", w.State)
	}
	e.must("POST", "/work/"+w.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "a kitten did it"}}, nil)
	e.must("GET", "/work/"+w.ID, nil, &w)
	if w.State != "done" || !strings.Contains(string(w.Receipt), "a kitten did it") {
		t.Fatalf("saved item not completed: %+v", w)
	}
}
