package auth

import (
	"context"
	"fmt"
)

// KindForwarded is a user's request that another node (the entry node) authenticated and forwarded here over POST
// /mesh/forward (mesh slice F2, docs/design/mesh-one-workspace.md §4 "Re-authorisation at the owner"): a local token
// or an OIDC user there. It has the rights of the local token on the routes that are forwarded; a route that wants
// the local token itself (KindLocal: credentials, the local class) refuses it, and those are never forwarded anyway.
const KindForwarded Kind = "forwarded"

// Forwarded says who a forwarded request came from: the entry node that signed the forward and the caller it
// authenticated (its credential kind and subject there).
type Forwarded struct {
	From       string // the entry node (the signer of POST /mesh/forward)
	CallerKind Kind   // KindLocal, KindOIDC or KindPairing at the entry node
	Subject    string // the OIDC subject ("" otherwise)
}

type forwardedKey struct{}

// ForwardedOf reports whether ctx belongs to a forwarded request, and from whom.
func ForwardedOf(ctx context.Context) (Forwarded, bool) {
	f, ok := ctx.Value(forwardedKey{}).(Forwarded)
	return f, ok
}

// ForwardedContext is the auth context a forwarded request runs under on this node: a local or OIDC caller becomes
// KindForwarded (the subject kept), a pairing-key caller stays KindPairing with the limits it has here, so it can
// never gain user rights by forwarding. Any other caller kind is refused (a node's own calls, a peer signature, an
// agent token before cat-move M5, an unknown kind). The signer of the outer call is removed (PeerOf is "" inside),
// so the request cannot pass for a peer call.
func ForwardedContext(ctx context.Context, f Forwarded) (context.Context, error) {
	var k Kind
	switch f.CallerKind {
	case KindLocal, KindOIDC:
		k = KindForwarded
	case KindPairing:
		k = KindPairing
	default:
		return nil, fmt.Errorf("caller kind %q cannot be forwarded", f.CallerKind)
	}
	if f.CallerKind != KindOIDC {
		f.Subject = ""
	}
	ctx = context.WithValue(ctx, kindKey{}, k)
	ctx = context.WithValue(ctx, peerKey{}, "")
	ctx = context.WithValue(ctx, sigVerKey{}, 0)
	ctx = context.WithValue(ctx, subjectKey{}, f.Subject)
	return context.WithValue(ctx, forwardedKey{}, f), nil
}
