package core

import (
	"context"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// PrimaryNode is the node the app talks to first (a synced setting, the same on every node); "" = not set, the app
// stays on the node it connected to.
func (m *Manager) PrimaryNode(ctx context.Context) string {
	v, _ := m.DB.GetSetting(ctx, store.PrimaryNodeKey)
	return v
}

// SetPrimaryNode stores the primary node: a known node id, or "" to clear it.
func (m *Manager) SetPrimaryNode(ctx context.Context, nodeID string) error {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID != "" {
		if _, err := m.DB.GetNode(ctx, nodeID); err != nil {
			return badf("unknown node %q", nodeID)
		}
	}
	return m.DB.SetSetting(ctx, store.PrimaryNodeKey, nodeID)
}
