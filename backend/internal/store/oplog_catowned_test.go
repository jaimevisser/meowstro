package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

// Slice 1 of docs/design/sync-node-local-state.md: a cat's work queue, assignments, reviews and task metadata, and
// the node's account logins, replicate as owned rows.

func count(t *testing.T, db *DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func str(t *testing.T, db *DB, q string, args ...any) string {
	t.Helper()
	var s string
	if err := db.QueryRow(q, args...).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCatOwnedTablesReplicate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	_, ag, _ := ownedWorld(t, a)
	accID := str(t, a, `SELECT account_id FROM agent WHERE id=?`, ag.ID)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := a.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO work_item(id,agent_id,seq,text,state,created_at) VALUES('W1',?,1,'first','active',1),('W2',?,2,'second','queued',2)`, ag.ID, ag.ID)
	exec(`INSERT INTO work_queue(agent_id,paused) VALUES(?,1)`, ag.ID)
	asg, err := a.CreateAssignment(ctx, Assignment{AgentID: ag.ID, Goal: "one", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO assignment_review(assignment_id,submission_seq,requirement_id,decision,by,note,head,at,by_id) VALUES(?,1,'r1','approve','user','ok','',1,'')`, asg.ID)
	exec(`INSERT INTO task(id,agent_id,name,command,cwd,started_at,assignment_id) VALUES('T1',?,'check','go test','/home/a/wt',1,?),('T2',?,'dev','x','/home/a/elsewhere',2,NULL)`, ag.ID, asg.ID, ag.ID)
	exec(`INSERT INTO account_node(account_id,node_id,home_path,status) VALUES(?,'NODEA','/home/a/accounts/f','ready')`, accID)

	_, pk, ch := ship(t, a, b, "NODEA")
	if pk != 0 {
		t.Fatalf("parked %v", mustParked(b))
	}
	if got := str(t, b, `SELECT group_concat(id||':'||state, ',') FROM (SELECT id,state FROM work_item ORDER BY seq)`); got != "W1:active,W2:queued" {
		t.Fatalf("work items on B: %s", got)
	}
	if count(t, b, `SELECT paused FROM work_queue WHERE agent_id=?`, ag.ID) != 1 {
		t.Fatal("work_queue did not replicate")
	}
	if count(t, b, `SELECT COUNT(*) FROM assignment_review WHERE assignment_id=? AND decision='approve'`, asg.ID) != 1 {
		t.Fatal("the review did not replicate")
	}
	// paths stay on the owner: the worktree root is sent as '' (what verification matches), anything else as '-'
	if got := str(t, b, `SELECT group_concat(id||'='||cwd, ',') FROM (SELECT id,cwd FROM task ORDER BY id)`); got != "T1=,T2=-" {
		t.Fatalf("task cwd on B: %s", got)
	}
	if got := str(t, b, `SELECT home_path||'|'||status FROM account_node WHERE account_id=? AND node_id='NODEA'`, accID); got != "|ready" {
		t.Fatalf("account_node on B: %q", got)
	}
	if n, _ := b.LocalSeq(ctx); n != 0 {
		t.Fatalf("applying wrote %d local ops", n)
	}
	// the changes name the cat (the UI events are per cat), the rows are flagged as replicas on B only
	agents := map[string]string{}
	for _, c := range ch {
		agents[c.Table] = c.AgentID
	}
	for _, tbl := range []string{"work_item", "work_queue", "assignment", "assignment_review", "task"} {
		if agents[tbl] != ag.ID {
			t.Fatalf("change of %s names agent %q", tbl, agents[tbl])
		}
	}
	if w, _ := b.GetWorkItem(ctx, "W1"); !w.Replica {
		t.Fatal("W1 is not a replica on B")
	}
	if w, _ := a.GetWorkItem(ctx, "W1"); w.Replica {
		t.Fatal("W1 is a replica on its owner")
	}
	if s, _ := b.GetAssignment(ctx, asg.ID); !s.Replica || len(s.Reviews) != 1 {
		t.Fatalf("assignment on B: %+v", s)
	}

	// the owner switches the active item and then touches the old one again, so the new active item arrives first:
	// the replica's stale active item steps aside instead of failing the unique index
	exec(`UPDATE work_item SET state='done' WHERE id='W1'`)
	exec(`UPDATE work_item SET state='active' WHERE id='W2'`)
	exec(`UPDATE work_item SET text='first (done)' WHERE id='W1'`)
	// the same for the one active assignment, and a reverted assignment whose seq is reused under a new id
	asg2, err := a.CreateAssignment(ctx, Assignment{AgentID: ag.ID, Goal: "two", Kind: "research"}) // closes "one"
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE assignment SET ack_note='late' WHERE id=?`, asg.ID)
	if err := a.RevertAssignment(ctx, asg2.ID, asg.ID); err != nil {
		t.Fatal(err)
	}
	asg3, err := a.CreateAssignment(ctx, Assignment{AgentID: ag.ID, Goal: "three", Kind: "research"}) // seq 2 again
	if err != nil || asg3.Seq != asg2.Seq {
		t.Fatalf("setup: %+v %v", asg3, err)
	}
	exec(`UPDATE assignment SET ack_note='later' WHERE id=?`, asg.ID)
	if _, pk, _ := ship(t, a, b, "NODEA"); pk != 0 {
		t.Fatalf("parked %v", mustParked(b))
	}
	if got := str(t, b, `SELECT group_concat(id||':'||state||':'||text, ',') FROM (SELECT * FROM work_item ORDER BY seq)`); got != "W1:done:first (done),W2:active:second" {
		t.Fatalf("work items after the switch: %s", got)
	}
	want := str(t, a, `SELECT group_concat(id||':'||seq||':'||state, ',') FROM (SELECT * FROM assignment ORDER BY seq)`)
	if got := str(t, b, `SELECT group_concat(id||':'||seq||':'||state, ',') FROM (SELECT * FROM assignment ORDER BY seq)`); got != want {
		t.Fatalf("assignments: B %s, A %s", got, want)
	}

	// a replica never dispatches: the compare-and-set of the queue checks that the cat runs here
	if _, changed, _ := b.WorkTransition(ctx, "W2", "done", []string{"active"}, nil); changed || str(t, b, `SELECT state FROM work_item WHERE id='W2'`) != "active" {
		t.Fatal("a replica moved an item")
	}
	if _, ok, _ := b.ClaimWork(ctx, ag.ID, ClaimOpts{}); ok {
		t.Fatal("a replica claimed an item")
	}
	if ws, _ := b.UndispatchedWork(ctx); len(ws) != 0 {
		t.Fatalf("a replica would redeliver %d items", len(ws))
	}
	exec(`UPDATE work_item SET state='queued' WHERE id='W2'`)
	ship(t, a, b, "NODEA")
	if ids, _ := b.AgentsWithReadyWork(ctx); len(ids) != 0 {
		t.Fatalf("a replica would dispatch for %v", ids)
	}
	if ids, _ := a.AgentsWithReadyWork(ctx); len(ids) != 1 {
		t.Fatalf("the owner sees no ready work: %v", ids)
	}

	// C forges a work item and a task for A's cat, and a login row for A's node: all rejected
	hlc := func(i int) string { return fmt.Sprintf("%013d-%04d-NODEC", Now(), i) }
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	forged := []Op{
		{Origin: "NODEC", Seq: 1, HLC: hlc(0), Table: "work_item", PK: "FORGED", Op: "put", Ins: true, Cols: map[string]json.RawMessage{
			"id": raw("FORGED"), "agent_id": raw(ag.ID), "seq": raw(9), "text": raw("evil"), "intent": raw("do"), "state": raw("queued"), "source_ref": raw("{}"),
			"blocked_reason": raw(""), "created_at": raw(1), "started_at": raw(0), "dispatched_at": raw(0), "completed_at": raw(0)}},
		{Origin: "NODEC", Seq: 2, HLC: hlc(1), Table: "task", PK: "T1", Op: "del"},
		{Origin: "NODEC", Seq: 3, HLC: hlc(2), Table: "account_node", PK: accID + "/NODEA", Op: "put", Ins: true, Cols: map[string]json.RawMessage{
			"account_id": raw(accID), "node_id": raw("NODEA"), "home_path": raw(""), "status": raw("error")}},
	}
	if _, _, _, err := b.ApplyOps(ctx, "NODEC", forged, Now()); err != nil {
		t.Fatal(err)
	}
	if count(t, b, `SELECT COUNT(*) FROM work_item WHERE id='FORGED'`) != 0 || count(t, b, `SELECT COUNT(*) FROM task WHERE id='T1'`) != 1 ||
		str(t, b, `SELECT status FROM account_node WHERE node_id='NODEA'`) != "ready" {
		t.Fatal("a forged op was applied")
	}
	rej := 0
	for _, p := range mustParked(b) {
		if p.Rejected {
			rej++
		}
	}
	if rej != 3 {
		t.Fatalf("%d rejected, want 3: %v", rej, mustParked(b))
	}

	// a late joiner's sweep removes the work items and tasks the owner deleted while it was behind the horizon
	chs, err := b.SweepOwned(ctx, "work_item", "NODEA", map[string]bool{"W2": true})
	if err != nil || len(chs) != 1 || chs[0].PK != "W1" || chs[0].AgentID != ag.ID {
		t.Fatalf("sweep: %+v %v", chs, err)
	}
	if _, err := b.SweepOwned(ctx, "task", "NODEA", map[string]bool{"T1": true}); err != nil {
		t.Fatal(err)
	}
	if got := str(t, b, `SELECT group_concat(id) FROM (SELECT id FROM work_item UNION ALL SELECT id FROM task ORDER BY 1)`); got != "T1,W2" {
		t.Fatalf("after the sweep: %s", got)
	}
	if chs, _ := b.SweepOwned(ctx, "assignment", "NODEA", nil); len(chs) != 0 {
		t.Fatal("assignments are not swept (never deleted without their cat)")
	}
}
