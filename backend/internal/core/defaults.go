package core

import (
	"context"
	"encoding/json"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// AgentDefaults are the model settings new and unconfigured agents of a provider and kind start with.
type AgentDefaults struct {
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	ContextSize string `json:"context_size,omitempty"`
}

// ProviderDefaults maps kind ("agent" | "purrvisor") to its defaults.
type ProviderDefaults map[string]AgentDefaults

const defaultsKey = "agent_defaults"

func (m *Manager) allDefaults(ctx context.Context) map[string]ProviderDefaults {
	out := map[string]ProviderDefaults{}
	if raw, err := m.DB.GetSetting(ctx, defaultsKey); err == nil {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// DefaultsFor returns the defaults of a provider (never nil maps for the two kinds).
func (m *Manager) DefaultsFor(ctx context.Context, provider string) ProviderDefaults {
	d := m.allDefaults(ctx)[provider]
	if d == nil {
		d = ProviderDefaults{}
	}
	for _, k := range []string{"agent", "purrvisor"} {
		if _, ok := d[k]; !ok {
			d[k] = AgentDefaults{}
		}
	}
	return d
}

// SetDefaults stores the defaults for one provider and kind.
func (m *Manager) SetDefaults(ctx context.Context, provider, kind string, d AgentDefaults) error {
	if kind != "agent" && kind != "purrvisor" {
		return badf("kind must be agent or purrvisor")
	}
	known := false
	for _, p := range m.Providers() {
		known = known || p.ID == provider
	}
	if !known {
		return badf("unknown provider %q", provider)
	}
	all := m.allDefaults(ctx)
	if all[provider] == nil {
		all[provider] = ProviderDefaults{}
	}
	all[provider][kind] = d
	b, _ := json.Marshal(all)
	return m.DB.SetSetting(ctx, defaultsKey, string(b))
}

// withDefaults returns the agent with unset model/effort/context_size filled from its provider's defaults.
func (m *Manager) withDefaults(ctx context.Context, a store.Agent, provider string) store.Agent {
	d := m.DefaultsFor(ctx, provider)[a.Kind]
	set := map[string]any{}
	_ = json.Unmarshal(a.Settings, &set)
	fill := func(k, v string) {
		if cur, _ := set[k].(string); cur == "" && v != "" {
			set[k] = v
		}
	}
	fill("model", d.Model)
	fill("effort", d.Effort)
	fill("context_size", d.ContextSize)
	a.Settings, _ = json.Marshal(set)
	return a
}
