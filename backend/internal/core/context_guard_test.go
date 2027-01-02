package core

import "testing"

func TestContextGuardAction(t *testing.T) {
	t.Parallel()
	plain := []queuedPrompt{{text: "hello"}, {text: "more"}}
	asg := []queuedPrompt{{text: "brief", asgID: "A1"}}
	work := []queuedPrompt{{text: "[meowstro notification] work", workID: "W1"}}
	cases := []struct {
		name      string
		kind      string
		provider  string
		tokens    int64
		threshold int
		batch     []queuedPrompt
		want      guardAction
	}{
		{"below threshold", "agent", "claude", 100_000, 120_000, plain, guardNone},
		{"at threshold", "agent", "claude", 120_000, 120_000, plain, guardNone},
		{"above: plain prompt compacts", "agent", "claude", 184_000, 120_000, plain, guardCompact},
		{"above: assignment starts new", "agent", "claude", 184_000, 120_000, asg, guardNew},
		{"above: work dispatch starts new", "agent", "claude", 184_000, 120_000, work, guardNew},
		{"above: provider without /compact starts new", "agent", "copilot", 184_000, 120_000, plain, guardNew},
		{"off", "agent", "claude", 900_000, 0, plain, guardNone},
		{"purrvisor never", "purrvisor", "claude", 900_000, 120_000, plain, guardNone},
		{"unknown size", "agent", "claude", 0, 120_000, plain, guardNone},
		{"a /compact itself", "agent", "claude", 184_000, 120_000, []queuedPrompt{{text: "/compact focus"}}, guardNone},
		{"empty batch", "agent", "claude", 184_000, 120_000, nil, guardNone},
	}
	for _, c := range cases {
		if got := contextGuardAction(c.kind, c.provider, c.tokens, c.threshold, c.batch); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
