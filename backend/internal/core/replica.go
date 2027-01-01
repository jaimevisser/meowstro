package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// ReplicaError: the agent is owned by another node, so this node's copy is read-only (HTTP 409, code "replica").
type ReplicaError struct{ OwnerID, OwnerName string }

func (e *ReplicaError) Error() string {
	return fmt.Sprintf("this cat is a read-only replica: it runs on %s", e.OwnerName)
}

// RequireOwner fails with a *ReplicaError when the agent (kind "agent"), or the agent a boop ("boop"), feed item
// ("feed"), work item ("work") or task ("task") belongs to, runs on another node. Unknown ids pass (the caller
// answers 404 itself).
func (m *Manager) RequireOwner(ctx context.Context, kind, id string) error {
	owner, name, err := m.DB.OwnerNode(ctx, kind, id)
	if err != nil || owner == "" || owner == m.NodeID {
		return nil
	}
	return &ReplicaError{OwnerID: owner, OwnerName: name}
}

// isLocalAgent: the agent runs on this node (unknown ids are not).
func (m *Manager) isLocalAgent(ctx context.Context, agentID string) bool {
	owner, _, err := m.DB.OwnerNode(ctx, "agent", agentID)
	return err == nil && owner == m.NodeID
}

// SyncHistoryDays is the node-local setting sync.history_days: replicated transcripts older than this are skipped
// (0 = keep everything).
func (m *Manager) SyncHistoryDays(ctx context.Context) int {
	v, _ := m.DB.GetSetting(ctx, "sync.history_days")
	n, _ := strconv.Atoi(strings.TrimSpace(v))
	if n < 0 {
		n = 0
	}
	return n
}

// SetSyncHistoryDays stores it (0..36500).
func (m *Manager) SetSyncHistoryDays(ctx context.Context, days int) error {
	if days < 0 || days > 36500 {
		return badf("history_days must be between 0 and 36500")
	}
	return m.DB.SetSetting(ctx, "sync.history_days", strconv.Itoa(days))
}
