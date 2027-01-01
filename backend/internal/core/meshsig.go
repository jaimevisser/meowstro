package core

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// MeshVersion is the mesh protocol version this node advertises in capabilities.mesh (design/mesh-one-workspace.md
// §3): 2 = it signs v2 towards peers that advertise 2 and verifies target, nonce and replay (slice R1); 3 = it also
// takes forwarded writes on POST /mesh/forward (slice F2). Each version includes the ones below.
const MeshVersion = 3

// MeshForwardVersion is the capabilities.mesh a peer needs before writes are forwarded to it (older ones have no
// POST /mesh/forward: the write is refused with 409 replica, reason "unsupported").
const MeshForwardVersion = 3

// MeshAcceptV1Key is the node-local setting mesh.accept_v1 (default on): whether signature v1 is still accepted from
// peers that do not advertise capabilities.mesh = 2. Turn it off once every node runs R1.
const MeshAcceptV1Key = "mesh.accept_v1"

// peerMeshVersion is the mesh version peer n advertised (0 = none, a node from before R1).
func peerMeshVersion(n store.Node) int {
	var c store.Capabilities
	if json.Unmarshal(n.Capabilities, &c) != nil {
		return 0
	}
	return c.Mesh
}

// MeshAcceptV1 is the mesh.accept_v1 setting (default on).
func (m *Manager) MeshAcceptV1(ctx context.Context) bool {
	v, err := m.DB.GetSetting(ctx, MeshAcceptV1Key)
	if err != nil {
		return true
	}
	switch strings.TrimSpace(v) {
	case "0", "false":
		return false
	}
	return true
}

// SetMeshAcceptV1 stores mesh.accept_v1; the next signed call sees it.
func (m *Manager) SetMeshAcceptV1(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return m.DB.SetSetting(ctx, MeshAcceptV1Key, v)
}

// V1Policy is the verifier's rule for a signature v1 from nodeID: refused when mesh.accept_v1 is off; accepted from a
// peer that does not advertise v2; from a peer that does, only on GET /info (so a peer whose view of our capabilities
// is stale can poll /info and switch to v2; every other v1 call from it could be a replay of one it sent to an old
// node).
func (m *Manager) V1Policy(ctx context.Context, nodeID string) auth.V1Policy {
	if !m.MeshAcceptV1(ctx) {
		return auth.V1Refuse
	}
	if n, err := m.DB.GetNode(ctx, nodeID); err == nil && peerMeshVersion(n) >= 2 {
		return auth.V1InfoOnly
	}
	return auth.V1Accept
}

// PeerVerifier is what the auth middleware needs to verify signed calls to this node.
func (m *Manager) PeerVerifier() auth.Peers {
	return auth.Peers{Self: m.NodeID, Key: m.PeerKeyLookup, V1: m.V1Policy, Clock: m.clk, LegacyV1: m.Cfg.MeshLegacyV1}
}

// refreshPeerCaps stores the capabilities a stored peer advertised in an /info answer read with the pairing key
// (RegisterWithPeer), so the signature version follows a peer that was upgraded or rolled back even while its signed
// calls fail. A peer that is not stored yet (the POST /nodes probe) is left alone.
func (m *Manager) refreshPeerCaps(ctx context.Context, id string, caps json.RawMessage) {
	if len(caps) == 0 {
		return
	}
	n, err := m.DB.GetNode(ctx, id)
	if err != nil || string(n.Capabilities) == string(caps) {
		return
	}
	n.Capabilities = caps
	m.DB.UpsertNode(ctx, n)
}
