package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/seal"
)

// KindPeer is a registered node that signed the request with its Ed25519 key (docs/sync.md, stage 4b).
const KindPeer Kind = "peer"

const (
	sigScheme     = "Meowstro-Sig "
	maxSkewMS     = 5 * 60 * 1000
	maxSignedBody = 8 << 20
	meshPrefix    = "/api/v1/mesh/"
	registerPath  = "/api/v1/mesh/register"
)

type peerKey struct{}

// PeerOf is the node id that signed the request ("" if it was not a signed call).
func PeerOf(ctx context.Context) string { s, _ := ctx.Value(peerKey{}).(string); return s }

// SetPeerKeys installs the lookup of pinned node keys used to verify signed calls.
func (a *Authenticator) SetPeerKeys(f func(ctx context.Context, nodeID string) ed25519.PublicKey) {
	a.peerKeys = f
}

// SignHeader builds the Authorization value of a signed call.
func SignHeader(id *seal.Identity, nodeID, method, pathQuery string, body []byte, nowMS int64) string {
	sig := id.Sign(seal.CallMsg(method, pathQuery, body, nowMS))
	return sigScheme + "node=" + nodeID + ", ts=" + strconv.FormatInt(nowMS, 10) + ", sig=" + base64.RawURLEncoding.EncodeToString(sig)
}

// verifySigned checks a signed call and returns the signing node. It restores the body for the handler.
func (a *Authenticator) verifySigned(r *http.Request, nowMS int64) (string, error) {
	h := strings.TrimPrefix(r.Header.Get("Authorization"), sigScheme)
	f := map[string]string{}
	for _, p := range strings.Split(h, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		f[k] = v
	}
	ts, err := strconv.ParseInt(f["ts"], 10, 64)
	if err != nil || f["node"] == "" || a.peerKeys == nil {
		return "", errors.New("malformed signature")
	}
	if d := nowMS - ts; d > maxSkewMS || d < -maxSkewMS {
		return "", errors.New("clock skew too large")
	}
	sig, err := base64.RawURLEncoding.DecodeString(f["sig"])
	if err != nil {
		return "", errors.New("malformed signature")
	}
	pub := a.peerKeys(r.Context(), f["node"])
	if len(pub) != ed25519.PublicKeySize {
		return "", errors.New("unknown node")
	}
	var body []byte
	if r.Body != nil {
		if body, err = io.ReadAll(io.LimitReader(r.Body, maxSignedBody+1)); err != nil || len(body) > maxSignedBody {
			return "", errors.New("body too large")
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	if !ed25519.Verify(pub, seal.CallMsg(r.Method, r.URL.RequestURI(), body, ts), sig) {
		return "", errors.New("bad signature")
	}
	return f["node"], nil
}

// onlyRegister: a pairing key introduces a node (register, info) but is no credential for the peer routes.
func pairingAllowed(path string) bool {
	return !strings.HasPrefix(path, meshPrefix) || path == registerPath
}

func peerAllowed(path string) bool {
	return strings.HasPrefix(path, meshPrefix) || path == "/api/v1/info"
}
