package core

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"net/http"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// pollPeers refreshes last_seen and capabilities of connected peer nodes.
func (m *Manager) pollPeers() {
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
	defer cancel()
	ns, err := m.DB.ListNodes(ctx)
	if err != nil {
		return
	}
	for _, n := range ns {
		if n.IsSelf || n.URL == "" {
			continue
		}
		was := n.Status
		if k, err := m.DB.GetNodeKey(ctx, n.ID); err != nil || !k.RegSent {
			if err := m.RegisterWithPeer(ctx, n); err != nil {
				slog.Warn("node keys", "peer", n.Name, "err", err)
			}
		}
		resp, err := m.peerReq(ctx, n.ID, "GET", "/info", nil)
		if err == nil && resp.StatusCode == http.StatusUnauthorized {
			resp.Body.Close()
			m.DB.ClearNodeKeyRegSent(ctx, n.ID) // the peer forgot us (reinstalled?): introduce ourselves again
			m.setAnnounced(n.ID, false)
			err = errUnauthorizedPeer
		}
		if err != nil {
			if was == "online" {
				m.Bus.Publish("node.status", "", "", events.NodeStatus{NodeID: n.ID, Status: "offline"})
			}
			continue
		}
		var info struct {
			Node     store.Node   `json:"node"`
			Identity *IdentityDoc `json:"identity"`
		}
		ok := resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&info) == nil
		resp.Body.Close()
		if !ok {
			continue
		}
		if info.Identity != nil {
			if err := m.PinNodeKey(ctx, n.ID, *info.Identity); err != nil {
				slog.Warn("node keys", "peer", n.Name, "err", err)
				continue
			}
		}
		// update only: n was listed before the calls above, and a DELETE /nodes/{id} meanwhile is final
		if found, err := m.DB.TouchNode(ctx, n.ID, info.Node.Capabilities, store.Now()); err != nil || !found {
			continue
		}
		if was != "online" {
			m.Bus.Publish("node.status", "", "", events.NodeStatus{NodeID: n.ID, Status: "online"})
		}
		if !m.isAnnounced(n.ID) {
			m.announce(ctx, n) // heals a pair made before registration created the node row on the peer
		}
		m.maybePull(n, was != "online")
	}
}

var errUnauthorizedPeer = errors.New("peer rejected our credentials")

// PollPeersForTest runs one peer poll (the scheduler runs it every 30 s).
func (m *Manager) PollPeersForTest() { m.pollPeers() }

// ForgetAnnouncementsForTest makes the next poll re-register with every peer, as after a restart.
func (m *Manager) ForgetAnnouncementsForTest() {
	m.kmu.Lock()
	defer m.kmu.Unlock()
	m.announced = map[string]bool{}
}
