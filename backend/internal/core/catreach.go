package core

import (
	"context"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Cat messaging limits, in one place.
const (
	CatRateLimit  = 10    // cat messages per sender per rolling CatRateWindow, across all recipients
	CatRateWindow = 60000 // ms
	CatLoopLimit  = 12    // messages between two peers since the last outside input before the pair is paused
	CatLoopAnswer = "Let them continue"
	CatLoopKeep   = "Keep paused"
)

// Reasons canMessage gives for a refusal.
const (
	ReachSelf  = "self"
	ReachEnded = "ended"
	ReachOut   = "out of reach"
)

// canMessage applies the reach rules: may `from` send a cat message to `to`? parentLive tells whether the shared
// parent of two siblings is a live Purrvisor. The reason is "" when allowed.
//   - self or an ended recipient: never
//   - parent <-> child, and siblings under a live parent: always
//   - Purrvisor -> any Purrvisor: always; Purrvisor -> a kitten on a project it can access: yes
//   - everything else (a kitten to a non-sibling kitten or another Purrvisor): only when they share a project
func canMessage(from, to store.Agent, parentLive bool) (bool, string) {
	if from.ID == to.ID {
		return false, ReachSelf
	}
	if to.EndedAt != 0 {
		return false, ReachEnded
	}
	if to.ParentID == from.ID || from.ParentID == to.ID {
		return true, ""
	}
	if from.ParentID != "" && from.ParentID == to.ParentID && parentLive {
		return true, ""
	}
	if from.Kind == "purrvisor" && to.Kind == "purrvisor" {
		return true, ""
	}
	if sharesProject(from, to) {
		return true, ""
	}
	return false, ReachOut
}

func agentProjects(a store.Agent) map[string]bool {
	out := map[string]bool{}
	if a.ProjectID != "" {
		out[a.ProjectID] = true
	}
	for _, p := range a.ProjectIDs {
		out[p] = true
	}
	return out
}

func sharesProject(a, b store.Agent) bool {
	pa := agentProjects(a)
	for p := range agentProjects(b) {
		if pa[p] {
			return true
		}
	}
	return false
}

// CanMessage is canMessage with the sibling parent looked up. It returns the reason when refused.
func (m *Manager) CanMessage(ctx context.Context, from, to store.Agent) (bool, string) {
	live := false
	if from.ParentID != "" && from.ParentID == to.ParentID {
		p, err := m.DB.GetAgent(ctx, from.ParentID)
		live = err == nil && p.EndedAt == 0 && p.Kind == "purrvisor"
	}
	return canMessage(from, to, live)
}

// IsHierarchy reports whether one of the two is the other's parent.
func IsHierarchy(a, b store.Agent) bool { return a.ParentID == b.ID || b.ParentID == a.ID }

// Relation is how `other` relates to `me`: parent | child | sibling | same_project | other.
func Relation(me, other store.Agent) string {
	switch {
	case me.ParentID != "" && me.ParentID == other.ID:
		return "parent"
	case other.ParentID == me.ID:
		return "child"
	case me.ParentID != "" && me.ParentID == other.ParentID:
		return "sibling"
	case sharesProject(me, other):
		return "same_project"
	}
	return "other"
}
