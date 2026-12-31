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
	t.Parallel()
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
	t.Parallel()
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

func TestToolStatsBytes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	kitten := newCat(t, e, "Biscuit", "agent", `{}`)
	sess, err := e.m.DB.CreateSession(ctx, kitten.ID)
	if err != nil {
		t.Fatal(err)
	}
	call := func(name string, input map[string]any) {
		if _, err := e.m.DB.AddMessage(ctx, sess.ID, "tool_call", []map[string]any{{"type": "tool_use", "name": name, "input": input}}); err != nil {
			t.Fatal(err)
		}
	}
	result := func(text string) {
		if _, err := e.m.DB.AddMessage(ctx, sess.ID, "tool_result", []map[string]any{{"type": "tool_result", "text": text}}); err != nil {
			t.Fatal(err)
		}
	}
	// input JSON: {"q":"é"} = 10 bytes, {} = 2, {"command":"ls"} = 16; "héllo" = 5 chars / 6 bytes
	call("mcp__meowstro__say", map[string]any{"q": "é"})
	result("héllo")
	call("mcp__meowstro__say", map[string]any{})
	result("ab")
	call("Bash", map[string]any{"command": "ls"}) // no result: 0 result bytes

	type statTool struct {
		Name             string `json:"name"`
		Calls            int    `json:"calls"`
		AvgResultChars   int    `json:"avg_result_chars"`
		MaxResultChars   int    `json:"max_result_chars"`
		TotalInputBytes  int64  `json:"total_input_bytes"`
		AvgInputBytes    int64  `json:"avg_input_bytes"`
		MaxInputBytes    int64  `json:"max_input_bytes"`
		TotalResultBytes int64  `json:"total_result_bytes"`
		AvgResultBytes   int64  `json:"avg_result_bytes"`
		MaxResultBytes   int64  `json:"max_result_bytes"`
	}
	type bytesOut struct {
		Sort   string     `json:"sort"`
		Tools  []statTool `json:"tools"`
		Totals struct {
			Calls       int   `json:"calls"`
			InputBytes  int64 `json:"input_bytes"`
			ResultBytes int64 `json:"result_bytes"`
		} `json:"totals"`
	}
	names := func(o bytesOut) []string {
		var out []string
		for _, tl := range o.Tools {
			out = append(out, tl.Name)
		}
		return out
	}

	var out bytesOut
	if code := e.do("GET", "/stats/tools", nil, &out); code != 200 {
		t.Fatalf("status %d", code)
	}
	if !slices.Equal(names(out), []string{"say", "Bash"}) {
		t.Fatalf("default sort by calls: %v", names(out))
	}
	say := out.Tools[0]
	if say.Calls != 2 || say.MaxResultChars != 5 || say.AvgResultChars != 4 {
		t.Fatalf("chars fields changed: %+v", say)
	}
	if say.TotalInputBytes != 12 || say.AvgInputBytes != 6 || say.MaxInputBytes != 10 {
		t.Fatalf("say input bytes %+v", say)
	}
	if say.TotalResultBytes != 8 || say.AvgResultBytes != 4 || say.MaxResultBytes != 6 {
		t.Fatalf("say result bytes %+v", say)
	}
	if b := out.Tools[1]; b.TotalInputBytes != 16 || b.TotalResultBytes != 0 || b.AvgResultBytes != 0 {
		t.Fatalf("Bash bytes %+v", b)
	}
	if out.Totals.Calls != 3 || out.Totals.InputBytes != 28 || out.Totals.ResultBytes != 8 {
		t.Fatalf("totals %+v", out.Totals)
	}

	var byInput bytesOut
	if code := e.do("GET", "/stats/tools?sort=input_bytes", nil, &byInput); code != 200 {
		t.Fatalf("sort=input_bytes status %d", code)
	}
	if !slices.Equal(names(byInput), []string{"Bash", "say"}) || byInput.Sort != "input_bytes" {
		t.Fatalf("sort=input_bytes: %v %q", names(byInput), byInput.Sort)
	}
	var byResult bytesOut
	if code := e.do("GET", "/stats/tools?sort=result_bytes", nil, &byResult); code != 200 {
		t.Fatalf("sort=result_bytes status %d", code)
	}
	if !slices.Equal(names(byResult), []string{"say", "Bash"}) {
		t.Fatalf("sort=result_bytes: %v", names(byResult))
	}
	if code := e.do("GET", "/stats/tools?sort=cats", nil, nil); code != 400 {
		t.Fatalf("bad sort status %d", code)
	}
}
