package api_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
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

// A node that listens on loopback only (the MBP on the default --listen) sends no URL: the peer adopts it with no
// dialable URL, so it does not poll a dead address; the loopback node still pulls the peer.
func TestLoopbackCallerGetsARowWithoutURL(t *testing.T) {
	t.Parallel()
	mbp, deneb := newEnvOpts(t, envOpts{loopbackOnly: true}), newEnv(t)
	mbp.must("POST", "/nodes", map[string]string{"url": deneb.url, "key": deneb.tok}, nil)
	n, ok := deneb.nodeRow(mbp.m.NodeID)
	if !ok || n.URL != "" || n.Fingerprint == "" {
		t.Fatalf("deneb's row for the loopback node: %+v %v (want a row, no URL, pinned key)", n, ok)
	}
	var p store.Project
	deneb.must("POST", "/projects", map[string]any{"name": "made-on-deneb"}, &p)
	mbp.syncRun()
	if mbp.count(`SELECT COUNT(*) FROM project WHERE id=?`, p.ID) != 1 {
		t.Fatal("the loopback node did not pull from its peer")
	}
	deneb.syncRun() // skips the URL-less row: no attempt, no error
	if deneb.count(`SELECT COUNT(*) FROM sync_peer WHERE node_id=? AND COALESCE(last_error,'')<>''`, mbp.m.NodeID) != 0 {
		t.Fatal("deneb tried to reach the loopback node")
	}
}

// A first registration needs the pairing key: without credentials, or signed by a key nobody pinned, it is refused.
// A pinned node's signed re-registration is only for its own id.
func TestRegisterNeedsThePairingKeyOrItsOwnPinnedKey(t *testing.T) {
	t.Parallel()
	a, b, c := newEnv(t), newEnv(t), newEnv(t)
	var ic infoDoc
	c.must("GET", "/info", nil, &ic)
	reg, _ := json.Marshal(map[string]any{"node_id": c.m.NodeID, "identity": ic.Identity, "url": c.url})
	const path = "/api/v1/mesh/register"
	if code, _ := a.raw("POST", path, "", reg); code != 401 {
		t.Fatalf("register without credentials: %d", code)
	}
	if code, _ := a.raw("POST", path, auth.SignHeaderV2(c.identity(), c.m.NodeID, a.m.NodeID, "POST", path, reg, time.Now().UnixMilli()), reg); code != 401 {
		t.Fatalf("register signed by an unknown key: %d", code)
	}
	if _, ok := a.nodeRow(c.m.NodeID); ok || a.count(`SELECT COUNT(*) FROM node_key WHERE node_id=?`, c.m.NodeID) != 0 {
		t.Fatal("an unauthenticated registration was accepted")
	}
	// b is pinned on a; it may re-register itself, but not introduce c under its own signature
	b.must("POST", "/nodes", map[string]string{"url": a.url, "key": a.tok}, nil)
	if code, _ := a.raw("POST", path, auth.SignHeaderV2(b.identity(), b.m.NodeID, a.m.NodeID, "POST", path, reg, time.Now().UnixMilli()), reg); code != 403 {
		t.Fatalf("signed registration of another node id: %d", code)
	}
	if _, ok := a.nodeRow(c.m.NodeID); ok {
		t.Fatal("a peer introduced another node")
	}
}
