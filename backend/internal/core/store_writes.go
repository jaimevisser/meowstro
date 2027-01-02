package core

import (
	"context"
	"encoding/json"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Store writes that api and mcp used to make on m.DB directly (TestAPIAndMCPDoNotWriteTheStore): each is a thin
// pass-through, so the write has one home in core. Callers keep publishing their own events.

// CreateCanvasItem, UpdateCanvasItem, DeleteCanvasItem, CreateCanvasEdge and DeleteCanvasEdge write the canvas.
func (m *Manager) CreateCanvasItem(ctx context.Context, it store.CanvasItem) (store.CanvasItem, error) {
	return m.DB.CreateCanvasItem(ctx, it)
}

func (m *Manager) UpdateCanvasItem(ctx context.Context, id string, x, y, w, h *float64, z *int, data json.RawMessage) error {
	return m.DB.UpdateCanvasItem(ctx, id, x, y, w, h, z, data)
}

func (m *Manager) DeleteCanvasItem(ctx context.Context, id string) error {
	return m.DB.DeleteCanvasItem(ctx, id)
}

func (m *Manager) CreateCanvasEdge(ctx context.Context, e store.CanvasEdge) (store.CanvasEdge, error) {
	return m.DB.CreateCanvasEdge(ctx, e)
}

func (m *Manager) DeleteCanvasEdge(ctx context.Context, id string) error {
	return m.DB.DeleteCanvasEdge(ctx, id)
}

// SetAgentStatus sets a cat's status and status text and publishes the patch (setStatus).
func (m *Manager) SetAgentStatus(a store.Agent, status, text string) { m.setStatus(a, status, text) }

// SetAgentStatusText changes only the status line text.
func (m *Manager) SetAgentStatusText(ctx context.Context, id, text string) error {
	return m.DB.SetAgentStatusText(ctx, id, text)
}

// PutAttachment stores an attachment blob and returns its id.
func (m *Manager) PutAttachment(ctx context.Context, mime string, data []byte) (string, error) {
	return m.DB.PutAttachment(ctx, mime, data)
}

// UpdateAgent applies a partial edit of a cat (name, context, avatar seed, settings).
func (m *Manager) UpdateAgent(ctx context.Context, id string, name, context, seed *string, settings json.RawMessage) error {
	return m.DB.UpdateAgent(ctx, id, name, context, seed, settings)
}

// AddNode stores or refreshes a paired node row.
func (m *Manager) AddNode(ctx context.Context, n store.Node) error { return m.DB.UpsertNode(ctx, n) }

// ReacceptNode lifts the removal of a node id (DELETE /nodes/{id}) so its key can be pinned again. Only pairing by
// hand (POST /nodes) calls it; no background path does.
func (m *Manager) ReacceptNode(ctx context.Context, id string) error {
	return m.DB.ClearNodeUnpaired(ctx, id)
}

// RenameNode renames a node; the own node's name also goes to the node_name setting.
func (m *Manager) RenameNode(ctx context.Context, id, name string) error {
	if err := m.DB.RenameNode(ctx, id, name); err != nil {
		return err
	}
	if id == m.NodeID {
		return m.DB.SetSetting(ctx, "node_name", name)
	}
	return nil
}

// DeleteNode removes a node row (its secrets are revoked by the caller).
func (m *Manager) DeleteNode(ctx context.Context, id string) error { return m.DB.DeleteNode(ctx, id) }

// UpdateAccount edits an account's label and command and, when given, its settings.
func (m *Manager) UpdateAccount(ctx context.Context, id string, label, command *string, settings json.RawMessage) error {
	if err := m.DB.UpdateAccount(ctx, id, label, command); err != nil {
		return err
	}
	if len(settings) > 0 {
		prev, _ := m.DB.GetAccount(ctx, id)
		if err := m.DB.SetAccountSettings(ctx, id, settings); err != nil {
			return err
		}
		var in map[string]json.RawMessage
		_ = json.Unmarshal(settings, &in)
		if _, set := in["meter_node_id"]; !set && prev.MeterNodeID != "" {
			return m.DB.SetAccountMeterNode(ctx, id, prev.MeterNodeID) // settings edits never drop the meter node
		}
	}
	return nil
}

// SetAccountNodeStatus records this node's home and login status for an account.
func (m *Manager) SetAccountNodeStatus(ctx context.Context, id, home, status string) error {
	return m.DB.SetAccountNode(ctx, id, m.NodeID, home, status)
}

// UpdateProject edits a project and, when setCred, its git credential.
func (m *Manager) UpdateProject(ctx context.Context, id string, name, branch, context *string, settings json.RawMessage, setCred bool, credID string) error {
	if err := m.DB.UpdateProject(ctx, id, name, branch, context, settings); err != nil {
		return err
	}
	if setCred {
		return m.DB.SetProjectGitCredential(ctx, id, credID)
	}
	return nil
}
