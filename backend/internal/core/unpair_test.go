package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	if err := a.AcceptRegistration(ctx, peer.NodeID, peer.IdentityDoc()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("registration of a removed node: %v", err)
	}
	if _, err := a.DB.GetNodeKey(ctx, peer.NodeID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the removed node's key was pinned again (%v)", err)
	}
}
