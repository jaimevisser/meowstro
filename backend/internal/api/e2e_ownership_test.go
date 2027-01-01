package api_test

import (
	"context"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Slice F1 of docs/design/mesh-one-workspace.md: Server.handle resolves a request's owner from its route's ownership
// class. Since F2 agent-class writes are forwarded to the owner (forward_e2e_test.go); these tests cover the owner
// resolution with the owner out of reach, and the classes that are still refused.

// Writes to an assignment resolve its owner from the assignment itself (owner kind "assignment", the {aid} of
// /agents/{id}/assignments/{aid}/...), so a path that pairs a local cat with a replica's assignment goes to the
// assignment's owner too: with A blocked, 409 replica, owner offline.
func TestAssignmentWritesOnAReplicaAnswer409(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	a.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "look into it", "kind": "research"}}, &kid)
	a.waitSettled(kid.ID)
	if st := b.syncRun(); len(st.Parked) != 0 || st.Peers[0].Ops.Error != "" {
		t.Fatalf("status: %+v", st)
	}
	sb := assignmentsOf(b, kid.ID)
	if len(sb) != 1 || !sb[0].Replica {
		t.Fatalf("assignment on B: %+v", sb)
	}
	asg := sb[0].ID
	// a cat of B's own, to pair with A's assignment in the path
	var accB store.Account
	b.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake on B"}, &accB)
	local := b.spawnCat(proj.ID, accB.ID, "Local", "say hello from B")

	b.block(a)
	body := map[string]any{"note": "x", "submission": 1, "requirement": "r1", "decision": "approve"}
	for _, agentID := range []string{kid.ID, local.ID} {
		for _, verb := range []string{"ack", "review", "signoff"} {
			path := "/agents/" + agentID + "/assignments/" + asg + "/" + verb
			code, er := b.code("POST", path, body)
			if code != 409 || er.Error.Code != "replica" || er.Error.OwnerNode != a.m.NodeID || er.Error.OwnerName == "" {
				t.Fatalf("POST %s on a replica: %d %+v", path, code, er)
			}
			if !er.Error.OwnerOffline || er.Error.Reason != "no_route" {
				t.Fatalf("POST %s: the forward to a blocked owner: %+v", path, er)
			}
		}
	}
	// nothing was applied, on either node
	for _, e := range []*env{a, b} {
		got, err := e.m.DB.GetAssignment(context.Background(), asg)
		if err != nil || got.Ack != nil || got.State != "active" {
			t.Fatalf("assignment after the refused writes: %+v %v", got, err)
		}
	}
	// the owner still takes the same write
	if code, er := a.code("POST", "/agents/"+kid.ID+"/assignments/"+asg+"/ack", map[string]any{"note": "ok"}); code != 200 {
		t.Fatalf("ack on the owner: %d %+v", code, er)
	}
}

// node-class routes take ?node=: another paired node is refused (not forwarded before slice F3), this node is
// served, an unknown node is 404. A spawn's node_id resolves the same way.
func TestNodeClassRefusesAnotherNode(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	if code, er := b.code("GET", "/settings/keep-awake?node="+a.m.NodeID, nil); code != 409 || er.Error.Code != "replica" || er.Error.OwnerNode != a.m.NodeID {
		t.Fatalf("keep-awake for A on B: %d %+v", code, er)
	}
	if code, er := b.code("PUT", "/settings/task-limits?node="+a.m.NodeID, map[string]any{"heavy_slots": 3}); code != 409 || er.Error.Code != "replica" {
		t.Fatalf("task limits for A on B: %d %+v", code, er)
	}
	if code, _ := b.code("GET", "/settings/keep-awake?node="+b.m.NodeID, nil); code != 200 {
		t.Fatalf("keep-awake for B itself: %d", code)
	}
	if code, er := b.code("GET", "/settings/keep-awake?node=01NOSUCHNODE0000000000000", nil); code != 404 {
		t.Fatalf("keep-awake for an unknown node: %d %+v", code, er)
	}
	// shared and local routes ignore ?node=
	if code, _ := b.code("GET", "/settings/general-context?node="+a.m.NodeID, nil); code != 200 {
		t.Fatalf("a shared route with ?node=: %d", code)
	}
	var acc store.Account
	b.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	b.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	if code, er := b.code("POST", "/agents", map[string]any{"kind": "agent", "name": "Far", "project_id": proj.ID, "account_id": acc.ID, "node_id": a.m.NodeID}); code != 409 || er.Error.Code != "replica" || er.Error.OwnerNode != a.m.NodeID {
		t.Fatalf("spawn on A through B: %d %+v", code, er)
	}
	if n := b.count(`SELECT COUNT(*) FROM agent WHERE name='Far'`); n != 0 {
		t.Fatalf("the refused spawn created %d agents", n)
	}
}
