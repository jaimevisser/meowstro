package api_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Slice 1 of docs/design/sync-node-local-state.md: a Purrvisor's work queue, a kitten's assignment, its check runs and
// the node's account logins replicate read-only to the other nodes.

func queueIDs(q core.WorkQueue) string {
	var s []string
	for _, w := range q.Items {
		s = append(s, w.ID+":"+w.State)
	}
	return strings.Join(s, ",")
}

// catOwnedWorld starts a Purrvisor with an active and a queued work item, and a kitten with an assignment that ran
// one task, all on a.
func catOwnedWorld(t *testing.T, a *env) (acc store.Account, pv, kid store.Agent, items []store.WorkItem) {
	t.Helper()
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	a.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID}, &pv)
	for _, text := range []string{"say first job", "say second job"} {
		var w store.WorkItem
		a.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text}, &w)
		items = append(items, w)
	}
	a.waitOn("first item dispatched", func() bool {
		w, err := a.m.DB.GetWorkItem(context.Background(), items[0].ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && a.settled(pv.ID)
	})
	a.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "parent_id": pv.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "look into it", "kind": "research"}}, &kid)
	a.waitSettled(kid.ID)
	a.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"probe\",\"command\":\"echo probe\"}"}, nil)
	a.waitOn("task finished", func() bool {
		ts, _ := a.m.DB.ListTasks(context.Background(), kid.ID)
		return len(ts) == 1 && ts[0].State == "exited" && a.settled(kid.ID)
	})
	return
}

func assignmentsOf(e *env, agentID string) []store.Assignment {
	e.t.Helper()
	var out struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	e.must("GET", "/agents/"+agentID+"/assignments", nil, &out)
	return out.Assignments
}

func TestOwnedQueueAndAssignmentReplicate(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	acc, pv, kid, items := catOwnedWorld(t, a)

	if st := b.syncRun(); len(st.Parked) != 0 || st.Peers[0].Ops.Error != "" {
		t.Fatalf("status: %+v", st)
	}
	// the queue is the same on both nodes, with the same ids, and read-only on B
	var qa, qb core.WorkQueue
	a.must("GET", "/agents/"+pv.ID+"/work", nil, &qa)
	b.must("GET", "/agents/"+pv.ID+"/work", nil, &qb)
	if queueIDs(qa) == "" || queueIDs(qa) != queueIDs(qb) || qa.Items[0].ID != items[0].ID || qa.Items[0].State != "active" {
		t.Fatalf("queues differ:\nA %s\nB %s", queueIDs(qa), queueIDs(qb))
	}
	if qa.Items[0].Replica || !qb.Items[0].Replica || !qb.Items[1].Replica {
		t.Fatalf("replica flags: A %+v B %+v", qa.Items[0], qb.Items)
	}
	// the assignment and its verification
	sa, sb := assignmentsOf(a, kid.ID), assignmentsOf(b, kid.ID)
	if len(sa) != 1 || len(sb) != 1 || sa[0].ID != sb[0].ID || sb[0].Goal != "look into it" || sa[0].Replica || !sb[0].Replica {
		t.Fatalf("assignments: A %+v B %+v", sa, sb)
	}
	var va, vb core.Verification
	a.must("GET", "/agents/"+kid.ID+"/verification", nil, &va)
	b.must("GET", "/agents/"+kid.ID+"/verification", nil, &vb)
	if vb.AssignmentID != sa[0].ID || vb.State != va.State || vb.Kind != "research" {
		t.Fatalf("verification: A %+v B %+v", va, vb)
	}
	// the task's metadata (not its output, not its path)
	var ta, tb []store.Task
	a.must("GET", "/agents/"+kid.ID+"/tasks", nil, &ta)
	b.must("GET", "/agents/"+kid.ID+"/tasks", nil, &tb)
	if len(ta) != 1 || len(tb) != 1 || ta[0].ID != tb[0].ID || tb[0].State != "exited" || tb[0].ExitCode == nil || *tb[0].ExitCode != 0 || tb[0].AssignmentID == nil || *tb[0].AssignmentID != sa[0].ID {
		t.Fatalf("tasks: A %+v B %+v", ta, tb)
	}
	if b.count(`SELECT COUNT(*) FROM task WHERE cwd NOT IN ('','-')`) != 0 || b.count(`SELECT COUNT(*) FROM task_output`) != 0 {
		t.Fatal("a path or task output reached the replica")
	}
	// A's login status is visible on B (spawn and handover checks); its home is not
	var accs []store.Account
	b.must("GET", "/accounts", nil, &accs)
	ready := false
	for _, x := range accs {
		for _, n := range x.Nodes {
			ready = ready || (x.ID == acc.ID && n.NodeID == a.m.NodeID && n.Status == "ready")
		}
	}
	if !ready || b.count(`SELECT COUNT(*) FROM account_node WHERE home_path<>''`) != 0 {
		t.Fatalf("account nodes on B: %+v", accs)
	}

	// with A out of reach, every write to the replica queue, assignment or task answers 409 replica, owner offline
	// (reachable, they are forwarded: forward_e2e_test.go)
	b.block(a)
	asg, task := sa[0].ID, ta[0].ID
	for _, c := range []struct{ method, path string }{
		{"POST", "/agents/" + pv.ID + "/work"}, {"POST", "/agents/" + pv.ID + "/work/pause"}, {"POST", "/agents/" + pv.ID + "/work/next"},
		{"PATCH", "/work/" + items[1].ID}, {"DELETE", "/work/" + items[1].ID}, {"POST", "/work/" + items[0].ID + "/complete"},
		{"POST", "/work/" + items[0].ID + "/redeliver"}, {"POST", "/work/" + items[1].ID + "/block"},
		{"POST", "/agents/" + kid.ID + "/assignments/" + asg + "/ack"}, {"POST", "/agents/" + kid.ID + "/assignments/" + asg + "/review"},
		{"POST", "/tasks/" + task + "/stop"}, {"POST", "/tasks/" + task + "/retry"},
	} {
		code, er := b.code(c.method, c.path, map[string]any{"text": "x", "reason": "x", "receipt": map[string]any{"outcome": "x"}})
		if code != 409 || er.Error.Code != "replica" || er.Error.OwnerNode != a.m.NodeID || !er.Error.OwnerOffline {
			t.Fatalf("%s %s on a replica: %d %+v", c.method, c.path, code, er)
		}
	}
	// the core paths refuse too (MCP tools of a local Purrvisor reach them directly)
	if _, err := b.m.EnqueueWork(context.Background(), pv.ID, core.WorkSpec{Text: "sneak"}); err == nil {
		t.Fatal("EnqueueWork on a replica queue succeeded")
	}
	if n := b.count(`SELECT COUNT(*) FROM oplog WHERE origin=? AND tbl<>'project_replica'`, b.m.NodeID); n != 0 {
		t.Fatalf("B wrote %d own ops", n)
	}
	b.unblock(a)

	// the owner completes the active item: the next one is dispatched on A only, and B follows
	a.must("POST", "/work/"+items[0].ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "done"}}, nil)
	a.waitOn("second item dispatched", func() bool {
		w, err := a.m.DB.GetWorkItem(context.Background(), items[1].ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && a.settled(pv.ID)
	})
	b.syncRun()
	b.must("GET", "/agents/"+pv.ID+"/work", nil, &qb)
	if len(qb.Items) != 1 || qb.Items[0].ID != items[1].ID || qb.Items[0].State != "active" || len(qb.Finished) != 1 || qb.Finished[0].State != "done" {
		t.Fatalf("queue on B after completion: %+v", qb)
	}
	if strings.Contains(b.transcript(pv.ID), "Work queue: your next item") != strings.Contains(a.transcript(pv.ID), "Work queue: your next item") {
		t.Fatal("transcripts diverged")
	}

	// the primary node is a synced setting, shown in /info on every node
	if code, _ := a.code("PUT", "/settings/primary-node", map[string]string{"node_id": "NOPE"}); code != 400 {
		t.Fatalf("unknown primary node: %d", code)
	}
	a.must("PUT", "/settings/primary-node", map[string]string{"node_id": b.m.NodeID}, nil)
	b.syncRun()
	var info struct {
		PrimaryNodeID string `json:"primary_node_id"`
	}
	b.must("GET", "/info", nil, &info)
	if info.PrimaryNodeID != b.m.NodeID {
		t.Fatalf("primary node on B: %q", info.PrimaryNodeID)
	}

	// A goes away: B still serves the queue and the assignment
	a.stop()
	b.must("GET", "/agents/"+pv.ID+"/work", nil, &qb)
	sb = assignmentsOf(b, kid.ID)
	if len(qb.Items) != 1 || len(sb) != 1 {
		t.Fatalf("with the owner offline: %+v %+v", qb, sb)
	}
}

// A node that joins after the owner compacted its oplog gets the queue through the snapshot; an item the owner
// deletes while the node is behind the horizon is swept.
func TestOwnedQueueLateJoinerAndSweep(t *testing.T) {
	slowTest(t)
	t.Parallel()
	a, c := newEnv(t), newEnv(t)
	_, pv, kid, items := catOwnedWorld(t, a)
	var extra store.WorkItem
	a.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "say later", "mode": "later"}, &extra)
	a.compact()

	pairLate(a, c)
	if st := c.syncRun(); st.Peers[0].Ops.NeedsResync || st.Peers[0].Ops.Error != "" || len(st.Parked) != 0 {
		t.Fatalf("status: %+v parked %+v", st.Peers[0].Ops, st.Parked)
	}
	var qa, qc core.WorkQueue
	a.must("GET", "/agents/"+pv.ID+"/work", nil, &qa)
	c.must("GET", "/agents/"+pv.ID+"/work", nil, &qc)
	if queueIDs(qa) != queueIDs(qc) || len(qc.Items) != 3 {
		t.Fatalf("queues differ:\nA %s\nC %s", queueIDs(qa), queueIDs(qc))
	}
	if c.count(`SELECT COUNT(*) FROM assignment WHERE agent_id=?`, kid.ID) != 1 || c.count(`SELECT COUNT(*) FROM task WHERE agent_id=?`, kid.ID) != 1 {
		t.Fatal("assignment or task missing on the late joiner")
	}

	c.stop()
	a.must("DELETE", "/work/"+extra.ID, nil, nil)
	a.must("PATCH", "/work/"+items[1].ID, map[string]any{"text": "say second job, edited"}, nil)
	a.compact()
	c.start()
	if st := c.syncRun(); st.Peers[0].Ops.NeedsResync || st.Peers[0].Ops.Error != "" {
		t.Fatalf("status: %+v", st.Peers[0].Ops)
	}
	if c.count(`SELECT COUNT(*) FROM work_item WHERE id=?`, extra.ID) != 0 {
		t.Fatal("the deleted item survived on C")
	}
	if c.count(`SELECT COUNT(*) FROM work_item WHERE id=? AND text='say second job, edited'`, items[1].ID) != 1 {
		t.Fatal("the edit did not reach C")
	}
}
