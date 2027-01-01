package auth

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/seal"
)

// The handler of a signed call learns the signature version (POST /mesh/forward takes v2 only).
func TestSigVersionInContext(t *testing.T) {
	idA, err := seal.LoadIdentity(filepath.Join(t.TempDir(), "a"))
	if err != nil {
		t.Fatal(err)
	}
	a := New(Config{})
	a.SetPeers(Peers{Self: "B", Clock: clock.NewFake(time.Now()),
		Key: func(_ context.Context, id string) ed25519.PublicKey { return idA.Public("A").Ed },
		V1:  func(context.Context, string) V1Policy { return V1Accept }})
	var ver int
	var peer string
	h := a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ver, peer = SigVersionOf(r.Context()), PeerOf(r.Context())
	}))
	const p = "/api/v1/mesh/forward"
	for want, authz := range map[int]string{
		2: SignHeaderV2(idA, "A", "B", "POST", p, nil, time.Now().UnixMilli()),
		1: SignHeader(idA, "A", "POST", p, nil, time.Now().UnixMilli()),
	} {
		r := httptest.NewRequest("POST", p, nil)
		r.Header.Set("Authorization", authz)
		ver, peer = 0, ""
		h.ServeHTTP(httptest.NewRecorder(), r)
		if ver != want || peer != "A" {
			t.Fatalf("signed v%d: the handler saw v%d from %q", want, ver, peer)
		}
	}
}

// A forwarded request runs as a forwarded user or a pairing caller, never as a peer or the local token, and only
// known caller kinds are accepted.
func TestForwardedContext(t *testing.T) {
	outer := context.WithValue(context.WithValue(context.WithValue(context.Background(), kindKey{}, KindPeer), peerKey{}, "B"), sigVerKey{}, 2)
	for kind, want := range map[Kind]Kind{KindLocal: KindForwarded, KindOIDC: KindForwarded, KindPairing: KindPairing} {
		ctx, err := ForwardedContext(outer, Forwarded{From: "B", CallerKind: kind, Subject: "sub-1"})
		if err != nil {
			t.Fatal(err)
		}
		f, ok := ForwardedOf(ctx)
		if KindOf(ctx) != want || PeerOf(ctx) != "" || SigVersionOf(ctx) != 0 || !ok || f.From != "B" {
			t.Fatalf("%s: kind %s peer %q ver %d forwarded %v", kind, KindOf(ctx), PeerOf(ctx), SigVersionOf(ctx), ok)
		}
		if wantSub := map[bool]string{true: "sub-1", false: ""}[kind == KindOIDC]; SubjectOf(ctx) != wantSub {
			t.Fatalf("%s: subject %q", kind, SubjectOf(ctx))
		}
	}
	for _, kind := range []Kind{KindPeer, KindNone, KindForwarded, "agent", "device", "LOCAL"} {
		if _, err := ForwardedContext(outer, Forwarded{From: "B", CallerKind: kind}); err == nil {
			t.Fatalf("caller kind %q was accepted", kind)
		}
	}
}
