package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/seal"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// raw sends a request with exactly the given Authorization header.
func (e *env) raw(method, path, authz string, body []byte) (int, string) {
	e.t.Helper()
	return e.rawHeaders(method, path, map[string]string{"Authorization": authz}, body)
}

// rawHeaders sends a request with exactly the given headers (an empty value is left out).
func (e *env) rawHeaders(method, path string, h map[string]string, body []byte) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.url+path, bytes.NewReader(body))
	for k, v := range h {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// identity loads the node identity file of e (to sign calls as that node).
func (e *env) identity() *seal.Identity {
	e.t.Helper()
	id, err := seal.LoadIdentity(filepath.Join(e.m.Cfg.DataDir, "node-identity"))
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

type infoDoc struct {
	Identity struct{ Ed25519, X25519, Sig, Fingerprint string } `json:"identity"`
}

func TestNodeKeysArePinnedAtPairing(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var ib infoDoc
	b.must("GET", "/info", nil, &ib)
	if ib.Identity.Fingerprint == "" {
		t.Fatal("no identity in /info")
	}
	var nodes []store.Node
	a.must("GET", "/nodes", nil, &nodes)
	var seen bool
	for _, n := range nodes {
		if n.ID == b.m.NodeID {
			seen = n.Fingerprint == ib.Identity.Fingerprint && !n.KeyChanged
		}
	}
	if !seen {
		t.Fatalf("A did not pin B's key: %+v", nodes)
	}
	if st := a.syncRun(); !st.Peers[0].Registered || st.Peers[0].Fingerprint != ib.Identity.Fingerprint {
		t.Fatalf("status: %+v", st.Peers[0])
	}
	if b.count(`SELECT COUNT(*) FROM node_key WHERE node_id=?`, a.m.NodeID) != 1 {
		t.Fatal("B did not pin A")
	}
}

func TestNodeKeyImpersonationAndChangeAreRefused(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 3)
	a, b, c := ns[0], ns[1], ns[2]
	var ic infoDoc
	c.must("GET", "/info", nil, &ic)
	// C's key presented under B's node id: the statement signature binds the node id
	if code := a.do("POST", "/mesh/register", map[string]any{"node_id": b.m.NodeID, "identity": ic.Identity}, nil); code != 400 {
		t.Fatalf("forged registration: %d", code)
	}
	// a node id that is already pinned to another key
	var ib infoDoc
	b.must("GET", "/info", nil, &ib)
	a.sql(`UPDATE node_key SET x25519=zeroblob(32) WHERE node_id=?`, b.m.NodeID)
	var e struct{ Error struct{ Code string } }
	if code := a.do("POST", "/mesh/register", map[string]any{"node_id": b.m.NodeID, "identity": ib.Identity}, &e); code != 409 || e.Error.Code != "key_changed" {
		t.Fatalf("changed key: %d %+v", code, e)
	}
	var nodes []store.Node
	a.must("GET", "/nodes", nil, &nodes)
	for _, n := range nodes {
		if n.ID == b.m.NodeID && !n.KeyChanged {
			t.Fatal("key_changed not shown")
		}
	}
	// signed calls of a node whose key changed are refused
	if code, _ := a.raw("GET", "/api/v1/mesh/cursors", auth.SignHeaderV2(b.identity(), b.m.NodeID, a.m.NodeID, "GET", "/api/v1/mesh/cursors", nil, time.Now().UnixMilli()), nil); code != 401 {
		t.Fatalf("signed call with changed key: %d", code)
	}
	// re-pairing (remove, add) pins the key anew
	a.must("DELETE", "/nodes/"+b.m.NodeID, nil, nil)
	if a.count(`SELECT COUNT(*) FROM node_key WHERE node_id=?`, b.m.NodeID) != 0 {
		t.Fatal("pin survived the unpair")
	}
}

func TestSignedPeerCalls(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	const path = "/api/v1/mesh/cursors"
	now := time.Now().UnixMilli()
	if code, _ := a.raw("GET", path, "", nil); code != 401 {
		t.Fatalf("no credentials: %d", code)
	}
	if code, body := a.raw("GET", path, auth.SignHeaderV2(b.identity(), b.m.NodeID, a.m.NodeID, "GET", path, nil, now), nil); code != 200 {
		t.Fatalf("valid signature: %d %s", code, body)
	}
	if code, _ := a.raw("GET", path, auth.SignHeaderV2(b.identity(), b.m.NodeID, a.m.NodeID, "GET", path, nil, now-10*60*1000), nil); code != 401 {
		t.Fatalf("stale timestamp: %d", code)
	}
	if code, _ := a.raw("GET", path, auth.SignHeaderV2(b.identity(), b.m.NodeID, a.m.NodeID, "GET", "/api/v1/mesh/ops", nil, now), nil); code != 401 {
		t.Fatalf("signature for another path: %d", code)
	}
	if code, _ := a.raw("GET", path, auth.SignHeaderV2(b.identity(), "01UNKNOWNNODE", a.m.NodeID, "GET", path, nil, now), nil); code != 401 {
		t.Fatalf("unregistered caller: %d", code)
	}
	if code, _ := a.raw("GET", path, auth.SignHeaderV2(a.identity(), b.m.NodeID, a.m.NodeID, "GET", path, nil, now), nil); code != 401 {
		t.Fatalf("signed with another node's key: %d", code)
	}
	if code, _ := a.raw("GET", "/api/v1/agents", auth.SignHeaderV2(b.identity(), b.m.NodeID, a.m.NodeID, "GET", "/api/v1/agents", nil, now), nil); code != 403 {
		t.Fatalf("a node key must only open peer routes: %d", code)
	}
}

// Rotating the pairing key must not break pairs that already exchanged keys, and the pairing key is no credential for
// the peer routes.
func TestPairingKeyOnlyIntroduces(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key := "pairing-key-pairing-key-pairing-0123456"
	a := newEnvAuth(t, auth.Config{PairingKey: key, PairingFile: filepath.Join(dir, "pairing-key")})
	b := newEnv(t)
	b.must("POST", "/nodes", map[string]string{"url": a.url, "key": key}, nil)
	a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
	if code, _ := a.raw("GET", "/api/v1/mesh/cursors", "Bearer "+key, nil); code != 403 {
		t.Fatalf("pairing key on a peer route: %d", code)
	}
	if code, _ := a.raw("GET", "/api/v1/info", "Bearer "+key, nil); code != 200 {
		t.Fatalf("pairing key on /info: %d", code)
	}
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "before-rotation"}, &p)
	a.must("POST", "/pairing/rotate", nil, nil)
	syncBoth(a, b)
	if _, code := b.projectJSON(p.ID); code != 200 {
		t.Fatalf("sync broke after the pairing key rotated: %d", code)
	}
}

// Unpairing is final: the removed node still holds our pairing key, but registering itself again with it is refused,
// so its signed calls stay refused. Pairing it again by hand (POST /nodes) is the one way back and works.
func TestUnpairIsFinalUntilPairedAgainByHand(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	const path = "/mesh/cursors"
	var ib infoDoc
	b.must("GET", "/info", nil, &ib)
	reg, _ := json.Marshal(map[string]any{"node_id": b.m.NodeID, "identity": ib.Identity})

	a.must("DELETE", "/nodes/"+b.m.NodeID, nil, nil)
	if code, body := a.raw("POST", "/api/v1/mesh/register", "Bearer "+a.tok, reg); code != 403 {
		t.Fatalf("the removed node registered itself again: %d %s", code, body)
	}
	if n := a.count(`SELECT COUNT(*) FROM node_key WHERE node_id=?`, b.m.NodeID); n != 0 {
		t.Fatalf("the removed node's key is pinned again: %d", n)
	}
	if code, _ := a.peerCall(b, "GET", path, nil); code != 401 {
		t.Fatalf("the removed node still passes: %d", code)
	}

	a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
	if n := a.count(`SELECT COUNT(*) FROM node_key WHERE node_id=?`, b.m.NodeID); n != 1 {
		t.Fatalf("pairing by hand did not pin the key: %d", n)
	}
	if code, body := a.peerCall(b, "GET", path, nil); code != 200 {
		t.Fatalf("the node paired again by hand is refused: %d %s", code, body)
	}
	if code, body := a.raw("POST", "/api/v1/mesh/register", "Bearer "+a.tok, reg); code != 200 {
		t.Fatalf("register after pairing again by hand: %d %s", code, body)
	}
}
