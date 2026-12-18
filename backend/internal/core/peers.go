package core

import (
	"context"
	"encoding/json"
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
		req, _ := http.NewRequestWithContext(ctx, "GET", n.URL+"/api/v1/info", nil)
		if n.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+n.AuthToken)
		}
		was := n.Status
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			if was == "online" {
				m.Bus.Publish("node.status", "", "", map[string]string{"node_id": n.ID, "status": "offline"})
			}
			continue
		}
		var info struct {
			Node store.Node `json:"node"`
		}
		ok := resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&info) == nil
		resp.Body.Close()
		if !ok {
			continue
		}
		n.Capabilities, n.LastSeenAt = info.Node.Capabilities, store.Now()
		m.DB.UpsertNode(ctx, n)
		if was != "online" {
			m.Bus.Publish("node.status", "", "", map[string]string{"node_id": n.ID, "status": "online"})
		}
		m.maybePull(n, was != "online")
	}
}
