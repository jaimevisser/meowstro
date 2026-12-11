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

// NativeToy is a tool built into a provider's own agent (not a Meowstro MCP tool). One toy can map to the
// equivalent tool names of several providers, so the user switches it with a single checkbox.
type NativeToy struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Claude      []string `json:"-"`
	Copilot     []string `json:"-"`
}

// NativeToys are listed in the Toybox as "Built-in". Names that a provider's version does not know are
// ignored by its CLI, so renamed tools are listed under both their old and new names.
var NativeToys = []NativeToy{
	{ID: "builtin_shell", Label: "Shell", Description: "Run shell commands in the agent's own sandbox. Turn off to make agents use the Meowstro terminals instead.",
		Claude: []string{"Bash", "BashOutput", "KillShell", "KillBash", "TaskOutput", "TaskStop"}, Copilot: []string{"bash", "read_bash", "write_bash", "stop_bash", "list_bash"}},
	{ID: "builtin_read", Label: "Read files", Description: "Open and read files.",
		Claude: []string{"Read"}, Copilot: []string{"view"}},
	{ID: "builtin_edit", Label: "Edit files", Description: "Create and modify files (including patches and notebooks).",
		Claude: []string{"Edit", "MultiEdit", "Write", "NotebookEdit"}, Copilot: []string{"edit", "create", "apply_patch"}},
	{ID: "builtin_search", Label: "Search code", Description: "Find files by pattern and search file contents.",
		Claude: []string{"Grep", "Glob"}, Copilot: []string{"grep", "rg", "glob"}},
	{ID: "builtin_web_fetch", Label: "Fetch web pages", Description: "Download and read a URL.",
		Claude: []string{"WebFetch"}, Copilot: []string{"web_fetch"}},
	{ID: "builtin_web_search", Label: "Web search", Description: "Search the web.",
		Claude: []string{"WebSearch"}, Copilot: []string{"web_search"}},
	{ID: "builtin_subagents", Label: "Sub-agents", Description: "Let the agent delegate work to its own helper agents inside one session.",
		Claude: []string{"Task", "Agent"}, Copilot: []string{"task"}},
	{ID: "builtin_skills", Label: "Skills", Description: "Load skills and slash commands.",
		Claude: []string{"Skill", "SlashCommand"}, Copilot: []string{"skill"}},
	{ID: "builtin_todo", Label: "Todo list (Claude only)", Description: "Claude's built-in task checklist.",
		Claude: []string{"TodoWrite"}},
	{ID: "builtin_ask_user", Label: "Built-in questions", Description: "The provider's own way of asking the user. Headless agents should use ask_user instead, which routes through the Purrvisor.",
		Claude: []string{"AskUserQuestion"}, Copilot: []string{"ask_user"}},
	{ID: "builtin_sql", Label: "Session database (Copilot only)", Description: "Copilot's per-session SQL scratch database.",
		Copilot: []string{"sql", "session_store_sql"}},
}

// ExcludedNativeTools returns the provider tool names to switch off for the given disabled set.
func ExcludedNativeTools(off map[string]bool, provider string) []string {
	var out []string
	for _, t := range NativeToys {
		if !off[t.ID] {
			continue
		}
		switch provider {
		case "claude":
			out = append(out, t.Claude...)
		case "copilot":
			out = append(out, t.Copilot...)
		}
	}
	return out
}
