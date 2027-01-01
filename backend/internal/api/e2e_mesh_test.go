package api_test

import (
	"encoding/json"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/events"
)

// peerSync is the sync status of one peer of e, by node id.
func (e *env) peerSync(st syncStatus, id string) (memErr, opsErr string) {
	e.t.Helper()
	for _, p := range st.Peers {
		if p.NodeID == id {
			return p.Memory.Error, p.Ops.Error
		}
	}
	e.t.Fatalf("no peer %s in %+v", id, st.Peers)
	return "", ""
}

// pollStatuses runs one peer poll on e and returns the node.status events it published, by node id.
func (e *env) pollStatuses() map[string]string {
	e.t.Helper()
	ch, cancel := e.m.Bus.Subscribe()
	defer cancel()
	e.m.PollPeersForTest() // synchronous: its events are published (stored, then fanned out) before it returns
	got := map[string]string{}
	for {
		select {
		case ev := <-ch:
			var s events.NodeStatus
			if ev.Type == "node.status" && json.Unmarshal(ev.Payload, &s) == nil && s.Status != "" {
				got[s.NodeID] = s.Status
			}
		default:
			return got
		}
	}
}

// R0 of the mesh design: every peer call goes through mesh.Client, so a pair blocked in the test network is a peer
// that cannot be reached. A blocked pair marks the peer offline and fails sync with it; a third node is unaffected;
// unblocking brings sync back.
func TestMeshBlockedPairMarksPeerOffline(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 3)
	a, b, c := ns[0], ns[1], ns[2]
	st := a.syncRun()
	for _, x := range []*env{b, c} {
		if m, o := a.peerSync(st, x.m.NodeID); m != "" || o != "" {
			t.Fatalf("before the block: memory %q ops %q", m, o)
		}
	}

	a.block(b)
	if got := a.pollStatuses(); got[b.m.NodeID] != "offline" || got[c.m.NodeID] != "" {
		t.Fatalf("node.status after the block: %v (want %s offline, nothing for C)", got, b.m.NodeID)
	}
	st = a.syncRun()
	if m, _ := a.peerSync(st, b.m.NodeID); m == "" {
		t.Fatalf("sync with a blocked peer did not fail: %+v", st.Peers)
	}
	if m, o := a.peerSync(st, c.m.NodeID); m != "" || o != "" {
		t.Fatalf("C is not blocked but failed: memory %q ops %q", m, o)
	}
	// both ways: B cannot reach A either, while both servers stay up for their own UI
	if got := b.pollStatuses(); got[a.m.NodeID] != "offline" {
		t.Fatalf("B's node.status after the block: %v", got)
	}
	a.must("GET", "/info", nil, nil)
	b.must("GET", "/info", nil, nil)

	a.unblock(b)
	if got := a.pollStatuses(); got[b.m.NodeID] == "offline" {
		t.Fatalf("still offline after unblocking: %v", got)
	}
	st = a.syncRun()
	if m, o := a.peerSync(st, b.m.NodeID); m != "" || o != "" {
		t.Fatalf("sync did not recover after unblocking: memory %q ops %q", m, o)
	}
}
