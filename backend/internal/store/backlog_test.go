package store

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func pv(t *testing.T, db *DB, n Node, a Account, name string, projects ...string) Agent {
	t.Helper()
	x, err := db.CreateAgent(context.Background(), Agent{Name: name, Kind: "purrvisor", ProjectIDs: projects, NodeID: n.ID, AccountID: a.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func claimCode(err error) string {
	var ce *ClaimError
	if errors.As(err, &ce) {
		return ce.Code
	}
	if err != nil {
		return "other:" + err.Error()
	}
	return ""
}

func TestBacklogClaimRulesAndTriggers(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	other, _ := db.CreateProject(ctx, Project{Name: "other"})
	ann, bob, out := pv(t, db, n, a, "Ann", p.ID), pv(t, db, n, a, "Bob", p.ID), pv(t, db, n, a, "Out", other.ID)
	add := func(text, assignee string, deps ...string) BacklogItem {
		b, err := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: text, Intent: "do", AssigneeAgentID: assignee, CreatedBy: "user", DependsOn: deps})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	named, anyone := add("named", ann.ID), add("anyone", "")
	if c := claimCode(func() error { _, _, err := db.ClaimBacklog(ctx, named.ID, bob.ID, false); return err }()); c != "forbidden" {
		t.Fatalf("named item claimed by another: %q", c)
	}
	if c := claimCode(func() error { _, _, err := db.ClaimBacklog(ctx, anyone.ID, out.ID, false); return err }()); c != "forbidden" {
		t.Fatalf("no project access: %q", c)
	}
	// pause and hold stop a claim
	db.SetWorkPaused(ctx, bob.ID, true)
	if c := claimCode(func() error { _, _, err := db.ClaimBacklog(ctx, anyone.ID, bob.ID, false); return err }()); c != "conflict" {
		t.Fatalf("paused claimer: %q", c)
	}
	db.SetWorkPaused(ctx, bob.ID, false)
	db.SetWorkHold(ctx, bob.ID, true)
	if c := claimCode(func() error { _, _, err := db.ClaimBacklog(ctx, anyone.ID, bob.ID, false); return err }()); c != "conflict" {
		t.Fatalf("held claimer: %q", c)
	}
	db.SetWorkHold(ctx, bob.ID, false)
	if it, _ := db.GetBacklog(ctx, anyone.ID); it.Status != "open" {
		t.Fatalf("refused claims changed the item: %+v", it)
	}

	// dependencies: blocked until the claimed work item is completed
	dep := add("child", "", anyone.ID)
	if !dep.Blocked || len(dep.BlockedBy) != 1 {
		t.Fatalf("not blocked: %+v", dep)
	}
	if c := claimCode(func() error { _, _, err := db.ClaimBacklog(ctx, dep.ID, bob.ID, false); return err }()); c != "conflict" {
		t.Fatalf("blocked claim: %q", c)
	}
	if nx, ok, _ := db.NextBacklog(ctx, bob.ID, true); !ok || nx.ID != anyone.ID {
		t.Fatalf("next %+v %v", nx, ok)
	}
	got, w, err := db.ClaimBacklog(ctx, anyone.ID, bob.ID, false)
	if err != nil || got.Status != "claimed" || got.WorkItemID != w.ID || w.AgentID != bob.ID || w.State != "queued" {
		t.Fatalf("claim: %v %+v %+v", err, got, w)
	}
	if c := claimCode(func() error { _, _, err := db.ClaimBacklog(ctx, anyone.ID, ann.ID, false); return err }()); c != "conflict" {
		t.Fatalf("second claim: %q", c)
	}
	if d, _ := db.GetBacklog(ctx, dep.ID); !d.Blocked {
		t.Fatal("a claimed dependency must still block")
	}
	// cancelling the work item returns the backlog item to open
	if _, _, err := db.WorkTransition(ctx, w.ID, "cancelled", []string{"queued"}, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := db.GetBacklog(ctx, anyone.ID); b.Status != "open" || b.ClaimedBy != "" || b.WorkItemID != "" {
		t.Fatalf("not reopened: %+v", b)
	}
	// deleting returns it too; completion marks done and unblocks
	_, w2, err := db.ClaimBacklog(ctx, anyone.ID, ann.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteWork(ctx, w2.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := db.GetBacklog(ctx, anyone.ID); b.Status != "open" {
		t.Fatalf("delete did not reopen: %+v", b)
	}
	_, w3, _ := db.ClaimBacklog(ctx, anyone.ID, bob.ID, false)
	// a claimed item cannot be transferred (it would bypass the claim's eligibility); nothing changes
	if _, err := db.TransferWork(ctx, w3.ID, ann.ID); !errors.Is(err, ErrWorkFromBacklog) {
		t.Fatalf("transfer of a claimed item: %v", err)
	}
	if x, _ := db.GetWorkItem(ctx, w3.ID); x.AgentID != bob.ID {
		t.Fatalf("transfer mutated: %+v", x)
	}
	if b, _ := db.GetBacklog(ctx, anyone.ID); b.ClaimedBy != bob.ID {
		t.Fatalf("transfer: %+v", b)
	}
	if _, ok, err := db.WorkTransition(ctx, w3.ID, "active", []string{"queued"}, nil); err != nil || !ok {
		t.Fatal(err)
	}
	if _, _, err := db.WorkTransition(ctx, w3.ID, "done", []string{"active"}, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := db.GetBacklog(ctx, anyone.ID); b.Status != "done" || b.DoneAt == 0 || b.WorkItemID != w3.ID {
		t.Fatalf("not done: %+v", b)
	}
	if d, _ := db.GetBacklog(ctx, dep.ID); d.Blocked {
		t.Fatalf("still blocked: %+v", d)
	}
	if _, _, err := db.ClaimBacklog(ctx, dep.ID, ann.ID, false); err != nil {
		t.Fatalf("unblocked claim: %v", err)
	}
}

func TestBacklogCycles(t *testing.T) {
	db, _, _, p := setup(t)
	ctx := context.Background()
	other, _ := db.CreateProject(ctx, Project{Name: "other"})
	mk := func(pid string, deps ...string) BacklogItem {
		b, err := db.AddBacklog(ctx, BacklogItem{ProjectID: pid, Text: "x", Intent: "do", CreatedBy: "user", DependsOn: deps})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	a := mk(p.ID)
	b := mk(p.ID, a.ID)
	c := mk(p.ID, b.ID)
	for _, tc := range [][2]string{{a.ID, c.ID}, {a.ID, b.ID}, {a.ID, a.ID}} {
		if _, err := db.AddBacklogDep(ctx, tc[0], tc[1]); !errors.Is(err, ErrBacklogCycle) {
			t.Fatalf("%v: want cycle, got %v", tc, err)
		}
	}
	if _, err := db.AddBacklogDep(ctx, c.ID, mk(other.ID).ID); !errors.Is(err, ErrBacklogProject) {
		t.Fatalf("cross-project: %v", err)
	}
	if _, err := db.AddBacklogDep(ctx, c.ID, a.ID); err != nil { // diamond, not a cycle
		t.Fatal(err)
	}
	if _, err := db.RemoveBacklogDep(ctx, b.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddBacklogDep(ctx, a.ID, c.ID); !errors.Is(err, ErrBacklogCycle) { // c still depends on a directly
		t.Fatalf("want cycle: %v", err)
	}
	if err := db.DeleteBacklog(ctx, a.ID); err != nil { // deleting frees dependents
		t.Fatal(err)
	}
	if c2, _ := db.GetBacklog(ctx, c.ID); len(c2.DependsOn) != 1 || c2.DependsOn[0] != b.ID {
		t.Fatalf("%+v", c2)
	}
}

func TestBacklogParallelClaims(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	it, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "race", Intent: "do", CreatedBy: "user"})
	var ags []Agent
	for i := 0; i < 12; i++ {
		ags = append(ags, pv(t, db, n, a, "P"+string(rune('A'+i)), p.ID))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins, conflicts := 0, 0
	for _, ag := range ags {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, _, err := db.ClaimBacklog(ctx, it.ID, id, false)
			mu.Lock()
			defer mu.Unlock()
			switch c := claimCode(err); c {
			case "":
				wins++
			case "conflict":
				conflicts++
			default:
				t.Errorf("unexpected %q", c)
			}
		}(ag.ID)
	}
	wg.Wait()
	var nw int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_item WHERE source_ref LIKE '%'||?||'%'`, it.ID).Scan(&nw)
	if wins != 1 || conflicts != len(ags)-1 || nw != 1 {
		t.Fatalf("wins %d conflicts %d work items %d", wins, conflicts, nw)
	}
}

func TestBacklogSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n := Node{ID: NewID(), Name: "n", IsSelf: true, LastSeenAt: Now()}
	db.UpsertNode(ctx, n)
	acc, _ := db.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	p, _ := db.CreateProject(ctx, Project{Name: "p"})
	ann := pv(t, db, n, acc, "Ann", p.ID)
	first, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "one", Intent: "do", CreatedBy: "user"})
	second, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "two", Intent: "do", CreatedBy: "user", DependsOn: []string{first.ID}})
	_, w, err := db.ClaimBacklog(ctx, first.ID, ann.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b, err := db.GetBacklog(ctx, first.ID)
	if err != nil || b.Status != "claimed" || b.WorkItemID != w.ID || b.ClaimedBy != ann.ID {
		t.Fatalf("after reopen: %+v %v", b, err)
	}
	if s, _ := db.GetBacklog(ctx, second.ID); !s.Blocked || len(s.DependsOn) != 1 {
		t.Fatalf("deps lost: %+v", s)
	}
	if _, _, err := db.ClaimBacklog(ctx, first.ID, ann.ID, false); claimCode(err) != "conflict" {
		t.Fatalf("re-claim after reopen: %v", err)
	}
	var nw int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_item`).Scan(&nw)
	if nw != 1 {
		t.Fatalf("work items %d", nw)
	}
}

// "Anyone" work needs an available Purrvisor: busy outside the queue, queued personal work or running tasks hold it
// back; an item named for the claimer is still allowed.
func TestBacklogAvailabilityForAnyone(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	add := func(assignee string) BacklogItem {
		b, err := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "t", Intent: "do", AssigneeAgentID: assignee, CreatedBy: "user"})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	claim := func(it BacklogItem, ag Agent, self bool) string {
		_, _, err := db.ClaimBacklog(ctx, it.ID, ag.ID, self)
		return claimCode(err)
	}

	// 1. busy outside its queue (status working, empty queue): refused for Anyone, allowed when named; the
	// Purrvisor asking for itself (MCP) is not judged by the status its own turn causes
	busy := pv(t, db, n, a, "Busy", p.ID)
	db.SetAgentStatus(ctx, busy.ID, "working", "chatting")
	if c := claim(add(""), busy, false); c != "conflict" {
		t.Fatalf("working Purrvisor claimed Anyone: %q", c)
	}
	if nx, ok, _ := db.NextBacklog(ctx, busy.ID, false); ok {
		t.Fatalf("next offered Anyone work to a busy Purrvisor: %+v", nx)
	}
	if c := claim(add(busy.ID), busy, false); c != "" {
		t.Fatalf("named claim while busy: %q", c)
	}
	if c := claim(add(""), busy, true); c != "conflict" { // the named item now sits in its queue and goes first
		t.Fatalf("self ask with queued personal work: %q", c)
	}
	db.SetAgentStatus(ctx, busy.ID, "waiting", "")
	if why, _ := db.AgentOccupied(ctx, busy.ID, false); why == "" {
		t.Fatal("waiting Purrvisor counts as available")
	}

	// 2. a queued personal item goes first
	q := pv(t, db, n, a, "Queued", p.ID)
	if _, err := db.AddWork(ctx, WorkItem{AgentID: q.ID, Text: "mine", Intent: "do", State: "queued"}, "back"); err != nil {
		t.Fatal(err)
	}
	if c := claim(add(""), q, true); c != "conflict" {
		t.Fatalf("queued personal item was jumped: %q", c)
	}
	if _, ok, _ := db.NextBacklog(ctx, q.ID, false); ok {
		t.Fatal("next offered Anyone work ahead of queued personal work")
	}

	// 3. a running background task occupies it (TODO: heavy/queued tasks once the task queue lands)
	tk := pv(t, db, n, a, "Tasky", p.ID)
	if c := claim(add(""), tk, true); c != "" {
		t.Fatalf("free Purrvisor refused: %q", c)
	}
	tk2 := pv(t, db, n, a, "Tasky2", p.ID)
	if _, err := db.CreateTask(ctx, Task{AgentID: tk2.ID, Name: "srv", Command: "sleep 1"}); err != nil {
		t.Fatal(err)
	}
	if open, _ := db.AgentHasOpenTasks(ctx, tk2.ID); !open {
		t.Fatal("running task not counted")
	}
	if c := claim(add(""), tk2, true); c != "conflict" {
		t.Fatalf("Purrvisor with a running task claimed Anyone: %q", c)
	}
}

func TestBacklogNoNewDepsOnClaimedOrDone(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	ann := pv(t, db, n, a, "Ann", p.ID)
	mk := func() BacklogItem {
		b, err := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "x", Intent: "do", CreatedBy: "user"})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	blocker, claimed, done := mk(), mk(), mk()
	if _, _, err := db.ClaimBacklog(ctx, claimed.ID, ann.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdateBacklog(ctx, done.ID, func(b *BacklogItem) error { b.Status = "done"; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{claimed.ID, done.ID} {
		if _, err := db.AddBacklogDep(ctx, id, blocker.ID); !errors.Is(err, ErrBacklogState) {
			t.Fatalf("dep on %s: %v", id, err)
		}
	}
	if b, _ := db.GetBacklog(ctx, claimed.ID); len(b.DependsOn) != 0 {
		t.Fatalf("dependency was stored: %+v", b)
	}
}

// A self-asking Purrvisor (MCP) skips only "working", never "waiting".
func TestBacklogSelfAskStatus(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	ag := pv(t, db, n, a, "Ann", p.ID)
	mk := func() BacklogItem {
		b, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "x", Intent: "do", CreatedBy: "user"})
		return b
	}
	db.SetAgentStatus(ctx, ag.ID, "waiting", "")
	if _, _, err := db.ClaimBacklog(ctx, mk().ID, ag.ID, true); claimCode(err) != "conflict" {
		t.Fatalf("waiting self-claim: %v", err)
	}
	if _, ok, _ := db.NextBacklog(ctx, ag.ID, false); ok {
		t.Fatal("next offered Anyone to a waiting Purrvisor")
	}
	db.SetAgentStatus(ctx, ag.ID, "working", "")
	if _, _, err := db.ClaimBacklog(ctx, mk().ID, ag.ID, true); err != nil {
		t.Fatalf("working self-claim: %v", err)
	}
}

// Task occupancy: a running-only task and a queued-only heavy task each occupy a Purrvisor for Anyone work (claim
// refused, next offers none); a queued light task does not; several tasks count once; a named item is still claimable.
func TestBacklogTaskOccupancy(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	add := func(assignee string) BacklogItem {
		b, err := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "t", Intent: "do", AssigneeAgentID: assignee, CreatedBy: "user"})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, tc := range []struct {
		name     string
		task     *Task
		occupied bool
	}{
		{"running only", &Task{Name: "srv", Command: "x"}, true},
		{"queued heavy only", &Task{Name: "build", Command: "x", Heavy: true, State: "queued"}, true},
		{"running heavy", &Task{Name: "build", Command: "x", Heavy: true}, true},
		{"queued light", &Task{Name: "light", Command: "x", State: "queued"}, false},
		{"no task", nil, false},
	} {
		ag := pv(t, db, n, a, tc.name, p.ID)
		if tc.task != nil {
			tc.task.AgentID = ag.ID
			if _, err := db.CreateTask(ctx, *tc.task); err != nil {
				t.Fatal(err)
			}
			if tc.name == "running only" { // a second matching task is not double counted
				db.CreateTask(ctx, Task{AgentID: ag.ID, Name: "b", Command: "x", Heavy: true, State: "queued"})
			}
		}
		why, _ := db.AgentOccupied(ctx, ag.ID, true)
		if (why != "") != tc.occupied {
			t.Fatalf("%s: occupied=%q", tc.name, why)
		}
		it := add("")
		_, _, err := db.ClaimBacklog(ctx, it.ID, ag.ID, true)
		if tc.occupied {
			if claimCode(err) != "conflict" {
				t.Fatalf("%s: Anyone claim: %v", tc.name, err)
			}
			if nx, got, _ := db.NextBacklog(ctx, ag.ID, false); got {
				t.Fatalf("%s: next offered %+v", tc.name, nx)
			}
			if _, _, err := db.ClaimBacklog(ctx, add(ag.ID).ID, ag.ID, true); err != nil {
				t.Fatalf("%s: named claim: %v", tc.name, err)
			}
		} else if err != nil {
			t.Fatalf("%s: free claim: %v", tc.name, err)
		}
		db.DeleteBacklog(ctx, it.ID)
	}
}

func TestBacklogMove(t *testing.T) {
	db, _, _, p := setup(t)
	ctx := context.Background()
	other, _ := db.CreateProject(ctx, Project{Name: "other"})
	add := func(proj, text string, prio int) BacklogItem {
		b, err := db.AddBacklog(ctx, BacklogItem{ProjectID: proj, Text: text, Intent: "do", Priority: prio, CreatedBy: "user"})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	order := func() string {
		l, err := db.ListBacklog(ctx, p.ID, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, b := range l {
			s += b.Text
		}
		return s
	}
	a, b, c, d := add(p.ID, "a", 0), add(p.ID, "b", 0), add(p.ID, "c", 0), add(p.ID, "d", 0)
	if order() != "abcd" {
		t.Fatal(order())
	}
	mv := func(id, before, after string, intent *string) error {
		_, _, err := db.MoveBacklog(ctx, id, before, after, intent, false)
		return err
	}
	if err := mv(d.ID, a.ID, "", nil); err != nil || order() != "dabc" {
		t.Fatalf("before first: %v %s", err, order())
	}
	if err := mv(d.ID, "", c.ID, nil); err != nil || order() != "abcd" {
		t.Fatalf("after last: %v %s", err, order())
	}
	if err := mv(a.ID, "", b.ID, nil); err != nil || order() != "bacd" {
		t.Fatalf("after b: %v %s", err, order())
	}
	// a move across the board column changes the intent in the same step
	inv := "investigate"
	got, _, err := db.MoveBacklog(ctx, c.ID, b.ID, "", &inv, false)
	if err != nil || got.Intent != "investigate" || order() != "cbad" {
		t.Fatalf("intent move: %v %+v %s", err, got, order())
	}
	// only the intent changes without an anchor
	disc := "discuss"
	if got, _, err = db.MoveBacklog(ctx, b.ID, "", "", &disc, false); err != nil || got.Intent != "discuss" || order() != "cbad" {
		t.Fatalf("intent only: %v %+v %s", err, got, order())
	}
	// the item adopts the anchor's priority (order is priority first)
	hi := add(p.ID, "hi", 5)
	if order() != "hicbad" {
		t.Fatal(order())
	}
	if got, _, err = db.MoveBacklog(ctx, hi.ID, "", d.ID, nil, false); err != nil || got.Priority != 0 || order() != "cbadhi" {
		t.Fatalf("adopt priority: %v %+v %s", err, got, order())
	}
	// refusals: itself, another project, a claimed or done anchor/item
	if err := mv(a.ID, a.ID, "", nil); !errors.Is(err, ErrBacklogState) {
		t.Fatalf("self: %v", err)
	}
	x := add(other.ID, "x", 0)
	if err := mv(a.ID, x.ID, "", nil); !errors.Is(err, ErrBacklogProject) {
		t.Fatalf("other project: %v", err)
	}
	if err := mv(a.ID, "nope", "", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown anchor: %v", err)
	}
	if _, err := db.UpdateBacklog(ctx, d.ID, func(i *BacklogItem) error { i.Status = "done"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := mv(a.ID, d.ID, "", nil); !errors.Is(err, ErrBacklogState) {
		t.Fatalf("done anchor: %v", err)
	}
	if err := mv(d.ID, a.ID, "", nil); !errors.Is(err, ErrBacklogState) {
		t.Fatalf("done item: %v", err)
	}
}
