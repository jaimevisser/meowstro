package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// ReplicaError: the request belongs to another node (the agent runs there, or the route names that node), so this
// node does not apply it (HTTP 409, code "replica"). Offline and Reason say that a forward to the owner failed
// (docs/design/mesh-one-workspace.md §4, slice F2): reason "no_route", "timeout" (the one ambiguous case: it may have
// been applied), "key_changed" or "revoked", with Since = when the owner last answered (unix ms, 0 = never). Reason
// "unsupported" (Offline false) is an owner too old to take forwarded writes. Msg replaces the default message.
type ReplicaError struct {
	OwnerID, OwnerName string
	Offline            bool
	Reason             string
	Since              int64
	Msg                string
}

func (e *ReplicaError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("this cat is a read-only replica: it runs on %s", e.OwnerName)
}

// RequireOwner fails with a *ReplicaError when the agent (kind "agent"), or the agent a boop ("boop"), feed item
// ("feed"), work item ("work"), task ("task"), assignment ("assignment") or claimed backlog item ("backlog") belongs
// to, runs on another node (store.OwnerNode). Unknown ids pass (the caller answers 404 itself).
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
