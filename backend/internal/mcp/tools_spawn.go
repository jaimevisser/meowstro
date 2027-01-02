package mcp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// assignmentSchema is the optional structured assignment (see docs/mcp-tools.md). Checks run at the worktree root.
const assignmentSchema = `{"type":"object","properties":{"goal":{"type":"string"},"kind":{"type":"string","enum":["code","review","research","general"]},` +
	`"scope":{"type":"string"},"constraints":{"type":"string"},"deliverables":{"type":"array","items":{"type":"string"}},"acceptance":{"type":"string"},` +
	`"checks":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"command":{"type":"string"}},"required":["command"]}},` +
	`"requirements":{"type":"array","description":"default: code=its checks, else supervisor_review","items":{"type":"object","properties":{` +
	`"id":{"type":"string"},"type":{"type":"string","enum":["check","supervisor_review","evidence","peer_review","human_signoff"]},"label":{"type":"string"},"params":{"type":"object","description":"check: {check:label}; peer_review: {reviewer}"}},"required":["id","type"]}}}}`

const spawnSchema = `{"type":"object","properties":{` +
	`"project":{"type":"string"},"task":{"type":"string"},"name":{"type":"string"},"account":{"type":"string"},"node":{"type":"string"},"branch":{"type":"string"},` +
	`"preset":{"type":"string","enum":["researcher","implementer","tester","reviewer","documenter"]},` +
	`"enabled_toys":{"type":"array","items":{"type":"string"},"description":"from list_toys; [] = essentials only"},` +
	`"mcp_servers":{"type":"array","items":{"type":"string"},"description":"user's MCP server names; unknown refused"},` +
	`"attachments":{"type":"array","items":{"type":"string"},"description":"image attachment ids for the first prompt"},` +
	`"assignment":` + assignmentSchema + `,"model":{"type":"string"},"effort":{"type":"string"},"context_size":{"type":"string"},` +
	`"notify_on":{"type":"string","enum":["done","question","all","none"]}},` +
	`"required":["project","task"]}`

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
	offered := map[string]bool{}
	for _, t := range kittenToys(ctx, c.M) {
		rows = append(rows, row{t.Name, t.Group, t.Description, t.Providers})
		offered[t.Name] = true
	}
	type presetRow struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Toys        []string `json:"toys"`
		Granted     []string `json:"granted"`
	}
	var presets []presetRow
	for _, p := range core.KittenPresets {
		pr := presetRow{Name: p.Name, Description: p.Description, Toys: p.Toys, Granted: []string{}}
		for _, n := range p.Toys {
			if offered[n] {
				pr.Granted = append(pr.Granted, n)
			}
		}
		presets = append(presets, pr)
	}
	return map[string]any{"toys": rows, "always_on": lockedToyNames(), "presets": presets,
		"preset_note": "spawn_agent preset: granted = the preset's toys the user offers kittens (the rest are dropped and reported back); enabled_toys adds to the preset"}, nil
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
		NotifyOn    string `json:"notify_on"`
		Model       string `json:"model"`
		Effort      string `json:"effort"`
		ContextSize string `json:"context_size"`
		Preset      string
		Assignment  *core.AssignmentSpec `json:"assignment"`
		EnabledToys *[]string            `json:"enabled_toys"`
		McpServers  []string             `json:"mcp_servers"`
		Attachments []string             `json:"attachments"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.EnabledToys == nil && a.Preset == "" {
		var names []string
		for _, t := range kittenToys(ctx, c.M) {
			names = append(names, t.Name)
		}
		return nil, bad("enabled_toys or preset is required: pick the tools this kitten needs (use enabled_toys [] for essentials only: %s; presets: researcher, implementer, tester, reviewer, documenter). Available: %s", strings.Join(lockedToyNames(), ", "), strings.Join(names, ", "))
	}
	var presetToys []string
	if a.Preset != "" {
		p, ok := core.KittenPresetByName(a.Preset)
		if !ok {
			return nil, bad("unknown preset %q: use researcher, implementer, tester, reviewer or documenter", a.Preset)
		}
		presetToys = p.Toys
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
	var acc store.Account
	accountReason, accountQuiet := "", false
	if a.Account == "" { // automatic: credits that expire soonest among the accounts with room (core.PickSpawnAccount)
		from := ""
		if pa, err := c.M.DB.GetAccount(ctx, c.Agent.AccountID); err == nil {
			from = pa.Provider // a model id is named for the caller's provider
		}
		ch, err := c.M.PickAccount(ctx, from, a.Model)
		if err != nil {
			return nil, err
		}
		if acc, err = c.M.DB.GetAccount(ctx, ch.AccountID); err != nil {
			return nil, err
		}
		a.Model, accountReason, accountQuiet = ch.Model, ch.Reason, ch.Candidates < 2
	} else {
		var err error
		if acc, err = accountArg(ctx, c, a.Account); err != nil {
			return nil, err
		}
	}
	if err := c.M.ValidateModelChoice(acc.Provider, a.Model, a.Effort, a.ContextSize); err != nil {
		return nil, err
	}

	modelReason := "set by caller"
	if a.Model == "" {
		kind, texts := "", []string{a.Task}
		if a.Assignment != nil {
			kind = a.Assignment.Kind
			texts = append(texts, a.Assignment.Goal, a.Assignment.Scope, a.Assignment.Constraints, a.Assignment.Acceptance)
		}
		a.Model, modelReason = c.M.DefaultKittenModel(acc.Provider, kind, texts...)
	}

	allowed := map[string]bool{}
	var names []string
	for _, t := range kittenToys(ctx, c.M) {
		allowed[t.Name] = true
		names = append(names, t.Name)
	}
	picked, unknown := map[string]bool{}, []string{}
	// a preset is capped by the user's policy: what kittens may not get is dropped and reported, not refused
	dropped := []string{}
	for _, n := range presetToys {
		switch {
		case core.LockedToys[n]:
		case allowed[n]:
			picked[n] = true
		default:
			dropped = append(dropped, n)
		}
	}
	// explicit enabled_toys are refused when they are not offered, as before
	if a.EnabledToys != nil {
		for _, n := range *a.EnabledToys {
			switch {
			case core.LockedToys[n]: // always on
			case allowed[n]:
				picked[n] = true
			default:
				unknown = append(unknown, n)
			}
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
	defaultCheck := c.M.DefaultCodeChecks(ctx, pid, a.Assignment)
	na, err := c.M.SpawnChild(ctx, c.Agent, core.SpawnSpec{Kind: "agent", ProjectID: pid, Task: a.Task, TaskFrom: c.Agent.ID, Name: a.Name, AccountID: acc.ID, AccountReason: accountReason, AccountQuiet: accountQuiet, NodeID: a.Node, Branch: a.Branch, Settings: settings, Assignment: a.Assignment, Attachments: a.Attachments})
	if err != nil {
		return nil, err
	}
	sort.Strings(dropped)
	out := map[string]any{"agent_id": na.ID, "name": na.Name, "branch": na.Branch, "preset": a.Preset, "enabled_toys": enabled, "dropped_by_policy": dropped,
		"always_on": lockedToyNames(), "model": c.M.AgentModel(ctx, na), "model_reason": modelReason}
	if accountReason != "" {
		out["account_choice"] = map[string]string{"account_id": acc.ID, "account": acc.Label, "reason": accountReason}
	}
	if defaultCheck != "" {
		out["default_check"] = defaultCheck + " (the code assignment declared no checks; pass checks to choose others)"
	}
	return out, nil
}
