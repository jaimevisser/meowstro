package core

import (
	"context"
	"encoding/json"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// NotifyParent pokes the Purrvisor that spawned an agent, according to the agent's notify_on setting
// (done | question | all | none; default done).
func (m *Manager) NotifyParent(ctx context.Context, a store.Agent, kind, text string) {
	if a.ParentID == "" {
		return
	}
	var s struct {
		NotifyOn string `json:"notify_on"`
	}
	json.Unmarshal(a.Settings, &s)
	if s.NotifyOn == "" {
		s.NotifyOn = "done"
	}
	if s.NotifyOn == "none" || (s.NotifyOn != "all" && s.NotifyOn != kind) {
		return
	}
	m.Poke(a.ParentID, text)
}
