package mcp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const spawnSchema = `{"type":"object","properties":{` +
	`"project":{"type":"string"},"task":{"type":"string"},"name":{"type":"string"},"account":{"type":"string"},"node":{"type":"string"},"branch":{"type":"string"},` +
	`"enabled_toys":{"type":"array","items":{"type":"string"},"description":"tools the kitten gets, from list_toys; [] = only the always-on essentials"},` +
	`"mcp_servers":{"type":"array","items":{"type":"string"},"description":"names of the user's MCP servers (e.g. playwright) the kitten gets; unknown names are refused"},` +
	`"model":{"type":"string"},"effort":{"type":"string"},"context_size":{"type":"string"},` +
	`"notify_on":{"type":"string","enum":["done","question","all","none"]}},` +
	`"required":["project","task","enabled_toys"]}`

// kittenToys are the toys a Purrvisor may hand to a kitten: everything a kitten can use except what the user
// switched off for kittens in the Toybox, so a Purrvisor can never grant past the user's own policy.
func kittenToys(ctx context.Context, m *core.Manager) []Toy {
	off := map[string]bool{}
	for _, n := range m.ToyDefaults(ctx)["agent"] {
		off[n] = true
	}
	var out []Toy
	for _, t := range toyCatalog() {
		if !t.PurrvisorOnly && !t.Locked && !off[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

func lockedToyNames() []string {
	var out []string
	for n := range core.LockedToys {
		if n != "approve" { // internal
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func toolListToys(ctx context.Context, c *Call) (any, error) {
	type row struct {
		Name        string `json:"name"`
		Group       string `json:"group"`
		Description string `json:"description"`
		Providers   string `json:"providers,omitempty"`
	}
	var rows []row
	for _, t := range kittenToys(ctx, c.M) {
		rows = append(rows, row{t.Name, t.Group, t.Description, t.Providers})
	}
	return map[string]any{"toys": rows, "always_on": lockedToyNames()}, nil
}

// accountArg resolves an account by id or label; empty means the caller's own account.
func accountArg(ctx context.Context, c *Call, ref string) (store.Account, error) {
	if ref == "" {
		acc, err := c.M.DB.GetAccount(ctx, c.Agent.AccountID)
		if err != nil {
			return acc, bad("you have no account to take defaults from; pass account")
		}
		return acc, nil
	}
	accs, _ := c.M.DB.ListAccounts(ctx)
	for _, x := range accs {
		if x.ID == ref || strings.EqualFold(x.Label, ref) {
			return x, nil
		}
	}
	return store.Account{}, bad("unknown account %q", ref)
}

func toolListModels(ctx context.Context, c *Call) (any, error) {
	var a struct{ Account string }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	acc, err := accountArg(ctx, c, a.Account)
	if err != nil {
		return nil, err
	}
	ids := func(l []core.ModelInfo) []string {
		out := []string{}
		for _, x := range l {
			if x.ID != "" {
				out = append(out, x.ID)
			}
		}
		return out
	}
	for _, p := range c.M.Providers() {
		if p.ID == acc.Provider {
			return map[string]any{"account": acc.Label, "provider": p.ID, "models": ids(p.Models), "efforts": ids(p.Efforts), "context_sizes": ids(p.Contexts),
				"kitten_defaults": p.Defaults["agent"], "note": "leave a field out to get the kitten default; empty lists mean the provider does not support it"}, nil
		}
	}
	return nil, bad("unknown provider %q", acc.Provider)
}

func toolSpawnAgent(ctx context.Context, c *Call) (any, error) {
	var a struct {
		Project     string
		Task        string
		Name        string
		Account     string
		Node        string
		Branch      string
		NotifyOn    string    `json:"notify_on"`
		Model       string    `json:"model"`
		Effort      string    `json:"effort"`
		ContextSize string    `json:"context_size"`
		EnabledToys *[]string `json:"enabled_toys"`
		McpServers  []string  `json:"mcp_servers"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.EnabledToys == nil {
		var names []string
		for _, t := range kittenToys(ctx, c.M) {
			names = append(names, t.Name)
		}
		return nil, bad("enabled_toys is required: pick the tools this kitten needs (use [] for essentials only: %s). Available: %s", strings.Join(lockedToyNames(), ", "), strings.Join(names, ", "))
	}
	ps, _ := c.M.DB.ListProjects(ctx)
	pid := ""
	for _, p := range ps {
		if p.ID == a.Project || strings.EqualFold(p.Name, a.Project) {
			pid = p.ID
		}
	}
	if pid == "" {
		return nil, bad("unknown project %q", a.Project)
	}
	acc, err := accountArg(ctx, c, a.Account)
	if err != nil {
		return nil, err
	}
	if err := c.M.ValidateModelChoice(acc.Provider, a.Model, a.Effort, a.ContextSize); err != nil {
		return nil, err
	}

	allowed := map[string]bool{}
	var names []string
	for _, t := range kittenToys(ctx, c.M) {
		allowed[t.Name] = true
		names = append(names, t.Name)
	}
	picked, unknown := map[string]bool{}, []string{}
	for _, n := range *a.EnabledToys {
		switch {
		case core.LockedToys[n]: // always on
		case allowed[n]:
			picked[n] = true
		default:
			unknown = append(unknown, n)
		}
	}
	if len(unknown) > 0 {
		return nil, bad("not available for kittens: %s. Available: %s", strings.Join(unknown, ", "), strings.Join(names, ", "))
	}
	enabled := make([]string, 0, len(picked))
	for n := range picked {
		enabled = append(enabled, n)
	}
	sort.Strings(enabled)

	set := map[string]any{"enabled_toys": enabled}
	for k, v := range map[string]string{"notify_on": a.NotifyOn, "model": a.Model, "effort": a.Effort, "context_size": a.ContextSize} {
		if v != "" {
			set[k] = v
		}
	}
	if len(a.McpServers) > 0 {
		set["mcp_servers"] = a.McpServers
	}
	settings, _ := json.Marshal(set)
	if err := c.M.ValidateMcpSettings(ctx, settings); err != nil {
		return nil, err
	}
	na, err := c.M.SpawnChild(ctx, c.Agent, core.SpawnSpec{Kind: "agent", ProjectID: pid, Task: a.Task, TaskFrom: c.Agent.ID, Name: a.Name, AccountID: acc.ID, NodeID: a.Node, Branch: a.Branch, Settings: settings})
	if err != nil {
		return nil, err
	}
	return map[string]any{"agent_id": na.ID, "name": na.Name, "branch": na.Branch, "enabled_toys": enabled, "always_on": lockedToyNames(), "model": c.M.AgentModel(ctx, na)}, nil
}
