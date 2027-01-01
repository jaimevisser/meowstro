package api_test

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Pairing from one side only (POST /nodes on A, which registers A on B) makes both nodes peers: B gets a node row
// for A with A's URL and signs its calls to it, so each side pulls the other and data syncs both ways.

func (e *env) nodeRow(id string) (store.Node, bool) {
	e.t.Helper()
	var ns []store.Node
	e.must("GET", "/nodes", nil, &ns)
	for _, n := range ns {
		if n.ID == id {
			return n, true
		}
	}
	return store.Node{}, false
}

// syncedBothWays creates a project on each node and checks each arrives on the other, and that each has a sync_peer
// row for the other afterwards.
func syncedBothWays(t *testing.T, a, b *env) {
	t.Helper()
	var pa, pb store.Project
	a.must("POST", "/projects", map[string]any{"name": "made-on-a"}, &pa)
	b.must("POST", "/projects", map[string]any{"name": "made-on-b"}, &pb)
	if st := b.syncRun(); len(st.Parked) != 0 {
		t.Fatalf("parked on b: %v", st.Parked)
	}
	if st := a.syncRun(); len(st.Parked) != 0 {
		t.Fatalf("parked on a: %v", st.Parked)
	}
	if b.count(`SELECT COUNT(*) FROM project WHERE id=?`, pa.ID) != 1 {
		t.Error("the project made on A is not on B")
	}
	if a.count(`SELECT COUNT(*) FROM project WHERE id=?`, pb.ID) != 1 {
		t.Error("the project made on B is not on A")
	}
	if b.count(`SELECT COUNT(*) FROM sync_peer WHERE node_id=?`, a.m.NodeID) != 1 {
		t.Error("B has no sync_peer for A")
	}
	if a.count(`SELECT COUNT(*) FROM sync_peer WHERE node_id=?`, b.m.NodeID) != 1 {
		t.Error("A has no sync_peer for B")
	}
}

func TestPairingOneSideMakesBothNodesPeers(t *testing.T) {
	t.Parallel()
	a, b := newEnv(t), newEnv(t)
	a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)

	n, ok := b.nodeRow(a.m.NodeID)
	if !ok {
		t.Fatal("B has no node row for A after A paired with it")
	}
	if n.URL != a.url || n.IsSelf || n.Fingerprint == "" {
		t.Fatalf("B's row for A: %+v (want url %s and a pinned key)", n, a.url)
	}
	if b.count(`SELECT reg_sent FROM node_key WHERE node_id=?`, a.m.NodeID) != 1 {
		t.Fatal("B does not sign its calls to A")
	}
	syncedBothWays(t, a, b)

	// pairing the other way by hand as well (what the UI did before) keeps working and stores B's pairing key for A
	b.must("POST", "/nodes", map[string]string{"url": a.url, "key": a.tok}, nil)
	if n, _ := b.nodeRow(a.m.NodeID); n.URL != a.url {
		t.Fatalf("B's row for A after pairing back: %+v", n)
	}
	if b.count(`SELECT COUNT(*) FROM node WHERE id=? AND auth_token=?`, a.m.NodeID, a.tok) != 1 {
		t.Fatal("pairing back by hand did not store the pairing key")
	}
}

// A pair made before registration created node rows (deneb's state: B pinned A's key, no node row, no sync_peer)
// heals at A's next poll after a restart: A re-registers itself over a signed call and B adopts it.
func TestOneSidedPairHealsAtThePoll(t *testing.T) {
	t.Parallel()
	a, b := newEnv(t), newEnv(t)
	a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
	b.sql(`DELETE FROM node WHERE id=?`, a.m.NodeID)
	b.sql(`DELETE FROM sync_peer WHERE node_id=?`, a.m.NodeID)
	b.sql(`UPDATE node_key SET reg_sent=0 WHERE node_id=?`, a.m.NodeID)
	if _, ok := b.nodeRow(a.m.NodeID); ok {
		t.Fatal("setup: B still has A")
	}

	a.m.ForgetAnnouncementsForTest() // A restarted (reinstall)
	a.m.PollPeersForTest()
	n, ok := b.nodeRow(a.m.NodeID)
	if !ok || n.URL != a.url {
		t.Fatalf("the one-sided pair did not heal: %+v %v", n, ok)
	}
	syncedBothWays(t, a, b)
}

// The heal keeps the unpair fence: a node B removed is not re-created by A's signed re-registration.
func TestHealDoesNotRestoreARemovedNode(t *testing.T) {
	t.Parallel()
	a, b := newEnv(t), newEnv(t)
	a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
	b.must("DELETE", "/nodes/"+a.m.NodeID, nil, nil)

	a.m.ForgetAnnouncementsForTest()
	a.m.PollPeersForTest()
	a.m.PollPeersForTest() // the second poll re-registers with the pairing key after the first got 401
	if _, ok := b.nodeRow(a.m.NodeID); ok {
		t.Fatal("A's re-registration re-created the node B removed")
	}
	if b.count(`SELECT COUNT(*) FROM node_key WHERE node_id=?`, a.m.NodeID) != 0 {
		t.Fatal("A's key is pinned again on B")
	}
	if b.count(`SELECT COUNT(*) FROM node_unpaired WHERE node_id=?`, a.m.NodeID) != 1 {
		t.Fatal("the removal record is gone")
	}
}
