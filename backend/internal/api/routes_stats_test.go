package api_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

type statsOut struct {
	Days  int    `json:"days"`
	Kind  string `json:"kind"`
	Agent string `json:"agent"`
	Tools []struct {
		Name    string `json:"name"`
		Calls   int    `json:"calls"`
		Enabled *bool  `json:"enabled"`
	} `json:"tools"`
	NeverCalled   []string  `json:"never_called"`
	EnabledUnused *[]string `json:"enabled_unused"`
}

// seedCalls stores one tool call (with a result) per name in a new session of the given cat.
func seedCalls(t *testing.T, e *env, ag store.Agent, names ...string) {
	t.Helper()
	ctx := t.Context()
	sess, err := e.m.DB.CreateSession(ctx, ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if _, err := e.m.DB.AddMessage(ctx, sess.ID, "tool_call", []map[string]any{{"type": "tool_use", "name": name, "input": map[string]any{}}}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.m.DB.AddMessage(ctx, sess.ID, "tool_result", []map[string]any{{"type": "tool_result", "text": "{}"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func newCat(t *testing.T, e *env, name, kind, settings string) store.Agent {
	t.Helper()
	ctx := t.Context()
	n, _ := e.m.DB.SelfNode(ctx)
	acc, err := e.m.DB.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := e.m.DB.CreateAgent(ctx, store.Agent{Name: name, Kind: kind, NodeID: n.ID, AccountID: acc.ID, Settings: json.RawMessage(settings)})
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

func TestToolStatsEndpoint(t *testing.T) {
	e := newEnv(t)
	kitten := newCat(t, e, "Biscuit", "agent", `{}`)
	seedCalls(t, e, kitten, "mcp__meowstro__whoami")

	var out statsOut
	if code := e.do("GET", "/stats/tools", nil, &out); code != 200 {
		t.Fatalf("status %d", code)
	}
	if out.Days != 30 || len(out.Tools) != 1 || out.Tools[0].Name != "whoami" || out.Tools[0].Calls != 1 {
		t.Fatalf("stats %+v", out)
	}
	if out.Kind != "" || out.Agent != "" || out.EnabledUnused != nil {
		t.Fatalf("unfiltered call echoes filters: %+v", out)
	}
	if slices.Contains(out.NeverCalled, "whoami") || !slices.Contains(out.NeverCalled, "ask_user") {
		t.Fatalf("never_called %v", out.NeverCalled)
	}
	if slices.Contains(out.NeverCalled, "post_to_feed") {
		t.Fatal("hidden alias listed in never_called")
	}
	for _, q := range []string{"days=0", "days=366", "kind=robot"} {
		if code := e.do("GET", "/stats/tools?"+q, nil, nil); code != 400 {
			t.Fatalf("%s status %d", q, code)
		}
	}
	if code := e.do("GET", "/stats/tools?agent=nope", nil, nil); code != 404 {
		t.Fatalf("unknown agent status %d", code)
	}
}

func TestToolStatsFilters(t *testing.T) {
	e := newEnv(t)
	// the allow-list turns on terminal_read, canvas_add and the shell; Bash is the shell's provider name
	kitten := newCat(t, e, "Biscuit", "agent", `{"enabled_toys":["terminal_read","canvas_add","builtin_shell"]}`)
	purr := newCat(t, e, "Whiskers", "purrvisor", `{}`)
	seedCalls(t, e, kitten, "mcp__meowstro__whoami", "Bash", "mcp__meowstro__create_boop")
	seedCalls(t, e, purr, "mcp__meowstro__list_nodes")

	var byAgent statsOut
	if code := e.do("GET", "/stats/tools?agent="+kitten.ID, nil, &byAgent); code != 200 {
		t.Fatalf("agent status %d", code)
	}
	if byAgent.Agent != kitten.ID || len(byAgent.Tools) != 3 {
		t.Fatalf("agent filter: %+v", byAgent)
	}
	enabled := map[string]*bool{}
	for _, tl := range byAgent.Tools {
		enabled[tl.Name] = tl.Enabled
	}
	if on := enabled["whoami"]; on == nil || !*on {
		t.Fatalf("whoami should be on (locked): %+v", enabled)
	}
	if on := enabled["Bash"]; on == nil || !*on {
		t.Fatalf("Bash should be on through builtin_shell: %+v", enabled)
	}
	if on := enabled["create_boop"]; on == nil || *on {
		t.Fatalf("create_boop is not on for this cat: %+v", enabled)
	}
	if byAgent.EnabledUnused == nil || !slices.Equal(*byAgent.EnabledUnused, []string{"canvas_add", "terminal_read"}) {
		t.Fatalf("enabled_unused %+v", byAgent.EnabledUnused)
	}
	if slices.Contains(byAgent.NeverCalled, "list_nodes") {
		t.Fatal("never_called for a kitten lists a Purrvisor-only tool")
	}

	var byKind statsOut
	if code := e.do("GET", "/stats/tools?kind=kitten", nil, &byKind); code != 200 {
		t.Fatalf("kind status %d", code)
	}
	if byKind.Kind != "kitten" || byKind.EnabledUnused != nil || byKind.Agent != "" {
		t.Fatalf("kind filter echo: %+v", byKind)
	}
	if slices.Contains(byKind.NeverCalled, "list_nodes") || slices.Contains(byKind.NeverCalled, "spawn_agent") {
		t.Fatalf("kitten profile never_called %v", byKind.NeverCalled)
	}
	if len(byKind.Tools) != 3 {
		t.Fatalf("kitten kind should only count kittens: %+v", byKind.Tools)
	}

	var byPurr statsOut
	if code := e.do("GET", "/stats/tools?kind=purrvisor", nil, &byPurr); code != 200 {
		t.Fatalf("purrvisor status %d", code)
	}
	if len(byPurr.Tools) != 1 || byPurr.Tools[0].Name != "list_nodes" || !slices.Contains(byPurr.NeverCalled, "spawn_agent") {
		t.Fatalf("purrvisor filter %+v never_called %v", byPurr.Tools, byPurr.NeverCalled)
	}
}
