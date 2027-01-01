package core

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/seal"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// IdentityDoc is a node's public identity on the wire (GET /info, POST /mesh/register).
type IdentityDoc struct {
	Ed25519     string `json:"ed25519"`
	X25519      string `json:"x25519"`
	Sig         string `json:"sig"`
	Fingerprint string `json:"fingerprint"`
}

var b64 = base64.StdEncoding

func (m *Manager) IdentityDoc() IdentityDoc {
	p := m.ident.Public(m.NodeID)
	return IdentityDoc{Ed25519: b64.EncodeToString(p.Ed), X25519: b64.EncodeToString(p.X), Sig: b64.EncodeToString(p.Sig), Fingerprint: seal.Fingerprint(p.Ed)}
}

func decodeIdentity(nodeID string, d IdentityDoc) (store.NodeKey, error) {
	ed, e1 := b64.DecodeString(d.Ed25519)
	x, e2 := b64.DecodeString(d.X25519)
	sig, e3 := b64.DecodeString(d.Sig)
	if e1 != nil || e2 != nil || e3 != nil {
		return store.NodeKey{}, fmt.Errorf("%w: malformed node key", ErrBadRequest)
	}
	if err := (seal.Public{Ed: ed, X: x, Sig: sig}).Verify(nodeID); err != nil {
		return store.NodeKey{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	return store.NodeKey{NodeID: nodeID, Ed25519: ed, X25519: x, Sig: sig}, nil
}

// PinNodeKey is trust on first use: the first key seen for a node id is pinned; a different one later is refused
// (ErrKeyChanged) until the user removes the node and pairs again. A removed node id is refused (ErrForbidden) until
// it is paired again by hand.
func (m *Manager) PinNodeKey(ctx context.Context, nodeID string, d IdentityDoc) error {
	k, err := decodeIdentity(nodeID, d)
	if err != nil {
		return err
	}
	old, err := m.DB.GetNodeKey(ctx, nodeID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if err := m.DB.PinNodeKey(ctx, k); errors.Is(err, store.ErrUnpaired) {
			return fmt.Errorf("%w: node %s was removed here; pair it again from this node to accept it", ErrForbidden, nodeID)
		} else if err != nil {
			return err
		}
		return nil
	case err != nil:
		return err
	case bytes.Equal(old.Ed25519, k.Ed25519) && bytes.Equal(old.X25519, k.X25519):
		return nil
	}
	m.setKeyBad(nodeID, true)
	return fmt.Errorf("%w: node %s presents a different key than the one pinned; remove the node and pair again if you changed it on purpose", ErrKeyChanged, nodeID)
}

func (m *Manager) setKeyBad(id string, bad bool) {
	m.kmu.Lock()
	defer m.kmu.Unlock()
	if bad {
		m.keyBad[id] = true
	} else {
		delete(m.keyBad, id)
	}
}

func (m *Manager) KeyChanged(id string) bool {
	m.kmu.Lock()
	defer m.kmu.Unlock()
	return m.keyBad[id]
}

// PeerKeyLookup is the verifier hook of the auth middleware: pinned Ed25519 keys of paired nodes.
func (m *Manager) PeerKeyLookup(ctx context.Context, nodeID string) ed25519.PublicKey {
	if m.KeyChanged(nodeID) {
		return nil
	}
	k, err := m.DB.GetNodeKey(ctx, nodeID)
	if err != nil {
		return nil
	}
	return k.Ed25519
}

// NodeFingerprint is the fingerprint of the key pinned for nodeID ("" = none).
func (m *Manager) NodeFingerprint(ctx context.Context, nodeID string) string {
	if k, err := m.DB.GetNodeKey(ctx, nodeID); err == nil {
		return seal.Fingerprint(k.Ed25519)
	}
	return ""
}

// signCall authenticates an outgoing request to peer n: signed with the node key once the peer pinned us (v2 when the
// peer advertises capabilities.mesh >= 2, else v1), else with the pairing key (only good for /info and /mesh/register).
func (m *Manager) signCall(ctx context.Context, req *http.Request, n store.Node, body []byte) error {
	if m.KeyChanged(n.ID) {
		return fmt.Errorf("%w: peer %s", ErrKeyChanged, n.Name)
	}
	if k, err := m.DB.GetNodeKey(ctx, n.ID); err == nil && k.RegSent {
		if !m.Cfg.MeshLegacyV1 && peerMeshVersion(n) >= 2 {
			if req.Header.Get(auth.BodyHeader) == auth.BodyStream {
				body = nil // a streamed body is signed as an empty one
			}
			req.Header.Set("Authorization", auth.SignHeaderV2(m.ident, m.NodeID, n.ID, req.Method, req.URL.RequestURI(), body, store.Now()))
			return nil
		}
		req.Header.Set("Authorization", auth.SignHeader(m.ident, m.NodeID, req.Method, req.URL.RequestURI(), body, store.Now()))
		return nil
	}
	if n.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+n.AuthToken)
	}
	return nil
}

// RegisterWithPeer pins the peer's key (from its /info) and gives it ours (POST /mesh/register); both use the pairing
// key. A peer that predates node keys has no identity and is left alone. n need not be stored yet (POST /nodes calls
// it before AddNode), so both calls go through the mesh's pairing entry point, by n's URL.
func (m *Manager) RegisterWithPeer(ctx context.Context, n store.Node) error {
	req, err := http.NewRequestWithContext(ctx, "GET", "/api/v1/info", nil)
	if err != nil {
		return err
	}
	if n.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+n.AuthToken)
	}
	resp, err := m.Mesh.DoPairing(ctx, n.URL, req)
	if err != nil {
		return err
	}
	var info struct {
		Node     store.Node   `json:"node"`
		Identity *IdentityDoc `json:"identity"`
	}
	err = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if resp.StatusCode != 200 || err != nil {
		return fmt.Errorf("peer info: %s", resp.Status)
	}
	if info.Identity == nil {
		return nil
	}
	if info.Node.ID != n.ID {
		return fmt.Errorf("%w: peer answered as another node", ErrBadRequest)
	}
	m.refreshPeerCaps(ctx, n.ID, info.Node.Capabilities)
	if err := m.PinNodeKey(ctx, n.ID, *info.Identity); err != nil {
		return err
	}
	if k, err := m.DB.GetNodeKey(ctx, n.ID); err == nil && k.RegSent {
		return nil
	}
	body, _ := json.Marshal(m.registration())
	req, err = http.NewRequestWithContext(ctx, "POST", "/api/v1/mesh/register", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if n.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+n.AuthToken)
	}
	resp, err = m.Mesh.DoPairing(ctx, n.URL, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		m.setKeyBad(n.ID, true) // the peer pinned another key for this node id: do not talk to it, the user must look
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%w: %s", ErrKeyChanged, strings.TrimSpace(string(msg)))
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("register: %s", resp.Status)
	}
	if err := m.DB.SetNodeKeyRegSent(ctx, n.ID); err != nil {
		return err
	}
	m.setAnnounced(n.ID, true)
	return nil
}

// Registration is the body of POST /mesh/register: who the calling node is, its key, and where the peer can reach it.
type Registration struct {
	NodeID   string       `json:"node_id"`
	Name     string       `json:"name,omitempty"`
	Identity *IdentityDoc `json:"identity"`
	// URL is the caller's base URL when it listens on a specific non-loopback address; else Port is its listen port
	// and the receiver pairs it with the address the call came from.
	URL          string          `json:"url,omitempty"`
	Port         int             `json:"port,omitempty"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
}

// registration is this node's POST /mesh/register body.
func (m *Manager) registration() Registration {
	id := m.IdentityDoc()
	caps, _ := json.Marshal(m.CapsNow())
	r := Registration{NodeID: m.NodeID, Name: m.Cfg.NodeName, Identity: &id, Capabilities: caps}
	r.URL, r.Port = advertisedAddr(m.Cfg.ListenAddr)
	return r
}

// advertisedAddr splits a listen address into what a peer can use: the full URL for a specific non-loopback host,
// else only the port (0.0.0.0, [::], 127.0.0.1, localhost or no host).
func advertisedAddr(listen string) (url string, port int) {
	host, p, err := net.SplitHostPort(listen)
	if err != nil {
		return "", 0
	}
	port, _ = strconv.Atoi(p)
	if port <= 0 {
		return "", 0
	}
	if host == "" || strings.EqualFold(host, "localhost") {
		return "", port
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return "", port
	}
	return "http://" + net.JoinHostPort(host, p), port
}

// AcceptRegistration pins the key of a node that introduced itself (with the pairing key, or signed when it re-announces
// itself) and makes it a peer here: a node row with the URL it can be reached at, so this node polls and pulls it too
// and pairing one side pairs both. The caller pinned our key before registering (RegisterWithPeer), so this node signs
// its calls to it. A removed node id is refused (ErrForbidden) before anything is written, and the row insert checks
// node_unpaired in the same statement. url is where the caller can be reached ("" = unknown: the row is created without
// one and gets it from a later registration); a row that already has a URL (paired by hand) keeps it.
func (m *Manager) AcceptRegistration(ctx context.Context, in Registration, url string) error {
	if in.NodeID == "" || in.NodeID == m.NodeID {
		return fmt.Errorf("%w: bad node id", ErrBadRequest)
	}
	if in.Identity == nil {
		return fmt.Errorf("%w: identity required", ErrBadRequest)
	}
	if err := m.PinNodeKey(ctx, in.NodeID, *in.Identity); err != nil {
		return err
	}
	if err := m.DB.SetNodeKeyRegSent(ctx, in.NodeID); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = in.NodeID
	}
	created, err := m.DB.AdoptNode(ctx, store.Node{ID: in.NodeID, Name: name, URL: url, Capabilities: in.Capabilities})
	if err != nil {
		return err
	}
	if created {
		if n, err := m.DB.GetNode(ctx, in.NodeID); err == nil {
			m.DecorateNode(ctx, &n)
			m.Bus.Publish("node.status", "", "", n)
		}
	}
	return nil
}

func (m *Manager) setAnnounced(id string, v bool) {
	m.kmu.Lock()
	defer m.kmu.Unlock()
	if v {
		m.announced[id] = true
	} else {
		delete(m.announced, id)
	}
}

func (m *Manager) isAnnounced(id string) bool {
	m.kmu.Lock()
	defer m.kmu.Unlock()
	return m.announced[id]
}

// announce re-registers this node with peer n over a signed call. It runs once per peer and process (pollPeers), so a
// peer that pinned our key before it created node rows for registering nodes (a one-sided pair) adds us now. A peer
// that removed us answers 403; that is final there, so we stop asking too.
func (m *Manager) announce(ctx context.Context, n store.Node) {
	body, _ := json.Marshal(m.registration())
	resp, err := m.peerReq(ctx, n.ID, "POST", "/mesh/register", body)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusForbidden:
		m.setAnnounced(n.ID, true)
	case http.StatusConflict:
		m.setKeyBad(n.ID, true)
	}
}

// DecorateNode fills in the key fields of a peer node for the UI.
func (m *Manager) DecorateNode(ctx context.Context, n *store.Node) {
	if n.IsSelf {
		n.Fingerprint = m.IdentityDoc().Fingerprint
		return
	}
	n.Fingerprint, n.KeyChanged = m.NodeFingerprint(ctx, n.ID), m.KeyChanged(n.ID)
}
