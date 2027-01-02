package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// unpairRace is node A with a fake peer whose GET /info answers only after the user removed the peer on A: the poll
// listed the node before the removal and gets a valid answer after it (the interleaving behind the
// TestUnpairedNodeGetsNoMoreSecrets flake).
type unpairRace struct {
	a          *Manager
	peerID     string
	registered atomic.Int32 // POST /mesh/register calls A made to the peer
}

func newUnpairRace(t *testing.T, regSent bool) *unpairRace {
	t.Helper()
	ctx := context.Background()
	a, peer := testManager(t), testManager(t)
	t.Cleanup(a.Close)
	t.Cleanup(peer.Close)
	u := &unpairRace{a: a, peerID: peer.NodeID}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/info":
			if err := a.DeleteNode(ctx, peer.NodeID); err != nil { // DELETE /nodes/{id} lands now
				t.Error(err)
			}
			if err := a.RevokeNodeSecrets(ctx, peer.NodeID); err != nil {
				t.Error(err)
			}
			json.NewEncoder(w).Encode(map[string]any{
				"node":     store.Node{ID: peer.NodeID, Name: "peer", Capabilities: json.RawMessage(`{"worker":true}`)},
				"identity": peer.IdentityDoc(),
			})
		case "/api/v1/mesh/register":
			u.registered.Add(1)
			w.Write([]byte(`{"ok":true}`))
		default:
			http.Error(w, "down", http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	if err := a.DB.UpsertNode(ctx, store.Node{ID: peer.NodeID, Name: "peer", URL: srv.URL, AuthToken: "pairing-key"}); err != nil {
		t.Fatal(err)
	}
	if regSent { // keys already exchanged: the poll goes straight to its signed GET /info
		if err := a.PinNodeKey(ctx, peer.NodeID, peer.IdentityDoc()); err != nil {
			t.Fatal(err)
		}
		if err := a.DB.SetNodeKeyRegSent(ctx, peer.NodeID); err != nil {
			t.Fatal(err)
		}
	}
	return u
}

// gone checks that nothing brought the removed peer back: no node row, no pinned key, no signed access.
func (u *unpairRace) gone(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if n, err := u.a.DB.GetNode(ctx, u.peerID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the node row came back: %+v (%v)", n, err)
	}
	if _, err := u.a.DB.GetNodeKey(ctx, u.peerID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the key was pinned again (%v)", err)
	}
	if u.a.PeerKeyLookup(ctx, u.peerID) != nil {
		t.Error("the removed node still passes signed calls")
	}
}

// A poll that listed the peer before DELETE /nodes/{id} neither re-pins its key from the /info answer nor re-creates
// the row (peers.go: PinNodeKey, then UpsertNode).
func TestPollAfterUnpairDoesNotRestoreThePeer(t *testing.T) {
	t.Parallel()
	u := newUnpairRace(t, true)
	u.a.pollPeers()
	u.gone(t)
}

// Same, on the path of a peer that is not registered yet: RegisterWithPeer fetches /info, pins and registers.
func TestRegisterAfterUnpairDoesNotRestoreThePeer(t *testing.T) {
	t.Parallel()
	u := newUnpairRace(t, false)
	u.a.pollPeers()
	u.gone(t)
	if n := u.registered.Load(); n != 0 {
		t.Errorf("A introduced itself to the removed node %d times", n)
	}
}

// A removed node that registers itself again with the pairing key (POST /mesh/register, which it does on its own
// poll once our 401 tells it we forgot it) is refused.
func TestRemovedNodeCannotRegisterItselfBack(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, peer := testManager(t), testManager(t)
	t.Cleanup(a.Close)
	t.Cleanup(peer.Close)
	if err := a.PinNodeKey(ctx, peer.NodeID, peer.IdentityDoc()); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteNode(ctx, peer.NodeID); err != nil { // a node that only paired with us: a key, no row
		t.Fatal(err)
	}
	if err := a.AcceptRegistration(ctx, withURL(peer.registration(), "http://10.0.0.9:7777")); !errors.Is(err, ErrForbidden) {
		t.Fatalf("registration of a removed node: %v", err)
	}
	if _, err := a.DB.GetNodeKey(ctx, peer.NodeID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the removed node's key was pinned again (%v)", err)
	}
	if n, err := a.DB.GetNode(ctx, peer.NodeID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the removed node's row was created by its registration: %+v (%v)", n, err)
	}
	// the row insert is fenced on its own too: a removal that lands between the pin and the insert keeps the row out
	if created, err := a.DB.AdoptNode(ctx, store.Node{ID: peer.NodeID, Name: "peer", URL: "http://10.0.0.9:7777"}); err != nil || created {
		t.Fatalf("AdoptNode of a removed node: created=%v err=%v", created, err)
	}
	if _, err := a.DB.GetNode(ctx, peer.NodeID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("AdoptNode re-created a removed node")
	}
}

// A registration makes the registering node a peer here (node row with its URL, our calls to it signed), fills in
// the URL of a stub row, and never touches a row paired by hand.
func TestAcceptRegistrationAdoptsThePeer(t *testing.T) {
	ctx := context.Background()
	a, peer, other := testManager(t), testManager(t), testManager(t)
	t.Cleanup(a.Close)
	t.Cleanup(peer.Close)
	t.Cleanup(other.Close)
	if err := a.AcceptRegistration(ctx, withURL(peer.registration(), "http://10.0.0.9:7777")); err != nil {
		t.Fatal(err)
	}
	n, err := a.DB.GetNode(ctx, peer.NodeID)
	if err != nil || n.URL != "http://10.0.0.9:7777" || n.AuthToken != "" || n.IsSelf {
		t.Fatalf("node row: %+v (%v)", n, err)
	}
	if k, err := a.DB.GetNodeKey(ctx, peer.NodeID); err != nil || !k.RegSent {
		t.Fatalf("calls to the registered node are not signed: %+v (%v)", k, err)
	}
	// a later registration from another address does not move a known URL
	if err := a.AcceptRegistration(ctx, withURL(peer.registration(), "http://10.0.0.10:7777")); err != nil {
		t.Fatal(err)
	}
	if n, _ := a.DB.GetNode(ctx, peer.NodeID); n.URL != "http://10.0.0.9:7777" {
		t.Fatalf("URL moved: %q", n.URL)
	}
	// a stub (no URL) gets the URL; a row paired by hand keeps URL, name and key
	if err := a.DB.UpsertNode(ctx, store.Node{ID: other.NodeID, Name: "stub"}); err != nil {
		t.Fatal(err)
	}
	if err := a.AcceptRegistration(ctx, withURL(other.registration(), "http://10.0.0.11:7777")); err != nil {
		t.Fatal(err)
	}
	if n, _ := a.DB.GetNode(ctx, other.NodeID); n.URL != "http://10.0.0.11:7777" || n.Name != "stub" {
		t.Fatalf("stub: %+v", n)
	}
}

func withURL(r Registration, url string) Registration { r.URL = url; return r }

func TestAdvertisedURL(t *testing.T) {
	for listen, want := range map[string]string{
		"127.0.0.1:7777":    "",
		"localhost:7777":    "",
		"0.0.0.0:7777":      "",
		"[::]:7777":         "",
		":7777":             "",
		"192.168.0.12:7777": "http://192.168.0.12:7777",
		"[fd00::1]:80":      "http://[fd00::1]:80",
		"deneb.lan:7777":    "http://deneb.lan:7777",
		"":                  "",
		"bogus":             "",
		"10.0.0.1:0":        "",
	} {
		if got := advertisedURL(listen); got != want {
			t.Errorf("%q: got %q, want %q", listen, got, want)
		}
	}
}

// The untrusted fields of a registration are bounded; the node id and key are never taken from them.
func TestRegistrationFieldsAreBounded(t *testing.T) {
	ctx := context.Background()
	a, peer := testManager(t), testManager(t)
	t.Cleanup(a.Close)
	t.Cleanup(peer.Close)
	r := peer.registration()
	r.Name = strings.Repeat("n", 500)
	r.URL = "file:///etc/passwd"
	r.Capabilities = json.RawMessage(`[1,2,3]`)
	if err := a.AcceptRegistration(ctx, r); err != nil {
		t.Fatal(err)
	}
	n, err := a.DB.GetNode(ctx, peer.NodeID)
	if err != nil || len(n.Name) != maxRegNameLen || n.URL != "" || string(n.Capabilities) != "{}" {
		t.Fatalf("row: %+v (%v)", n, err)
	}
	for _, u := range []string{"http://user:pw@10.0.0.1:7777", "http://10.0.0.1:7777/?x=1", "ftp://10.0.0.1", "http://" + strings.Repeat("a", maxRegURLLen)} {
		if got := cleanRegistration(Registration{URL: u}).URL; got != "" {
			t.Errorf("%q kept as %q", u, got)
		}
	}
	if got := cleanRegistration(Registration{URL: " https://deneb.example/ "}).URL; got != "https://deneb.example" {
		t.Errorf("good URL: %q", got)
	}
}
