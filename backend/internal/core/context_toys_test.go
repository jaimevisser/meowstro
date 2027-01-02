package core

import (
	"context"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func toysOn(names ...string) func(context.Context, store.Agent) map[string]bool {
	on := map[string]bool{}
	for _, n := range append([]string{"whoami", "set_status", "report_done", "ask_user", "approve", "log_note", "read_manual"}, names...) {
		on[n] = true
	}
	return func(context.Context, store.Agent) map[string]bool { return on }
}

func TestInstructionsFollowTheEffectiveToys(t *testing.T) {
	t.Parallel()
	full := []string{"task_start", "task_output", "post_purr", "screenshot", "checkpoint", "search", "builtin_shell", "terminal_send",
		"spawn_agent", "list_toys", "list_models", "message_agent", "read_agent_transcript", "merge_agent_work", "list_agents", "compact_self", "new_self", "push_branch"}
	tests := []struct {
		name    string
		kind    string
		toys    []string
		want    []string
		notWant []string
	}{
		{"essentials only", "agent", nil,
			[]string{"You cannot start background tasks", "ask_user for your supervising Purrvisor", "You cannot run git commands", "log_note", "read_manual", "report_done"},
			[]string{"task_start", "task_output", "post_purr", "checkpoint", "screenshots", "search before", "Post a purr", "without a purr"}},
		{"mixed: shell and purrs, no tasks", "agent", []string{"builtin_shell", "post_purr", "checkpoint"},
			[]string{"You cannot start background tasks", "Share progress with post_purr", "Commit with normal git; checkpoint saves", "Post a purr"},
			[]string{"task_start", "task_output", "screenshots", "cannot run git"}},
		{"mixed: task_start without task_output", "agent", []string{"task_start"},
			[]string{"start them with task_start, then continue or end your turn; Meowstro notifies you on exit or trigger.\n", "Commit with normal git."},
			[]string{"task_output", "checkpoint", "cannot start background", "push_branch"}},
		{"full toys", "agent", full,
			[]string{"task_start", "Read results with task_output", "post_purr", "screenshots", "checkpoint", "search before", "plain `git push origin` is refused on purpose; publish with push_branch"},
			[]string{"cannot", "spawn_agent"}},
		{"purrvisor full", "purrvisor", full,
			[]string{"spawn_agent", "enabled_toys from list_toys", "message_agent", "merge_agent_work", "compact_self (or new_self"},
			[]string{"cannot spawn"}},
		{"purrvisor lands", "purrvisor", append(full, "land_work"),
			[]string{"then land with land_work", "never by merging and pushing by hand", "plain branch names", "It never pushes", "exactly as written: piping it through tee or tail"},
			[]string{"then merge with merge_agent_work"}},
		{"purrvisor limited", "purrvisor", []string{"message_agent"},
			[]string{"You cannot spawn agents", "steer with message_agent", "review."},
			[]string{"spawn_agent", "list_toys", "read_agent_transcript", "merge_agent_work", "compact_self", "post_purr", "/compact"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := testManager(t)
			m.ToolsOn = toysOn(tc.toys...)
			layers := m.nodeLayers(context.Background(), store.Agent{Kind: tc.kind})
			var text string
			for _, l := range layers {
				text += l.Text + "\n"
			}
			for _, w := range tc.want {
				if !strings.Contains(text, w) {
					t.Errorf("missing %q in:\n%s", w, text)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(text, w) {
					t.Errorf("unexpected %q in:\n%s", w, text)
				}
			}
		})
	}
}

// The context preview (AgentContext) uses the same resolver as the session context.
func TestContextPreviewIsToyAware(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	acc, err := m.DB.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.DB.CreateAgent(ctx, store.Agent{Name: "k", Kind: "agent", NodeID: m.NodeID, AccountID: acc.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	m.ToolsOn = toysOn()
	v, err := m.AgentContext(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Layers) == 0 || v.Layers[0].ID != "base" || strings.Contains(v.Layers[0].Text, "task_start") || !strings.Contains(v.Layers[0].Text, "cannot start background") {
		t.Fatalf("preview base layer: %+v", v.Layers)
	}
	if composed := m.ComposeContext(ctx, a); !strings.Contains(composed, v.Layers[0].Text) {
		t.Fatal("session context and preview differ")
	}
	m.ToolsOn = toysOn("task_start", "task_output")
	v, _ = m.AgentContext(ctx, a.ID)
	if !strings.Contains(v.Layers[0].Text, "task_start") {
		t.Fatalf("task_start missing once on: %s", v.Layers[0].Text)
	}
}
