package core

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Toys are the Meowstro MCP tools an agent may use. The Toybox settings choose which are on by default per
// agent kind; an agent can override with its own settings.disabled_toys list.

const toyDefaultsKey = "toy_defaults"

// LockedToys can never be turned off: without them an agent cannot report, ask or be identified.
var LockedToys = map[string]bool{"whoami": true, "set_status": true, "report_done": true, "ask_user": true, "approve": true}

// ToyDefaults returns the disabled toys per kind ("agent", "purrvisor").
func (m *Manager) ToyDefaults(ctx context.Context) map[string][]string {
	out := map[string][]string{"agent": {}, "purrvisor": {}}
	if raw, err := m.DB.GetSetting(ctx, toyDefaultsKey); err == nil {
		var in map[string][]string
		if json.Unmarshal([]byte(raw), &in) == nil {
			for k, v := range in {
				if v != nil {
					out[k] = v
				}
			}
		}
	}
	return out
}

// SetToyDefaults stores the disabled toys for one kind.
func (m *Manager) SetToyDefaults(ctx context.Context, kind string, disabled []string) error {
	if kind != "agent" && kind != "purrvisor" {
		return badf("kind must be agent or purrvisor")
	}
	all := m.ToyDefaults(ctx)
	all[kind] = cleanToys(disabled)
	b, _ := json.Marshal(all)
	return m.DB.SetSetting(ctx, toyDefaultsKey, string(b))
}

func cleanToys(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, n := range in {
		if n != "" && !LockedToys[n] && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// DisabledToys is the set of toys turned off for an agent: its own list when it has one, else the default for its kind.
func (m *Manager) DisabledToys(ctx context.Context, a store.Agent) map[string]bool {
	var s struct {
		Disabled *[]string `json:"disabled_toys"`
	}
	list := []string{}
	if json.Unmarshal(a.Settings, &s) == nil && s.Disabled != nil {
		list = *s.Disabled
	} else {
		list = m.ToyDefaults(ctx)[a.Kind]
	}
	out := map[string]bool{}
	for _, n := range cleanToys(list) {
		out[n] = true
	}
	return out
}
