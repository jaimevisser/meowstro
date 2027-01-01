package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/seal"
)

// The replay set is bounded in time (on the node clock) and in size per node, and fails closed when full.
func TestReplaySetBounds(t *testing.T) {
	clk := clock.NewFake(time.Unix(1_800_000_000, 0))
	s := newReplaySet(clk, 10*time.Minute, 3)
	if err := s.check("A", "n1"); err != nil {
		t.Fatal(err)
	}
	if err := s.check("A", "n1"); err == nil || err.code != "replayed" {
		t.Fatalf("the same nonce twice: %v", err)
	}
	if err := s.check("B", "n1"); err != nil {
		t.Fatalf("the nonce set is per node: %v", err)
	}
	clk.Advance(4 * time.Minute)
	s.check("A", "n2")
	s.check("A", "n3")
	if err := s.check("A", "n4"); err == nil || err.code != "replay_capacity" || err.status != http.StatusTooManyRequests {
		t.Fatalf("a full set must refuse, not forget: %v", err)
	}
	if err := s.check("A", "n1"); err == nil || err.code != "replayed" {
		t.Fatalf("still remembered while full: %v", err)
	}
	clk.Advance(6 * time.Minute) // n1 is 10 minutes old: expired; n2, n3 stay
	if n := s.size("A"); n != 2 {
		t.Fatalf("after the window: %d live entries, want 2", n)
	}
	if n := s.size("B"); n != 0 {
		t.Fatalf("B's entry outlived the window: %d", n)
	}
	if err := s.check("A", "n4"); err != nil {
		t.Fatalf("room again after the oldest expired: %v", err)
	}
	if err := s.check("A", "n2"); err == nil {
		t.Fatal("n2 is still within its window")
	}
	clk.Advance(10 * time.Minute)
	n := s.size("A") // expires everything
	s.mu.Lock()
	left := len(s.peers)
	s.mu.Unlock()
	if n != 0 || left != 0 {
		t.Fatalf("everything expired, %d nodes left", left)
	}
	var nilSet *replaySet
	if err := nilSet.check("A", "n"); err == nil {
		t.Fatal("no replay set must fail closed")
	}
}

// A long run through the queue keeps its backing array within twice the live entries.
func TestReplaySetCompacts(t *testing.T) {
	clk := clock.NewFake(time.Unix(1_800_000_000, 0))
	s := newReplaySet(clk, time.Minute, 1000)
	for i := 0; i < 10_000; i++ {
		if err := s.check("A", string(rune('a'+i%26))+strings.Repeat("x", i%7)+string(rune(i))); err != nil {
			t.Fatal(i, err)
		}
		clk.Advance(100 * time.Millisecond) // 600 live at a time
	}
	s.mu.Lock()
	p := s.peers["A"]
	live, backing := len(p.seen), cap(p.order)
	s.mu.Unlock()
	if live > 601 || backing > 4*live {
		t.Fatalf("live %d, backing array %d", live, backing)
	}
}

// verifySigned end to end through the middleware: v2 target and nonce, the v1 policy, the legacy seam.
func TestSignedCallVersions(t *testing.T) {
	dir := t.TempDir()
	idA, err := seal.LoadIdentity(filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	pubA := idA.Public("A")
	pol := V1Accept
	a := New(Config{})
	a.SetPeers(Peers{Self: "B", Clock: clock.NewFake(time.Now()),
		Key: func(_ context.Context, id string) ed25519.PublicKey {
			if id == "A" {
				return pubA.Ed
			}
			return nil
		},
		V1: func(context.Context, string) V1Policy { return pol }})
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	call := func(method, path, authz string) (int, string) {
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = "192.0.2.1:1"
		r.Header.Set("Authorization", authz)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var e struct{ Error struct{ Code string } }
		json.Unmarshal(w.Body.Bytes(), &e)
		return w.Code, e.Error.Code
	}
	now := time.Now().UnixMilli()
	const p = "/api/v1/mesh/ops"
	v2 := SignHeaderV2(idA, "A", "B", "GET", p, nil, now)
	if c, _ := call("GET", p, v2); c != 204 {
		t.Fatalf("v2: %d", c)
	}
	if c, code := call("GET", p, v2); c != 401 || code != "replayed" {
		t.Fatalf("v2 replayed: %d %s", c, code)
	}
	if c, code := call("GET", p, SignHeaderV2(idA, "A", "C", "GET", p, nil, now)); c != 401 || code != "wrong_target" {
		t.Fatalf("v2 for C: %d %s", c, code)
	}
	forged := strings.Replace(SignHeaderV2(idA, "A", "C", "GET", p, nil, now), "to=C", "to=B", 1)
	if c, _ := call("GET", p, forged); c != 401 {
		t.Fatalf("a rewritten target must break the signature: %d", c)
	}
	if c, _ := call("GET", p, SignHeader(idA, "A", "GET", p, nil, now)); c != 204 {
		t.Fatalf("v1 from an old peer: %d", c)
	}
	pol = V1InfoOnly
	if c, code := call("GET", p, SignHeader(idA, "A", "GET", p, nil, now)); c != 401 || code != "v1_refused" {
		t.Fatalf("v1 from a v2 peer: %d %s", c, code)
	}
	if c, _ := call("GET", "/api/v1/info", SignHeader(idA, "A", "GET", "/api/v1/info", nil, now)); c != 204 {
		t.Fatalf("v1 GET /info from a v2 peer: %d", c)
	}
	pol = V1Refuse
	if c, code := call("GET", "/api/v1/info", SignHeader(idA, "A", "GET", "/api/v1/info", nil, now)); c != 401 || code != "v1_refused" {
		t.Fatalf("v1 with accept_v1 off: %d %s", c, code)
	}
	a.SetPeers(Peers{Self: "B", Key: a.peers.Key, LegacyV1: true})
	if c, _ := call("GET", p, SignHeaderV2(idA, "A", "B", "GET", p, nil, now)); c != 401 {
		t.Fatalf("a legacy node refuses v2: %d", c)
	}
	if c, _ := call("GET", p, SignHeader(idA, "A", "GET", p, nil, now)); c != 204 {
		t.Fatalf("a legacy node takes v1: %d", c)
	}
}

// A replay must not slip through at the edge of the skew window: a call whose ts is maxSkew in the future is accepted
// at t0, and the same header replayed at t0+2*maxSkew still passes the (inclusive) skew check, so its nonce must still
// be remembered. With replayWindow == 2*maxSkew it had just expired and the replay got in.
func TestReplayAtSkewBoundary(t *testing.T) {
	idA, err := seal.LoadIdentity(filepath.Join(t.TempDir(), "a"))
	if err != nil {
		t.Fatal(err)
	}
	pubA := idA.Public("A")
	t0 := time.Unix(1_800_000_000, 0)
	clk := clock.NewFake(t0)
	a := New(Config{})
	a.SetPeers(Peers{Self: "B", Clock: clk,
		Key: func(context.Context, string) ed25519.PublicKey { return pubA.Ed },
		V1:  func(context.Context, string) V1Policy { return V1Refuse }})
	const p = "/api/v1/mesh/ops"
	hdr := SignHeaderV2(idA, "A", "B", "GET", p, nil, t0.Add(maxSkew).UnixMilli())
	verify := func(at time.Time) *sigError {
		r := httptest.NewRequest("GET", p, nil)
		r.Header.Set("Authorization", hdr)
		_, _, e := a.verifySigned(r, at.UnixMilli())
		return e
	}
	if e := verify(t0); e != nil {
		t.Fatalf("first call at t0: %+v", e)
	}
	replay := t0.Add(2 * maxSkew)
	clk.Set(replay)
	if e := verify(replay); e == nil || e.code != "replayed" {
		t.Fatalf("replay at t0+2*maxSkew must be refused as replayed, got %+v", e)
	}
}
