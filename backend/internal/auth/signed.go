package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/seal"
)

// KindPeer is a registered node that signed the request with its Ed25519 key (docs/sync.md, stage 4b).
const KindPeer Kind = "peer"

const (
	sigScheme     = "Meowstro-Sig "
	maxSkew       = 5 * time.Minute
	maxSkewMS     = int64(maxSkew / time.Millisecond)
	maxSignedBody = 8 << 20
	meshPrefix    = "/api/v1/mesh/"
	registerPath  = "/api/v1/mesh/register"
	infoPath      = "/api/v1/info"
	nonceBytes    = 16

	// BodyHeader set to BodyStream marks a v2 call whose body is a stream: the signature covers an empty body
	// (design/mesh-one-workspace.md §3). Only accepted on an upgrade request (a link, relay or forward stream).
	BodyHeader = "Meowstro-Body"
	BodyStream = "stream"
)

type peerKey struct{}
type sigVerKey struct{}

// PeerOf is the node id that signed the request ("" if it was not a signed call).
func PeerOf(ctx context.Context) string { s, _ := ctx.Value(peerKey{}).(string); return s }

// SigVersionOf is the signature version of a signed call (1 or 2; 0 if the request was not signed).
func SigVersionOf(ctx context.Context) int { v, _ := ctx.Value(sigVerKey{}).(int); return v }

// V1Policy is whether a signature v1 from a given node is accepted.
type V1Policy int

const (
	V1Refuse   V1Policy = iota // mesh.accept_v1 is off: only v2
	V1Accept                   // the node does not advertise capabilities.mesh = 2 (it predates R1)
	V1InfoOnly                 // the node advertises v2: a v1 call only reaches GET /info, so a stale view of our capabilities heals
)

// Peers is what the verifier of signed calls needs from the node.
type Peers struct {
	Self  string                                                     // this node's id: a v2 call must be addressed to it
	Key   func(ctx context.Context, nodeID string) ed25519.PublicKey // pinned key of a paired node (nil = unknown)
	V1    func(ctx context.Context, nodeID string) V1Policy          // nil = V1Refuse
	Clock clock.Clock                                                // the replay set's time (nil = the wall clock)
	// LegacyV1 makes the node verify like one built before R1: v2 signatures are refused. A test seam for the
	// mixed-version e2e tests (core.Config.MeshLegacyV1).
	LegacyV1 bool
}

// SetPeers installs what verifying signed calls needs: this node's id, the pinned keys, the v1 policy and the clock.
func (a *Authenticator) SetPeers(p Peers) {
	a.peers = p
	a.replay = newReplaySet(clock.Or(p.Clock), replayWindow, replayMaxPerPeer)
}

// SignHeader builds the Authorization value of a signed call, signature v1 (towards a peer that predates R1).
func SignHeader(id *seal.Identity, nodeID, method, pathQuery string, body []byte, nowMS int64) string {
	sig := id.Sign(seal.CallMsg(method, pathQuery, body, nowMS))
	return sigScheme + "node=" + nodeID + ", ts=" + strconv.FormatInt(nowMS, 10) + ", sig=" + base64.RawURLEncoding.EncodeToString(sig)
}

// SignHeaderV2 builds the Authorization value of a signed call, signature v2, with a fresh nonce. For a streamed body
// pass nil and set BodyHeader to BodyStream.
func SignHeaderV2(id *seal.Identity, from, to, method, pathQuery string, body []byte, nowMS int64) string {
	var b [nonceBytes]byte
	rand.Read(b[:])
	nonce := base64.RawURLEncoding.EncodeToString(b[:])
	sig := id.Sign(seal.CallMsgV2(from, to, method, pathQuery, body, nowMS, nonce))
	return sigScheme + "v=2, from=" + from + ", to=" + to + ", ts=" + strconv.FormatInt(nowMS, 10) + ", nonce=" + nonce +
		", sig=" + base64.RawURLEncoding.EncodeToString(sig)
}

// sigError is a refused signed call; code is the error code of the 401 (or 429) answer.
type sigError struct {
	status int
	code   string
	msg    string
}

func (e *sigError) Error() string { return e.msg }

func refused(code, msg string) *sigError { return &sigError{http.StatusUnauthorized, code, msg} }

var errMalformed = refused("unauthorized", "malformed signature")

// verifySigned checks a signed call (v2, or v1 where the policy allows it) and returns the signing node. It restores
// the body for the handler.
func (a *Authenticator) verifySigned(r *http.Request, nowMS int64) (string, int, *sigError) {
	from, v2, err := a.verifySignedV(r, nowMS)
	ver := 1
	if v2 {
		ver = 2
	}
	return from, ver, err
}

func (a *Authenticator) verifySignedV(r *http.Request, nowMS int64) (string, bool, *sigError) {
	h := strings.TrimPrefix(r.Header.Get("Authorization"), sigScheme)
	f := map[string]string{}
	for _, p := range strings.Split(h, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		f[k] = v
	}
	if a.peers.Key == nil {
		return "", false, errMalformed
	}
	v2 := f["v"] == "2"
	from := f["node"]
	if v2 {
		from = f["from"]
	} else if f["v"] != "" {
		return "", false, errMalformed
	}
	ts, err := strconv.ParseInt(f["ts"], 10, 64)
	if err != nil || from == "" {
		return "", false, errMalformed
	}
	if v2 && a.peers.LegacyV1 {
		return "", false, errMalformed // what a node from before R1 makes of a v2 header (it finds no node= field)
	}
	if v2 {
		if f["to"] != a.peers.Self {
			return "", false, refused("wrong_target", "the call is addressed to another node")
		}
		if n, err := base64.RawURLEncoding.DecodeString(f["nonce"]); err != nil || len(n) != nonceBytes {
			return "", false, errMalformed
		}
	}
	if d := nowMS - ts; d > maxSkewMS || d < -maxSkewMS {
		return "", false, refused("unauthorized", "clock skew too large")
	}
	sig, err := base64.RawURLEncoding.DecodeString(f["sig"])
	if err != nil {
		return "", false, errMalformed
	}
	pub := a.peers.Key(r.Context(), from)
	if len(pub) != ed25519.PublicKeySize {
		return "", false, refused("unauthorized", "unknown node")
	}
	if !v2 && !a.peers.LegacyV1 {
		pol := V1Refuse
		if a.peers.V1 != nil {
			pol = a.peers.V1(r.Context(), from)
		}
		if pol == V1Refuse || (pol == V1InfoOnly && !(r.Method == http.MethodGet && r.URL.Path == infoPath)) {
			return "", false, refused("v1_refused", "signature v1 refused: sign v2")
		}
	}
	stream := v2 && r.Header.Get(BodyHeader) == BodyStream
	if stream && r.Header.Get("Upgrade") == "" {
		return "", false, refused("unauthorized", "a streamed body is only accepted on an upgrade request")
	}
	var body []byte
	if r.Body != nil && !stream {
		if body, err = io.ReadAll(io.LimitReader(r.Body, maxSignedBody+1)); err != nil || len(body) > maxSignedBody {
			return "", false, refused("unauthorized", "body too large")
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	var msg []byte
	if v2 {
		msg = seal.CallMsgV2(from, f["to"], r.Method, r.URL.RequestURI(), body, ts, f["nonce"])
	} else {
		msg = seal.CallMsg(r.Method, r.URL.RequestURI(), body, ts)
	}
	if !ed25519.Verify(pub, msg, sig) {
		return "", false, refused("unauthorized", "bad signature")
	}
	if v2 {
		if err := a.replay.check(from, f["nonce"]); err != nil {
			return "", false, err
		}
	}
	return from, v2, nil
}

// onlyRegister: a pairing key introduces a node (register, info) but is no credential for the peer routes.
func pairingAllowed(path string) bool {
	return !strings.HasPrefix(path, meshPrefix) || path == registerPath
}

func peerAllowed(path string) bool {
	return strings.HasPrefix(path, meshPrefix) || path == infoPath
}
