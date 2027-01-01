package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Shared backlog: capture, eligibility, atomic claim into the personal work queue, dependencies, return rules, restart.
func TestBacklogWork(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "backlog-home"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "elsewhere"}, &other)
	mkpv := func(name string, pids ...string) store.Agent {
		var a store.Agent
		e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": pids, "name": name, "account_id": acc.ID}, &a)
		return a
	}
	ann, bob, out := mkpv("Ann", proj.ID), mkpv("Bob", proj.ID), mkpv("Out", other.ID)
	var kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID, "parent_id": ann.ID}, &kit)
	base := "/projects/" + proj.ID + "/backlog"
	add := func(body map[string]any) store.BacklogItem {
		var b store.BacklogItem
		e.must("POST", base, body, &b)
		return b
	}
	get := func(id string) store.BacklogItem {
		var b store.BacklogItem
		e.must("GET", "/backlog/"+id, nil, &b)
		return b
	}
	claim := func(id, agent string) (int, struct {
		Item     store.BacklogItem `json:"item"`
		WorkItem store.WorkItem    `json:"work_item"`
		Error    any               `json:"error"`
	}) {
		var r struct {
			Item     store.BacklogItem `json:"item"`
			WorkItem store.WorkItem    `json:"work_item"`
			Error    any               `json:"error"`
		}
		return e.do("POST", "/backlog/"+id+"/claim", map[string]any{"agent_id": agent}, &r), r
	}
	dispatches := func(a store.Agent) int { return strings.Count(e.transcript(a.ID), "Work queue: your next item") }
	complete := func(id string) {
		e.must("POST", "/work/"+id+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	}

	// capture + validation
	if c := e.do("POST", base, map[string]any{"text": "  \n"}, nil); c != 400 {
		t.Fatalf("blank: %d", c)
	}
	if c := e.do("POST", base, map[string]any{"text": "x", "intent": "note"}, nil); c != 400 {
		t.Fatalf("note intent: %d", c)
	}
	if c := e.do("POST", base, map[string]any{"text": "x", "assignee_agent_id": out.ID}, nil); c != 400 {
		t.Fatalf("assignee without project access: %d", c)
	}
	if c := e.do("POST", base, map[string]any{"text": "x", "assignee_agent_id": kit.ID}, nil); c != 400 {
		t.Fatalf("assignee kitten: %d", c)
	}
	named := add(map[string]any{"text": "  for Ann\n", "assignee_agent_id": ann.ID, "priority": 5, "labels": []string{"a", "a", " b "}})
	if named.Text != "  for Ann\n" || named.AssigneeAgentID != ann.ID || named.Priority != 5 || len(named.Labels) != 2 || named.CreatedBy != "user" || named.Status != "open" {
		t.Fatalf("named %+v", named)
	}
	anyone := add(map[string]any{"text": "for anyone", "priority": 1})
	child := add(map[string]any{"text": "after anyone", "depends_on": []string{anyone.ID}, "priority": 9})
	if !child.Blocked || len(child.BlockedBy) != 1 {
		t.Fatalf("child %+v", child)
	}
	var bl core.Backlog
	e.must("GET", base, nil, &bl)
	if len(bl.Items) != 3 || bl.Items[0].ID != child.ID || bl.Items[1].ID != named.ID {
		t.Fatalf("order %+v", bl.Items)
	}

	// cycle rejection over REST
	if c := e.do("POST", "/backlog/"+anyone.ID+"/deps", map[string]any{"depends_on": child.ID}, nil); c != 400 {
		t.Fatalf("cycle: %d", c)
	}
	if c := e.do("POST", "/backlog/"+anyone.ID+"/deps", map[string]any{"depends_on": anyone.ID}, nil); c != 400 {
		t.Fatalf("self dep: %d", c)
	}

	// eligibility
	if c, _ := claim(named.ID, bob.ID); c != 403 {
		t.Fatalf("named for Ann claimed by Bob: %d", c)
	}
	if c, _ := claim(anyone.ID, out.ID); c != 403 {
		t.Fatalf("no project access: %d", c)
	}
	if c, _ := claim(anyone.ID, kit.ID); c != 400 {
		t.Fatalf("kitten claim: %d", c)
	}
	if c, _ := claim(child.ID, bob.ID); c != 409 {
		t.Fatalf("blocked claim: %d", c)
	}
	e.must("POST", "/agents/"+bob.ID+"/work/pause", nil, nil)
	if c, _ := claim(anyone.ID, bob.ID); c != 409 {
		t.Fatalf("paused claimer: %d", c)
	}
	var nx struct {
		Item   *store.BacklogItem
		Reason string
	}
	e.must("GET", "/agents/"+bob.ID+"/backlog/next", nil, &nx)
	if nx.Item != nil || nx.Reason == "" {
		t.Fatalf("next while paused: %+v", nx)
	}
	e.must("POST", "/agents/"+bob.ID+"/work/resume", nil, nil)
	e.must("GET", "/agents/"+bob.ID+"/backlog/next", nil, &nx)
	if nx.Item == nil || nx.Item.ID != anyone.ID { // Bob: not Ann's item, child is blocked
		t.Fatalf("next for Bob: %+v", nx)
	}
	e.must("GET", "/agents/"+ann.ID+"/backlog/next", nil, &nx)
	if nx.Item == nil || nx.Item.ID != named.ID {
		t.Fatalf("next for Ann (priority): %+v", nx)
	}
	if get(anyone.ID).Status != "open" || dispatches(bob) != 0 {
		t.Fatal("a refused claim or a suggestion changed something")
	}

	// competing claims: exactly one wins, no double dispatch
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	winner := ""
	for _, a := range []store.Agent{ann, bob, ann, bob, ann, bob} {
		wg.Add(1)
		go func(a store.Agent) {
			defer wg.Done()
			c, r := claim(anyone.ID, a.ID)
			mu.Lock()
			codes[c]++
			if c == 200 {
				winner = a.ID
				if r.Item.Status != "claimed" || r.WorkItem.ID == "" || r.Item.WorkItemID != r.WorkItem.ID {
					t.Errorf("winner %+v", r)
				}
			}
			mu.Unlock()
		}(a)
	}
	wg.Wait()
	if codes[200] != 1 || codes[409] != 5 {
		t.Fatalf("codes %v", codes)
	}
	won := get(anyone.ID)
	if won.Status != "claimed" || won.ClaimedBy != winner {
		t.Fatalf("won %+v", won)
	}
	var wq core.WorkQueue
	e.must("GET", "/agents/"+winner+"/work", nil, &wq)
	if len(wq.Items) != 1 || wq.Items[0].ID != won.WorkItemID || wq.Items[0].State != "active" {
		t.Fatalf("queue %+v", wq.Items)
	}
	winAg := ann
	if winner == bob.ID {
		winAg = bob
	}
	// the winning claim queued the dispatch before it returned: once both turn loops are empty, every
	// dispatch there will be is in a transcript
	e.waitSettled(ann.ID)
	e.waitSettled(bob.ID)
	if dispatches(winAg) < 1 {
		t.Fatal("the winner was not dispatched")
	}
	if dispatches(ann) != 0 && dispatches(bob) != 0 {
		t.Fatal("both Purrvisors were dispatched")
	}
	n1 := dispatches(ann) + dispatches(bob) // the winner's notification, however many transcript lines it takes
	if !strings.Contains(e.transcript(winAg.ID), "for anyone") {
		t.Fatal("dispatch lacks the item text")
	}

	// restart: a new Manager on the same DB keeps the state and never re-dispatches
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.ResumeQueues()
	m2.ResumeQueues()
	// ResumeQueues queues any dispatch before it returns: an empty turn loop on m2 means none was started
	e.waitOn("restarted manager's turn loops empty", func() bool { return !m2.LoopBusyForTest(ann.ID) && !m2.LoopBusyForTest(bob.ID) })
	if n := dispatches(ann) + dispatches(bob); n != n1 || get(anyone.ID).Status != "claimed" || get(child.ID).Blocked != true {
		t.Fatalf("after restart: %d dispatches, %+v", n, get(anyone.ID))
	}
	if b, err := e.m.DB.GetBacklog(ctx, anyone.ID); err != nil || b.WorkItemID != won.WorkItemID {
		t.Fatalf("link lost: %+v %v", b, err)
	}

	// cancelling the work item returns it to open (and the claimer is on hold); the other Purrvisor can take it
	e.must("PATCH", "/work/"+won.WorkItemID, map[string]any{"state": "cancelled"}, nil)
	if b := get(anyone.ID); b.Status != "open" || b.ClaimedBy != "" || b.WorkItemID != "" {
		t.Fatalf("not returned: %+v", b)
	}
	if c, _ := claim(anyone.ID, winAg.ID); c != 409 {
		t.Fatalf("claim while on hold: %d", c)
	}
	loser := bob
	if winAg.ID == bob.ID {
		loser = ann
	}
	// idle means the turn loop is done too: a dispatched turn may not have started (status still idle) yet,
	// and would flip the status to working under the direct status writes below
	e.waitSettled(loser.ID)
	c, r := claim(anyone.ID, loser.ID)
	if c != 200 {
		t.Fatalf("re-claim: %d", c)
	}
	// completing it marks the backlog item done and unblocks the dependent
	e.waitSettled(loser.ID) // the claim queued the dispatch; its turn is over
	if dispatches(loser) < 1 {
		t.Fatal("not re-dispatched")
	}
	complete(r.WorkItem.ID)
	if b := get(anyone.ID); b.Status != "done" || b.DoneAt == 0 {
		t.Fatalf("not done: %+v", b)
	}
	if ch := get(child.ID); ch.Blocked || len(ch.DependsOn) != 1 {
		t.Fatalf("child still blocked: %+v", ch)
	}
	e.waitSettled(loser.ID)
	if c, _ := claim(anyone.ID, loser.ID); c != 409 {
		t.Fatalf("claim of a done item: %d", c)
	}
	// busy outside the work queue (chatting): Anyone items are still claimable (no occupancy rule)
	e.m.DB.SetAgentStatus(ctx, loser.ID, "working", "chatting")
	if c, cr := claim(child.ID, loser.ID); c != 200 || cr.WorkItem.State == "" {
		tr := e.transcript(loser.ID)
		t.Fatalf("unblocked claim while busy: %d %v\ntranscript tail: %s", c, cr.Error, tr[max(0, len(tr)-2500):])
	}

	// the claimer now has an active item: another Anyone claim queues behind it (one active item per Purrvisor)
	extra := add(map[string]any{"text": "one more"})
	if c, cr := claim(extra.ID, loser.ID); c != 200 || cr.WorkItem.State != "queued" {
		t.Fatalf("Anyone claim behind active work: %d %+v", c, cr.WorkItem)
	}

	// edit / delete rules
	if c := e.do("PATCH", "/backlog/"+child.ID, map[string]any{"text": "no"}, nil); c != 409 {
		t.Fatalf("edit of a claimed item: %d", c)
	}
	var pr store.BacklogItem
	e.must("PATCH", "/backlog/"+child.ID, map[string]any{"priority": 3}, &pr)
	if pr.Priority != 3 {
		t.Fatalf("priority %+v", pr)
	}
	if c := e.do("DELETE", "/backlog/"+child.ID, nil, nil); c != 409 {
		t.Fatalf("delete of a claimed item: %d", c)
	}
	e.must("PATCH", "/backlog/"+named.ID, map[string]any{"status": "cancelled"}, nil)
	if c, _ := claim(named.ID, ann.ID); c != 409 {
		t.Fatalf("claim of a cancelled item: %d", c)
	}
	e.must("PATCH", "/backlog/"+named.ID, map[string]any{"status": "open", "assignee_agent_id": ""}, nil)
	e.must("DELETE", "/backlog/"+named.ID, nil, nil)
	if c := e.do("GET", "/backlog/"+named.ID, nil, nil); c != 404 {
		t.Fatalf("deleted: %d", c)
	}
}

// The MCP tools: add, list, claim, next.
func TestBacklogMCPTools(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "mcp-backlog"}, &proj)
	var ann, bob store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Ann", "account_id": acc.ID}, &ann)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Bob", "account_id": acc.ID}, &bob)
	say := func(a store.Agent, call string) {
		e.must("POST", "/agents/"+a.ID+"/messages", map[string]string{"text": "tool " + call}, nil)
	}
	say(ann, `backlog_add {"text":"mcp item","assignee":"bob","priority":2}`)
	eventually(t, "item captured", func() bool {
		var bl core.Backlog
		e.must("GET", "/projects/"+proj.ID+"/backlog", nil, &bl)
		return len(bl.Items) == 1 && bl.Items[0].AssigneeAgentID == bob.ID && bl.Items[0].CreatedBy == ann.ID
	})
	var bl core.Backlog
	e.must("GET", "/projects/"+proj.ID+"/backlog", nil, &bl)
	id := bl.Items[0].ID
	say(ann, `backlog_claim {"item":"`+id+`"}`) // addressed to Bob: refused
	eventually(t, "refused", func() bool { return strings.Contains(e.transcript(ann.ID), "addressed to another Purrvisor") })
	say(bob, `backlog_next {}`)
	eventually(t, "next suggests it", func() bool { return strings.Contains(e.transcript(bob.ID), id) })
	say(bob, `backlog_list {}`)
	say(bob, `backlog_claim {"item":"`+id+`"}`)
	eventually(t, "claimed", func() bool {
		var b store.BacklogItem
		e.must("GET", "/backlog/"+id, nil, &b)
		return b.Status == "claimed" && b.ClaimedBy == bob.ID
	})
	eventually(t, "dispatched to Bob", func() bool { return strings.Contains(e.transcript(bob.ID), "Work queue: your next item") })
}

// Review fixes: live backlog.updated on cancel/complete of the claimed work item, no transfer of claimed work, no new
// dependencies on a claimed item.
func TestBacklogWorkCouplingEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "bl-events"}, &proj)
	mk := func(name string) store.Agent {
		var a store.Agent
		e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": name, "account_id": acc.ID}, &a)
		return a
	}
	ann, bob := mk("Ann"), mk("Bob")
	add := func(body map[string]any) store.BacklogItem {
		var b store.BacklogItem
		e.must("POST", "/projects/"+proj.ID+"/backlog", body, &b)
		return b
	}
	claim := func(id string, a store.Agent) store.WorkItem {
		var r struct {
			WorkItem store.WorkItem `json:"work_item"`
		}
		e.must("POST", "/backlog/"+id+"/claim", map[string]any{"agent_id": a.ID}, &r)
		return r.WorkItem
	}
	evs, cancel := e.m.Bus.Subscribe()
	defer cancel()
	// waits for a backlog.updated of the project in which the item has the wanted status
	expect := func(item, status string) {
		t.Helper()
		deadline := time.After(waitLimit)
		for {
			select {
			case ev := <-evs:
				if ev.Type != "backlog.updated" || ev.ProjectID != proj.ID {
					continue
				}
				var b core.Backlog
				json.Unmarshal(ev.Payload, &b)
				for _, it := range b.Items {
					if it.ID == item && it.Status == status {
						return
					}
				}
			case <-deadline:
				t.Fatalf("no backlog.updated with %s %s", item, status)
			}
		}
	}
	one := add(map[string]any{"text": "one"})
	w1 := claim(one.ID, ann)
	expect(one.ID, "claimed")
	e.must("PATCH", "/work/"+w1.ID, map[string]any{"state": "cancelled"}, nil)
	expect(one.ID, "open") // the trigger cleared the link first; the event must still go out

	e.waitSettled(bob.ID)
	w2 := claim(one.ID, bob)
	eventually(t, "bob dispatched", func() bool { return !mustWork(t, e, w2.ID).DispatchPending })
	two := add(map[string]any{"text": "two", "assignee_agent_id": bob.ID})
	w3 := claim(two.ID, bob) // named: allowed while Bob is busy; queues behind the active item
	if w3.State != "queued" {
		t.Fatalf("named claim %+v", w3)
	}
	e.waitSettled(ann.ID) // Ann's cancelled first dispatch has run its turn
	before := strings.Count(e.transcript(ann.ID), "(id "+w3.ID+",")
	if c := e.do("POST", "/work/"+w3.ID+"/transfer", map[string]any{"agent_id": ann.ID}, nil); c != 409 {
		t.Fatalf("transfer of claimed work: %d", c)
	}
	e.waitSettled(ann.ID) // a (wrong) dispatch would have been queued before the 409
	if x := mustWork(t, e, w3.ID); x.AgentID != bob.ID || x.State != "queued" || strings.Count(e.transcript(ann.ID), "(id "+w3.ID+",") != before {
		t.Fatalf("rejected transfer mutated or dispatched: %+v", x)
	}
	if b, _ := e.m.DB.GetBacklog(context.Background(), two.ID); b.ClaimedBy != bob.ID {
		t.Fatalf("claimer changed: %+v", b)
	}
	// no new dependency on a claimed item
	if c := e.do("POST", "/backlog/"+two.ID+"/deps", map[string]any{"depends_on": add(map[string]any{"text": "blocker"}).ID}, nil); c != 409 {
		t.Fatalf("dep on claimed: %d", c)
	}
	e.must("POST", "/work/"+w2.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	expect(one.ID, "done")
}

func mustWork(t *testing.T, e *env, id string) store.WorkItem {
	t.Helper()
	var w store.WorkItem
	e.must("GET", "/work/"+id, nil, &w)
	return w
}

// A backlog item of a secondary project carries that project in the work row and in the dispatched prompt, and
// queued work is not dispatched once the Purrvisor lost access to the project.
func TestBacklogCrossProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var home, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "home-proj"}, &home)
	e.must("POST", "/projects", map[string]any{"name": "secondary-proj"}, &other)
	var ann store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{home.ID, other.ID}, "name": "Ann", "account_id": acc.ID}, &ann)
	add := func(text string) store.BacklogItem {
		var b store.BacklogItem
		e.must("POST", "/projects/"+other.ID+"/backlog", map[string]any{"text": text, "assignee_agent_id": ann.ID}, &b)
		return b
	}
	claim := func(id string) store.WorkItem {
		var r struct {
			WorkItem store.WorkItem `json:"work_item"`
		}
		e.must("POST", "/backlog/"+id+"/claim", map[string]any{"agent_id": ann.ID}, &r)
		return r.WorkItem
	}
	first, second := add("run tests one"), add("run tests two")
	w1 := claim(first.ID)
	var ref map[string]string
	if err := json.Unmarshal(w1.SourceRef, &ref); err != nil || ref["kind"] != "backlog" || ref["project_id"] != other.ID || ref["project_name"] != "secondary-proj" {
		t.Fatalf("source_ref %s", w1.SourceRef)
	}
	want := "Project: secondary-proj (" + other.ID + ")"
	eventually(t, "prompt carries the project", func() bool { return strings.Contains(e.transcript(ann.ID), want) })
	var q struct {
		Items []store.WorkItem `json:"items"`
	}
	e.must("GET", "/agents/"+ann.ID+"/work", nil, &q)
	for _, it := range q.Items {
		if it.ID == w1.ID && !strings.Contains(string(it.SourceRef), other.ID) {
			t.Fatalf("row lacks the project: %s", it.SourceRef)
		}
	}

	// the second item waits behind the first; access to the project is removed meanwhile
	w2 := claim(second.ID)
	if w2.State != "queued" {
		t.Fatalf("second should wait: %s", w2.State)
	}
	if _, err := e.m.DB.ExecContext(ctx, `DELETE FROM agent_project WHERE agent_id=? AND project_id=?`, ann.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	e.must("POST", "/work/"+w1.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	eventually(t, "queued item cancelled", func() bool {
		w, err := e.m.DB.GetWorkItem(ctx, w2.ID)
		return err == nil && w.State == "cancelled"
	})
	w, _ := e.m.DB.GetWorkItem(ctx, w2.ID)
	if !strings.Contains(w.BlockedReason, "no longer has access") {
		t.Fatalf("reason %q", w.BlockedReason)
	}
	if strings.Contains(e.transcript(ann.ID), "(id "+w2.ID+",") {
		t.Fatal("the item was dispatched without access")
	}
	var b store.BacklogItem
	e.must("GET", "/backlog/"+second.ID, nil, &b)
	if b.Status != "open" || b.WorkItemID != "" {
		t.Fatalf("backlog item should reopen: %+v", b)
	}
	if paused, hold, _ := e.m.DB.WorkFlags(ctx, ann.ID); hold || paused {
		t.Fatal("a system cancel must not hold the queue")
	}
}

// Board: move/reorder in one request, assign and clear the Purrvisor, refusals.
func TestBacklogBoardMoveAndAssign(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "board"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "elsewhere"}, &other)
	var ann, out store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Ann", "account_id": acc.ID}, &ann)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{other.ID}, "name": "Out", "account_id": acc.ID}, &out)
	base := "/projects/" + proj.ID + "/backlog"
	add := func(text string) store.BacklogItem {
		var b store.BacklogItem
		e.must("POST", base, map[string]any{"text": text}, &b)
		return b
	}
	order := func() string {
		var bl core.Backlog
		e.must("GET", base, nil, &bl)
		s := ""
		for _, b := range bl.Items {
			s += b.Text
		}
		return s
	}
	a, b, c := add("a"), add("b"), add("c")
	var got store.BacklogItem
	e.must("POST", "/backlog/"+c.ID+"/move", map[string]any{"before": a.ID, "intent": "investigate"}, &got)
	if got.Intent != "investigate" || order() != "cab" {
		t.Fatalf("move %+v %s", got, order())
	}
	e.must("POST", "/backlog/"+c.ID+"/move", map[string]any{"after": b.ID}, &got)
	if got.Intent != "investigate" || order() != "abc" {
		t.Fatalf("reorder %+v %s", got, order())
	}
	if code := e.do("POST", "/backlog/"+a.ID+"/move", map[string]any{"before": b.ID, "after": c.ID}, nil); code != 400 {
		t.Fatalf("both anchors: %d", code)
	}
	if code := e.do("POST", "/backlog/"+a.ID+"/move", map[string]any{"intent": "note"}, nil); code != 400 {
		t.Fatalf("bad intent: %d", code)
	}
	if code := e.do("POST", "/backlog/"+a.ID+"/move", map[string]any{"before": "nope"}, nil); code != 404 {
		t.Fatalf("unknown anchor: %d", code)
	}
	if code := e.do("POST", "/backlog/nope/move", map[string]any{"before": a.ID}, nil); code != 404 {
		t.Fatalf("unknown item: %d", code)
	}
	var x store.BacklogItem
	e.must("POST", "/projects/"+other.ID+"/backlog", map[string]any{"text": "x"}, &x)
	if code := e.do("POST", "/backlog/"+a.ID+"/move", map[string]any{"before": x.ID}, nil); code != 400 {
		t.Fatalf("other project anchor: %d", code)
	}
	// assign, wrong cat refused, clear
	e.must("PATCH", "/backlog/"+a.ID, map[string]any{"assignee_agent_id": ann.ID}, &got)
	if got.AssigneeAgentID != ann.ID {
		t.Fatalf("assign %+v", got)
	}
	if code := e.do("PATCH", "/backlog/"+a.ID, map[string]any{"assignee_agent_id": out.ID}, nil); code != 400 {
		t.Fatalf("assign outsider: %d", code)
	}
	e.must("PATCH", "/backlog/"+a.ID, map[string]any{"assignee_agent_id": ""}, &got)
	if got.AssigneeAgentID != "" {
		t.Fatalf("clear %+v", got)
	}
	// a claimed item cannot be moved
	var cl struct {
		Item store.BacklogItem `json:"item"`
	}
	e.must("POST", "/backlog/"+a.ID+"/claim", map[string]any{"agent_id": ann.ID}, &cl)
	if code := e.do("POST", "/backlog/"+a.ID+"/move", map[string]any{"after": b.ID}, nil); code != 409 {
		t.Fatalf("move claimed: %d", code)
	}
	if code := e.do("POST", "/backlog/"+b.ID+"/move", map[string]any{"after": a.ID}, nil); code != 409 {
		t.Fatalf("claimed anchor: %d", code)
	}
}

// backlogEnv is a node with one project and Purrvisors on it, for the board tests below.
type backlogEnv struct {
	*env
	proj store.Project
	acc  store.Account
}

func newBacklogEnv(t *testing.T, name string) *backlogEnv {
	e := newEnv(t)
	b := &backlogEnv{env: e}
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &b.acc)
	e.must("POST", "/projects", map[string]any{"name": name}, &b.proj)
	return b
}

func (b *backlogEnv) pv(name string) store.Agent {
	var a store.Agent
	b.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{b.proj.ID}, "name": name, "account_id": b.acc.ID}, &a)
	return a
}

func (b *backlogEnv) add(body map[string]any) store.BacklogItem {
	var it store.BacklogItem
	b.must("POST", "/projects/"+b.proj.ID+"/backlog", body, &it)
	return it
}

func (b *backlogEnv) item(id string) store.BacklogItem {
	var it store.BacklogItem
	b.must("GET", "/backlog/"+id, nil, &it)
	return it
}

func (b *backlogEnv) claim(id string, a store.Agent) store.WorkItem {
	var r struct {
		WorkItem store.WorkItem `json:"work_item"`
	}
	b.must("POST", "/backlog/"+id+"/claim", map[string]any{"agent_id": a.ID}, &r)
	return r.WorkItem
}

// Title: create with title (+ text, or alone), derived from the text, validation, PATCH, the claimed work item's
// text and the backlog.updated payload.
func TestBacklogTitle(t *testing.T) {
	t.Parallel()
	b := newBacklogEnv(t, "bl-title")
	ann := b.pv("Ann")
	base := "/projects/" + b.proj.ID + "/backlog"
	evs, cancel := b.m.Bus.Subscribe()
	defer cancel()

	full := b.add(map[string]any{"title": "  Fix the\n door ", "text": "It squeaks.\n"})
	if full.Title != "Fix the door" || full.Text != "It squeaks.\n" {
		t.Fatalf("title+text %+v", full)
	}
	only := b.add(map[string]any{"title": "Title only"})
	if only.Title != "Title only" || only.Text != "" {
		t.Fatalf("title only %+v", only)
	}
	derived := b.add(map[string]any{"text": "\n  First line here  \nsecond line"})
	if derived.Title != "First line here" || derived.Text != "\n  First line here  \nsecond line" {
		t.Fatalf("derived %+v", derived)
	}
	if long := b.add(map[string]any{"text": strings.Repeat("x", 120)}); len(long.Title) != 80 {
		t.Fatalf("derived title is cut to 80: %d", len(long.Title))
	}
	for _, body := range []map[string]any{{"title": " ", "text": "\n "}, {}, {"title": strings.Repeat("y", 201)}} {
		if c := b.do("POST", base, body, nil); c != 400 {
			t.Fatalf("create %v: %d", body, c)
		}
	}
	if c := b.do("POST", base, map[string]any{"title": strings.Repeat("y", 200)}, nil); c != 200 {
		t.Fatalf("200-char title: %d", c)
	}

	// PATCH: title edited, blank title refused, text may become empty
	var p store.BacklogItem
	b.must("PATCH", "/backlog/"+derived.ID, map[string]any{"title": "Renamed", "text": ""}, &p)
	if p.Title != "Renamed" || p.Text != "" {
		t.Fatalf("patch %+v", p)
	}
	if c := b.do("PATCH", "/backlog/"+derived.ID, map[string]any{"title": "  "}, nil); c != 400 {
		t.Fatalf("blank title patch: %d", c)
	}
	if c := b.do("PATCH", "/backlog/"+derived.ID, map[string]any{"title": strings.Repeat("y", 201)}, nil); c != 400 {
		t.Fatalf("long title patch: %d", c)
	}

	// the claim's work item: title, blank line, text (title alone when there is no text)
	w := b.claim(full.ID, ann)
	if w.Text != "Fix the door\n\nIt squeaks.\n" {
		t.Fatalf("work text %q", w.Text)
	}
	b.waitTranscript(ann.ID, "Fix the door", "It squeaks.")
	if c := b.do("PATCH", "/backlog/"+full.ID, map[string]any{"title": "x"}, nil); c != 409 {
		t.Fatalf("title of a claimed item: %d", c)
	}

	// backlog.updated carries the title
	deadline := time.After(waitLimit)
	for found := false; !found; {
		select {
		case ev := <-evs:
			if ev.Type != "backlog.updated" || ev.ProjectID != b.proj.ID {
				continue
			}
			var bl core.Backlog
			json.Unmarshal(ev.Payload, &bl)
			for _, it := range bl.Items {
				found = found || it.ID == derived.ID && it.Title == "Renamed"
			}
		case <-deadline:
			t.Fatal("no backlog.updated with the new title")
		}
	}

	// MCP: backlog_add with a title, backlog_list returns it
	if out, ok := b.mcpTool(ann.ID, "backlog_add", map[string]any{"title": "From a cat", "text": "details", "project": b.proj.ID}); !ok || !strings.Contains(out, `"title":"From a cat"`) {
		t.Fatalf("backlog_add: %v %s", ok, out)
	}
	if out, ok := b.mcpTool(ann.ID, "backlog_list", map[string]any{"project": b.proj.ID}); !ok || !strings.Contains(out, `"title":"From a cat"`) {
		t.Fatalf("backlog_list: %v %s", ok, out)
	}
}

// Release: a claimed item drops back to open (queued work item, the active one, via the board move and over MCP);
// no queue hold, the next item starts, priority/deps/addressee stay; 409 for open, done and cancelled items.
func TestBacklogRelease(t *testing.T) {
	t.Parallel()
	b := newBacklogEnv(t, "bl-release")
	ann, bob := b.pv("Ann"), b.pv("Bob")
	queue := func(a store.Agent) core.WorkQueue {
		var q core.WorkQueue
		b.must("GET", "/agents/"+a.ID+"/work", nil, &q)
		return q
	}

	// Ann is busy on personal work: the claimed item queues behind it
	var personal store.WorkItem
	b.must("POST", "/agents/"+ann.ID+"/work", map[string]any{"text": "personal"}, &personal)
	b.waitOn("personal active", func() bool { return mustWork(t, b.env, personal.ID).State == "active" })
	dep := b.add(map[string]any{"title": "dep"})
	b.must("PATCH", "/backlog/"+dep.ID, map[string]any{"status": "done"}, nil)
	one := b.add(map[string]any{"title": "one", "priority": 3, "assignee_agent_id": ann.ID, "depends_on": []string{dep.ID}})
	w1 := b.claim(one.ID, ann)
	if w1.State != "queued" {
		t.Fatalf("claimed personal-lane order %+v", w1)
	}

	// 1. release of a queued (not active) work item: open again, same priority/deps/addressee, no hold
	var rel store.BacklogItem
	b.must("POST", "/backlog/"+one.ID+"/release", map[string]any{"intent": "investigate"}, &rel)
	if rel.Status != "open" || rel.ClaimedBy != "" || rel.WorkItemID != "" || rel.Intent != "investigate" || rel.Priority != 3 ||
		rel.AssigneeAgentID != ann.ID || len(rel.DependsOn) != 1 {
		t.Fatalf("released %+v", rel)
	}
	if w := mustWork(t, b.env, w1.ID); w.State != "cancelled" || w.BlockedReason != store.BacklogReleaseReason || w.BacklogID != "" {
		t.Fatalf("work item %+v", w)
	}
	if q := queue(ann); q.Hold {
		t.Fatal("release set the hold")
	}
	for _, c := range []struct {
		id   string
		want int
	}{{one.ID, 409}, {dep.ID, 409}, {"nope", 404}} {
		if got := b.do("POST", "/backlog/"+c.id+"/release", nil, nil); got != c.want {
			t.Fatalf("release %s: %d, want %d", c.id, got, c.want)
		}
	}
	gone := b.add(map[string]any{"title": "gone"})
	b.must("PATCH", "/backlog/"+gone.ID, map[string]any{"status": "cancelled"}, nil)
	if got := b.do("POST", "/backlog/"+gone.ID+"/release", nil, nil); got != 409 {
		t.Fatalf("release cancelled: %d", got)
	}

	// 2. release of the ACTIVE claimed item (Bob, idle): no hold, Bob is told to stop, his next item starts
	two := b.add(map[string]any{"title": "two"})
	w2 := b.claim(two.ID, bob)
	b.waitOn("two dispatched", func() bool { w := mustWork(t, b.env, w2.ID); return w.State == "active" && !w.DispatchPending })
	if w := mustWork(t, b.env, w2.ID); w.BacklogID != two.ID {
		t.Fatalf("backlog_id %+v", w)
	}
	b.waitSettled(bob.ID)
	var next store.WorkItem
	b.must("POST", "/agents/"+bob.ID+"/work", map[string]any{"text": "after two"}, &next)
	b.must("POST", "/backlog/"+two.ID+"/release", nil, &rel)
	if rel.Status != "open" || rel.Intent != "do" {
		t.Fatalf("released active %+v", rel)
	}
	if q := queue(bob); q.Hold {
		t.Fatal("releasing the active item set the hold")
	}
	b.waitOn("next item started", func() bool { return mustWork(t, b.env, next.ID).State == "active" })
	b.waitTranscript(bob.ID, "was released back to the backlog by the user")

	// 3. via the board move: a claimed item dragged into the discuss column, placed before another open item
	three := b.add(map[string]any{"title": "three"}) // Anyone: claimable while Ann is busy
	w3 := b.claim(three.ID, ann)
	if c := b.do("POST", "/backlog/"+three.ID+"/move", map[string]any{"before": two.ID}, nil); c != 409 {
		t.Fatalf("move of a claimed item without a column: %d", c)
	}
	if c := b.do("POST", "/backlog/"+three.ID+"/move", map[string]any{"intent": "review"}, nil); c != 409 {
		t.Fatalf("claimed item into review: %d", c)
	}
	var mv store.BacklogItem
	b.must("POST", "/backlog/"+three.ID+"/move", map[string]any{"before": two.ID, "intent": "discuss"}, &mv)
	if mv.Status != "open" || mv.Intent != "discuss" || mv.WorkItemID != "" {
		t.Fatalf("moved %+v", mv)
	}
	if w := mustWork(t, b.env, w3.ID); w.State != "cancelled" {
		t.Fatalf("moved item's work %+v", w)
	}
	var bl core.Backlog
	b.must("GET", "/projects/"+b.proj.ID+"/backlog", nil, &bl)
	pos := map[string]int{}
	for i, it := range bl.Items {
		pos[it.ID] = i
	}
	if pos[three.ID] > pos[two.ID] {
		t.Fatalf("three not placed before two: %+v", bl.Items)
	}

	// 4. MCP: only the claimer may release; the claimer's own release sets no hold either
	four := b.add(map[string]any{"title": "four"})
	w4 := b.claim(four.ID, ann)
	if out, ok := b.mcpTool(bob.ID, "backlog_release", map[string]any{"item": four.ID}); ok {
		t.Fatalf("Bob released Ann's item: %s", out)
	}
	if out, ok := b.mcpTool(ann.ID, "backlog_release", map[string]any{"item": four.ID, "intent": "investigate"}); !ok || !strings.Contains(out, `"status":"open"`) {
		t.Fatalf("backlog_release: %v %s", ok, out)
	}
	if w := mustWork(t, b.env, w4.ID); w.State != "cancelled" {
		t.Fatalf("w4 %+v", w)
	}
	if q := queue(ann); q.Hold {
		t.Fatal("the claimer's release set the hold")
	}
}

// Many claims per Purrvisor: claims queue behind the one active item, blocking the active item (its kittens work)
// dispatches the next claimed one, and work_next(item) resumes a waiting one, so several items are in flight; each
// claimed item stays claimed while it waits.
func TestBacklogManyClaimsInFlight(t *testing.T) {
	t.Parallel()
	b := newBacklogEnv(t, "bl-many")
	ann := b.pv("Ann")
	one, two, three := b.add(map[string]any{"title": "one"}), b.add(map[string]any{"title": "two"}), b.add(map[string]any{"title": "three"})
	w1 := b.claim(one.ID, ann)
	w2, w3 := b.claim(two.ID, ann), b.claim(three.ID, ann) // Ann is busy with one: still allowed
	if w2.State != "queued" || w3.State != "queued" {
		t.Fatalf("claims behind the active item: %+v %+v", w2, w3)
	}
	state := func(id string) string { return mustWork(t, b.env, id).State }
	b.waitOn("one active", func() bool { return state(w1.ID) == "active" })
	if out, ok := b.mcpTool(ann.ID, "work_block", map[string]any{"item": w1.ID, "reason": "kittens are working"}); !ok {
		t.Fatalf("work_block: %s", out)
	}
	b.waitOn("two dispatched after the block", func() bool { w := mustWork(t, b.env, w2.ID); return w.State == "active" && !w.DispatchPending })
	if out, ok := b.mcpTool(ann.ID, "work_block", map[string]any{"item": w2.ID, "reason": "waiting for review"}); !ok {
		t.Fatalf("work_block two: %s", out)
	}
	b.waitOn("three active", func() bool { return state(w3.ID) == "active" })
	for _, it := range []store.BacklogItem{one, two, three} { // all three in flight, all still claimed by Ann
		if got := b.item(it.ID); got.Status != "claimed" || got.ClaimedBy != ann.ID || got.WorkItemID == "" {
			t.Fatalf("in flight %+v", got)
		}
	}
	if out, ok := b.mcpTool(ann.ID, "work_next", map[string]any{"item": w1.ID}); ok { // one active item at a time
		t.Fatalf("resumed while three is active: %s", out)
	}
	b.must("POST", "/work/"+w3.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	if state(w1.ID) != "waiting" || state(w2.ID) != "waiting" {
		t.Fatal("automatic dispatch resumed a waiting item")
	}
	if out, ok := b.mcpTool(ann.ID, "work_next", map[string]any{"item": w1.ID}); !ok || !strings.Contains(out, w1.ID) {
		t.Fatalf("work_next(item): %v %s", ok, out)
	}
	b.waitOn("one resumed and dispatched", func() bool { w := mustWork(t, b.env, w1.ID); return w.State == "active" && !w.DispatchPending })
	if b.item(three.ID).Status != "done" || b.item(one.ID).Status != "claimed" {
		t.Fatal("backlog states after complete/resume")
	}

	// completing the active item refills from the queued claims; releasing the active one refills too (no hold)
	four, five, six := b.add(map[string]any{"title": "four"}), b.add(map[string]any{"title": "five"}), b.add(map[string]any{"title": "six"})
	w4, w5, w6 := b.claim(four.ID, ann), b.claim(five.ID, ann), b.claim(six.ID, ann)
	if w4.State != "queued" || w5.State != "queued" || w6.State != "queued" {
		t.Fatalf("claims behind one: %+v %+v %+v", w4, w5, w6)
	}
	b.must("POST", "/work/"+w1.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	b.waitOn("four started after the completion", func() bool { return state(w4.ID) == "active" })
	b.must("POST", "/backlog/"+four.ID+"/release", nil, nil)
	b.waitOn("five started after the release", func() bool { return state(w5.ID) == "active" })
	if got := b.item(four.ID); got.Status != "open" {
		t.Fatalf("released four %+v", got)
	}

	// cancelling the active claimed item returns it to open; the user's cancel sets the hold, so six waits
	b.must("PATCH", "/work/"+w5.ID, map[string]any{"state": "cancelled"}, nil)
	if got := b.item(five.ID); got.Status != "open" || got.WorkItemID != "" || got.ClaimedBy != "" {
		t.Fatalf("cancelled five %+v", got)
	}
	var q core.WorkQueue
	b.must("GET", "/agents/"+ann.ID+"/work", nil, &q)
	if !q.Hold || state(w6.ID) != "queued" || b.item(six.ID).Status != "claimed" {
		t.Fatalf("after cancel: hold=%v six=%s", q.Hold, state(w6.ID))
	}
	if state(w2.ID) != "waiting" || b.item(two.ID).Status != "claimed" { // the parked item is untouched throughout
		t.Fatal("waiting item changed")
	}
}

// backlog_update and backlog_deps: the same rules as PATCH /backlog/{id} and the deps routes.
func TestBacklogMCPEdit(t *testing.T) {
	t.Parallel()
	b := newBacklogEnv(t, "bl-mcp-edit")
	ann, bob := b.pv("Ann"), b.pv("Bob")
	var other store.Project
	b.must("POST", "/projects", map[string]any{"name": "bl-mcp-other"}, &other)
	var stranger store.Agent
	b.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{other.ID}, "name": "Eve", "account_id": b.acc.ID}, &stranger)

	it := b.add(map[string]any{"title": "stale", "text": "old"})
	if out, ok := b.mcpTool(ann.ID, "backlog_update", map[string]any{"item": it.ID, "text": "new text", "assignee": "bob", "priority": 5, "labels": []string{"x"}}); !ok {
		t.Fatalf("update: %s", out)
	}
	got := b.item(it.ID)
	if got.Text != "new text" || got.Title != "stale" || got.AssigneeAgentID != bob.ID || got.Priority != 5 || len(got.Labels) != 1 {
		t.Fatalf("updated %+v", got)
	}
	if _, ok := b.mcpTool(ann.ID, "backlog_update", map[string]any{"item": it.ID, "assignee": ""}); !ok || b.item(it.ID).AssigneeAgentID != "" {
		t.Fatal("assignee \"\" did not clear")
	}

	// project access refused
	if out, ok := b.mcpTool(stranger.ID, "backlog_update", map[string]any{"item": it.ID, "priority": 9}); ok {
		t.Fatalf("stranger update allowed: %s", out)
	}
	if out, ok := b.mcpTool(stranger.ID, "backlog_deps", map[string]any{"item": it.ID, "add": []string{it.ID}}); ok {
		t.Fatalf("stranger deps allowed: %s", out)
	}

	// claimed: text is 409, priority fine
	claimed := b.add(map[string]any{"title": "claimed"})
	b.claim(claimed.ID, ann)
	if out, ok := b.mcpTool(ann.ID, "backlog_update", map[string]any{"item": claimed.ID, "text": "no"}); ok || !strings.Contains(out, "claimed") && !strings.Contains(out, "conflict") {
		t.Fatalf("text edit of claimed: %v %s", ok, out)
	}
	if out, ok := b.mcpTool(ann.ID, "backlog_update", map[string]any{"item": claimed.ID, "priority": 7}); !ok || b.item(claimed.ID).Priority != 7 {
		t.Fatalf("priority of claimed: %s", out)
	}

	// cancel via status
	if out, ok := b.mcpTool(ann.ID, "backlog_update", map[string]any{"item": it.ID, "status": "cancelled"}); !ok || b.item(it.ID).Status != "cancelled" {
		t.Fatalf("cancel: %s", out)
	}

	// deps
	x, y := b.add(map[string]any{"title": "x"}), b.add(map[string]any{"title": "y"})
	if out, ok := b.mcpTool(ann.ID, "backlog_deps", map[string]any{"item": x.ID, "add": []string{y.ID}}); !ok || len(b.item(x.ID).DependsOn) != 1 {
		t.Fatalf("deps add: %s", out)
	}
	if out, ok := b.mcpTool(ann.ID, "backlog_deps", map[string]any{"item": y.ID, "add": []string{x.ID}}); ok {
		t.Fatalf("cycle allowed: %s", out)
	}
	if out, ok := b.mcpTool(ann.ID, "backlog_deps", map[string]any{"item": x.ID, "remove": []string{y.ID}}); !ok || len(b.item(x.ID).DependsOn) != 0 {
		t.Fatalf("deps remove: %s", out)
	}
}
