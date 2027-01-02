package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/mesh"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Forwarding of writes to the node that owns them (mesh slice F2, docs/design/mesh-one-workspace.md §4). The HTTP
// side (the envelope, matching the route, replaying answers) is in internal/api; this is the peer call and the
// node-local bookkeeping behind it.

// ForwardPath is the owner's route that takes forwarded writes.
const ForwardPath = "/api/v1/mesh/forward"

// Forwarded answers are kept for replays while they are small and recent; the row stays as the audit trail.
const (
	ForwardMaxStored     = 64 << 10
	ForwardKeepResponse  = 24 * time.Hour
	forwardKeepRow       = 30 * 24 * time.Hour
	forwardNudgeDeadline = 3 * time.Second
)

// ForwardCall sends a forward envelope (the JSON body of POST /mesh/forward, idempotency key key) to owner and
// returns its answer; the caller closes the body. When the owner cannot take it, the error is a *ReplicaError:
// Offline with a reason (no_route, timeout, key_changed, revoked) and Since (when the owner last answered), or reason
// "unsupported" for an owner whose version has no forwarding. Nothing is queued: the user's write happens now or is
// refused.
func (m *Manager) ForwardCall(ctx context.Context, owner, key string, envelope []byte) (*http.Response, error) {
	n, err := m.DB.GetNode(ctx, owner)
	if err != nil {
		return nil, &ReplicaError{OwnerID: owner, Offline: true, Reason: "no_route", Msg: fmt.Sprintf("the owner node %s is not paired with this node: nothing was sent", owner)}
	}
	offline := func(reason, msg string) *ReplicaError {
		return &ReplicaError{OwnerID: n.ID, OwnerName: n.Name, Offline: true, Reason: reason, Since: n.LastSeenAt, Msg: fmt.Sprintf(msg, n.Name)}
	}
	if m.KeyChanged(n.ID) {
		return nil, offline("key_changed", "%s's key changed: calls to it are refused until you re-pair it; nothing was sent")
	}
	if k, err := m.DB.GetNodeKey(ctx, n.ID); err != nil || !k.RegSent {
		// no pinned key, or the peer has not pinned ours: it could only be called with the pairing key, which
		// never opens /mesh/* (and a forward is only ever signed)
		return nil, offline("revoked", "%s is not paired with this node's key: nothing was sent")
	}
	if n.URL == "" {
		return nil, offline("no_route", "%s is unreachable (no address): nothing was sent")
	}
	if m.Cfg.MeshLegacyV1 || peerMeshVersion(n) < MeshForwardVersion {
		return nil, &ReplicaError{OwnerID: n.ID, OwnerName: n.Name, Reason: "unsupported",
			Msg: fmt.Sprintf("this cat runs on %s, whose version does not take forwarded writes yet: update it, or make the change there", n.Name)}
	}
	ctx, cancel := context.WithTimeout(ctx, peerCallTimeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ForwardPath, bytes.NewReader(envelope))
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key) // also lets mesh.Client retry it on another route after it was written
	resp, err := m.Mesh.Do(ctx, n.ID, req)
	if err != nil {
		cancel()
		switch {
		case errors.Is(err, ErrKeyChanged):
			return nil, offline("key_changed", "%s's key changed: calls to it are refused until you re-pair it; nothing was sent")
		case errors.Is(err, mesh.ErrAfterWrite) || errors.Is(err, context.DeadlineExceeded):
			return nil, offline("timeout", "%s did not answer in time: the change may have been applied; Retry (with the same Idempotency-Key) is safe")
		}
		return nil, offline("no_route", "%s is unreachable: nothing was sent")
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		cancel()
		// the signature layer refused us (the owner removed this node, or no longer has our key): nothing ran
		return nil, offline("revoked", "%s refused this node's signature (unpaired or revoked there): nothing was applied")
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

// SyncPeerNow runs one sync round with a peer and returns when a round that started after the call has finished (or
// ctx ends): the entry node's pull after a not_owner answer.
func (m *Manager) SyncPeerNow(ctx context.Context, nodeID string) {
	n, err := m.DB.GetNode(ctx, nodeID)
	if err != nil || n.IsSelf || n.URL == "" {
		return
	}
	m.syncPeer(ctx, n, true)
}

// NudgePeer tells one peer in the background that this node has new ops (POST /mesh/nudge), so it pulls now: the
// owner's nudge to the entry node after a forwarded write.
func (m *Manager) NudgePeer(nodeID string) {
	if m.ctx.Err() != nil {
		return
	}
	body, _ := json.Marshal(map[string]string{"node_id": m.NodeID})
	go func() {
		ctx, cancel := context.WithTimeout(m.ctx, forwardNudgeDeadline)
		defer cancel()
		if resp, err := m.peerReq(ctx, nodeID, "POST", "/mesh/nudge", body); err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
}

// OwnerOf resolves the node (and the owning agent's epoch) of a thing of a store.OwnerNode kind. "" = unknown id.
func (m *Manager) OwnerOf(ctx context.Context, kind, id string) (nodeID, nodeName string, epoch int, err error) {
	return m.DB.OwnerOf(ctx, kind, id)
}

// BeginForward records a forwarded write as running, or returns the stored one for the same (from_node, id).
func (m *Manager) BeginForward(ctx context.Context, f store.ForwardRequest) (store.ForwardRequest, bool, error) {
	f.CreatedAt = store.Now()
	return m.DB.BeginForward(ctx, f)
}

// FinishForward stores a forwarded write's answer (the body only while it is at most ForwardMaxStored) and logs it:
// forward_request and the log are the owner's record of what other nodes did here.
func (m *Manager) FinishForward(ctx context.Context, f store.ForwardRequest, status int, contentType string, body []byte) error {
	if len(body) > ForwardMaxStored {
		body, contentType = nil, ""
	} else if body == nil {
		body = []byte{}
	}
	slog.Info("forwarded write", "from", f.FromNode, "caller", f.CallerKind, "method", f.Method, "path", f.Path, "status", status, "id", f.ID)
	return m.DB.FinishForward(ctx, f.FromNode, f.ID, status, contentType, body)
}

// AbandonForward drops the running row of a forward that was not applied (the owner answered not_owner), so the
// same key can be used again once ownership is settled.
func (m *Manager) AbandonForward(ctx context.Context, fromNode, id string) error {
	return m.DB.DropRunningForward(ctx, fromNode, id)
}

// pruneForwards drops stored answers after 24 h and rows after 30 days.
func (m *Manager) pruneForwards() {
	now := store.Now()
	if err := m.DB.PruneForwards(m.ctx, now-ForwardKeepResponse.Milliseconds(), now-forwardKeepRow.Milliseconds()); err != nil {
		slog.Warn("prune forward_request", "err", err)
	}
}
