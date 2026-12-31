package core

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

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

// AgentModelView is what an agent actually runs on, for whoami.
type AgentModelView struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`        // effective model, incl. the 1M-context variant; "" = the provider CLI's own default
	Effort      string `json:"effort"`       // "" = provider default
	ContextSize string `json:"context_size"` // "" = standard
	Source      string `json:"model_source"` // "setting" (set on this agent) | "node default" (Settings → Models) | "provider default"
}

// AgentModel resolves an agent's model settings the way a turn does: its own settings win over the node's defaults
// for its kind, which win over whatever the provider CLI picks.
func (m *Manager) AgentModel(ctx context.Context, a store.Agent) AgentModelView {
	v := AgentModelView{}
	if acc, err := m.DB.GetAccount(ctx, a.AccountID); err == nil {
		v.Provider = acc.Provider
	}
	ea := m.withDefaults(ctx, a, v.Provider)
	v.Model, v.Effort, v.ContextSize = effectiveModel(ea), agentSetting(ea, "effort"), agentSetting(ea, "context_size")
	switch {
	case agentSetting(a, "model") != "":
		v.Source = "setting"
	case agentSetting(ea, "model") != "":
		v.Source = "node default"
	default:
		v.Source = "provider default"
	}
	return v
}

// ValidateModelChoice checks a model / effort / context size against what the provider offers, so a Purrvisor
// cannot start a kitten on a value the provider's CLI would reject.
func (m *Manager) ValidateModelChoice(provider, model, effort, contextSize string) error {
	var info *ProviderInfo
	for _, p := range m.Providers() {
		if p.ID == provider {
			p := p
			info = &p
		}
	}
	if info == nil {
		return badf("unknown provider %q", provider)
	}
	check := func(what, val string, opts []ModelInfo, skipIfUnknown bool) error {
		if val == "" {
			return nil
		}
		var ids []string
		for _, o := range opts {
			if o.ID == val {
				return nil
			}
			if o.ID != "" {
				ids = append(ids, o.ID)
			}
		}
		if len(ids) == 0 {
			if skipIfUnknown {
				return nil // e.g. Copilot's model list could not be fetched
			}
			return badf("%s is not supported by %s", what, info.Name)
		}
		return badf("%s %q is not available on %s; choose one of: %s", what, val, info.Name, strings.Join(ids, ", "))
	}
	if err := check("model", model, info.Models, true); err != nil {
		return err
	}
	if err := check("effort", effort, info.Efforts, false); err != nil {
		return err
	}
	return check("context_size", contextSize, info.Contexts, false)
}

// kittenModelHard marks work that deserves the stronger model: design, concurrency, flaky tests.
var kittenModelHard = regexp.MustCompile(`(?i)\b(design|architect\w*|concurren\w*|race|races|deadlock\w*|flak(?:e|y|iness))\b`)

// DefaultKittenModel picks the model of a kitten spawned without one: a code kitten gets Sonnet, unless its task or
// assignment text marks it design/concurrency/flaky, then Opus. Returns "" (provider default) with the reason when
// the work is not code or the provider offers no such model. The reason is for the spawn result.
func (m *Manager) DefaultKittenModel(provider, kind string, texts ...string) (model, reason string) {
	if kind != "code" {
		return "", "provider default (not a code assignment)"
	}
	var has = map[string]bool{}
	for _, p := range m.Providers() {
		if p.ID == provider {
			for _, o := range p.Models {
				has[o.ID] = true
			}
		}
	}
	if !has["sonnet"] || !has["opus"] {
		return "", "provider default (provider has no sonnet/opus choice)"
	}
	if w := kittenModelHard.FindString(strings.Join(texts, "\n")); w != "" {
		return "opus", "opus: code kitten, but the task mentions \"" + strings.ToLower(w) + "\" (design/concurrency/flaky work)"
	}
	return "sonnet", "sonnet: bounded code work (default for code kittens; pass model to override, or mention design/concurrency/flaky for opus)"
}
