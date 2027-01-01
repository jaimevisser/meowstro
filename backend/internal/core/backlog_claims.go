package core

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Lost backlog claims (docs/design/sync-node-local-state.md "What the loser sees"). Two nodes that cannot see each
// other may both claim an item; when their claim logs meet, the earliest claim wins on every node. The materialiser
// marks this node's losing claims; handleLostClaims then acts on each once: a queued or saved work item is cancelled
// without the queue hold, an active or waiting one is left running but is no longer linked, and the claimer gets one
// notification plus a purr on its feed. The winner sees nothing.

func (m *Manager) nodeName(id string) string {
	if n, err := m.DB.GetNode(m.ctx, id); err == nil && n.Name != "" {
		return n.Name
	}
	return id
}

// handleLostClaims handles every claim of this node that the log says lost (safe to call any time).
func (m *Manager) handleLostClaims(ctx context.Context) {
	ids, err := m.DB.LostClaimsToHandle(ctx)
	if err != nil {
		slog.Warn("lost backlog claims", "err", err)
		return
	}
	for _, id := range ids {
		p, ok, err := m.DB.HandleLostClaim(ctx, id)
		if err != nil {
			slog.Warn("lost backlog claim", "entry", id, "err", err)
			continue
		}
		if !ok {
			continue
		}
		m.tellLostClaim(ctx, p)
	}
}

func (m *Manager) tellLostClaim(ctx context.Context, p store.PendingLostClaim) {
	winner := p.WinnerAgentName
	switch {
	case winner == "" && p.WinnerAgentID != "":
		winner = p.WinnerAgentID
	case winner == "" && p.WinnerKind != "":
		winner = "the user's " + p.WinnerKind
	case winner == "":
		winner = "an earlier change"
	}
	node := "another node"
	if p.WinnerNodeID != "" {
		node = m.nodeName(p.WinnerNodeID)
	}
	title := p.Title
	if title == "" {
		title = p.ItemID
	}
	var fate string
	switch p.Outcome {
	case "cancelled":
		fate = fmt.Sprintf("Your item %s was cancelled (the queue is not on hold).", p.WorkItemID)
	case "unlinked":
		fate = fmt.Sprintf("Your item %s is no longer linked to the backlog item: finishing it will not complete the backlog item.", p.WorkItemID)
	default:
		fate = fmt.Sprintf("Your item %s had already ended.", p.WorkItemID)
	}
	next := "Coordinate with " + winner + "."
	if p.WinnerAgentID == "" {
		next = "Do not work on it unless the user reopens it."
	}
	text := fmt.Sprintf("Your claim of backlog item %q (%s) lost to %s (made first on %s while the nodes could not reach each other). %s %s",
		title, p.ItemID, winner, node, fate, next)
	m.Poke(p.AgentID, text)
	if _, err := m.PostFeed(ctx, FeedSpec{AgentID: p.AgentID, Kind: "purr", Title: "Backlog claim lost: " + title, Body: text}); err != nil {
		slog.Warn("lost claim purr", "err", err)
	}
	m.publishWork(ctx, p.AgentID)
	if p.ProjectID != "" {
		m.publishBacklog(ctx, p.ProjectID)
	}
}
