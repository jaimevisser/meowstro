package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// pairAll pairs every node with every other one (what startNodes does for fresh nodes).
func pairAll(es ...*env) {
	for _, a := range es {
		for _, b := range es {
			if a != b {
				a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
			}
		}
	}
}

// errCode is the error code of an API error body ("" if there is none).
func errCode(body string) string {
	var e struct{ Error struct{ Code string } }
	json.Unmarshal([]byte(body), &e)
	return e.Error.Code
}

// Mesh slice R1, signature v2: a call is bound to its target and its nonce. A call signed for C is refused by B
// (wrong_target), the same call twice is refused (replayed), and v1 from a peer that advertises mesh 2 only reaches
// GET /info.
func TestMeshSigV2TargetAndReplay(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 3)
	a, b, c := ns[0], ns[1], ns[2]
	const path = "/api/v1/mesh/cursors"

	forC := auth.SignHeaderV2(a.identity(), a.m.NodeID, c.m.NodeID, "GET", path, nil, time.Now().UnixMilli())
	if code, body := b.raw("GET", path, forC, nil); code != 401 || errCode(body) != "wrong_target" {
		t.Fatalf("a call signed for C, sent to B: %d %s", code, body)
	}
	if code, body := c.raw("GET", path, forC, nil); code != 200 {
		t.Fatalf("the same call at its target: %d %s", code, body)
	}
	if code, body := c.raw("GET", path, forC, nil); code != 401 || errCode(body) != "replayed" {
		t.Fatalf("the same nonce twice: %d %s", code, body)
	}
	// a fresh nonce for the same request is fine
	if code, body := c.raw("GET", path, auth.SignHeaderV2(a.identity(), a.m.NodeID, c.m.NodeID, "GET", path, nil, time.Now().UnixMilli()), nil); code != 200 {
		t.Fatalf("a fresh nonce: %d %s", code, body)
	}

	// A advertises mesh 2, so B takes v1 from it only on GET /info (a stale view of B's capabilities heals there)
	now := time.Now().UnixMilli()
	if code, body := b.raw("GET", path, auth.SignHeader(a.identity(), a.m.NodeID, "GET", path, nil, now), nil); code != 401 || errCode(body) != "v1_refused" {
		t.Fatalf("v1 from a v2 peer: %d %s", code, body)
	}
	if code, body := b.raw("GET", "/api/v1/info", auth.SignHeader(a.identity(), a.m.NodeID, "GET", "/api/v1/info", nil, now), nil); code != 200 {
		t.Fatalf("v1 GET /info from a v2 peer: %d %s", code, body)
	}

	// Meowstro-Body: stream drops the body from the signature, so it is only accepted on an upgrade request
	hdr := auth.SignHeaderV2(a.identity(), a.m.NodeID, b.m.NodeID, "POST", "/api/v1/mesh/nudge", nil, time.Now().UnixMilli())
	code, body := b.rawHeaders("POST", "/api/v1/mesh/nudge", map[string]string{"Authorization": hdr, auth.BodyHeader: auth.BodyStream}, []byte(`{"node_id":"x"}`))
	if code != 401 || !strings.Contains(body, "streamed body") {
		t.Fatalf("a streamed body on a plain POST: %d %s", code, body)
	}

	// the peers themselves sign v2 to each other: sync works with v1 switched off everywhere
	for _, e := range ns {
		e.must("PUT", "/settings/mesh", map[string]any{"accept_v1": false}, nil)
	}
	for _, e := range ns {
		st := e.syncRun()
		for _, p := range st.Peers {
			if m, o := e.peerSync(st, p.NodeID); m != "" || o != "" {
				t.Fatalf("v2-only sync %s -> %s: memory %q ops %q", e.m.NodeID, p.NodeID, m, o)
			}
		}
	}
}

// A node from before R1 (capability mesh absent: signs and accepts v1 only) still syncs with a v2 node, both ways.
// Switching mesh.accept_v1 off on the v2 node refuses the old node's calls; its own calls to the old node stay v1.
func TestMeshSigV1NodeStillSyncs(t *testing.T) {
	t.Parallel()
	a := newEnv(t)
	old := newEnvOpts(t, envOpts{meshLegacyV1: true})
	pairAll(a, old)

	var info struct {
		Node struct {
			Capabilities struct{ Mesh int }
		}
	}
	a.must("GET", "/info", nil, &info)
	if info.Node.Capabilities.Mesh != core.MeshVersion {
		t.Fatalf("a v2 node advertises mesh %d", info.Node.Capabilities.Mesh)
	}
	info.Node.Capabilities.Mesh = 0 // an absent field leaves the old value
	old.must("GET", "/info", nil, &info)
	if info.Node.Capabilities.Mesh != 0 {
		t.Fatalf("an old node advertises mesh %d", info.Node.Capabilities.Mesh)
	}

	a.userLog("walrus from the v2 node")
	old.userLog("narwhal from the v1 node")
	a.m.FlushMemoryForTest()
	old.m.FlushMemoryForTest()
	syncOK := func(e, peer *env) string {
		t.Helper()
		st := e.syncRun()
		m, o := e.peerSync(st, peer.m.NodeID)
		return m + o
	}
	if err := syncOK(a, old); err != "" {
		t.Fatalf("v2 node pulling from the v1 node: %s", err)
	}
	if err := syncOK(old, a); err != "" {
		t.Fatalf("v1 node pulling from the v2 node: %s", err)
	}
	for _, e := range []*env{a, old} {
		got := e.logTexts()
		for _, want := range []string{"walrus from the v2 node", "narwhal from the v1 node"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in\n%s", want, got)
			}
		}
	}

	var ms struct {
		AcceptV1 bool `json:"accept_v1"`
	}
	if a.must("GET", "/settings/mesh", nil, &ms); !ms.AcceptV1 {
		t.Fatal("mesh.accept_v1 defaults to off")
	}
	if a.must("PUT", "/settings/mesh", map[string]any{"accept_v1": false}, &ms); ms.AcceptV1 {
		t.Fatal("mesh.accept_v1 still on")
	}
	if err := syncOK(old, a); !strings.Contains(err, "v1_refused") && !strings.Contains(err, "401") {
		t.Fatalf("v1 node with accept_v1 off: %q", err)
	}
	if err := syncOK(a, old); err != "" {
		t.Fatalf("the v2 node's own calls to the v1 node: %s", err)
	}
	a.must("PUT", "/settings/mesh", map[string]any{"accept_v1": true}, nil)
	if err := syncOK(old, a); err != "" {
		t.Fatalf("v1 node after accept_v1 is back on: %s", err)
	}
}
