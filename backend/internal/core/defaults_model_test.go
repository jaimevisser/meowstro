package core

import (
	"strings"
	"testing"
)

func TestDefaultKittenModel(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	cases := []struct {
		provider, kind, text, want string
	}{
		{"claude", "code", "fix the typo in the README", "sonnet"},
		{"claude", "code", "make the scheduler concurrency-safe", "opus"},
		{"claude", "code", "Design the new store layer", "opus"},
		{"claude", "code", "stabilise the flaky test", "opus"},
		{"claude", "code", "rename the redesigned header", "sonnet"}, // whole words only
		{"claude", "research", "survey options", ""},
		{"claude", "", "no assignment", ""},
		{"copilot", "code", "fix typo", ""},
	}
	for _, c := range cases {
		got, why := m.DefaultKittenModel(c.provider, c.kind, c.text)
		if got != c.want || why == "" {
			t.Errorf("%v: got %q (%s)", c, got, why)
		}
	}
	if _, why := m.DefaultKittenModel("claude", "code", "x"); !strings.HasPrefix(why, "sonnet") {
		t.Fatalf("reason %q", why)
	}
}
