package core

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestEffectiveModel(t *testing.T) {
	t.Parallel()
	mk := func(s string) store.Agent { return store.Agent{Settings: []byte(s)} }
	if got := effectiveModel(mk(`{"model":"sonnet","context_size":"1m"}`)); got != "sonnet[1m]" {
		t.Fatal(got)
	}
	if got := effectiveModel(mk(`{"model":"sonnet"}`)); got != "sonnet" {
		t.Fatal(got)
	}
	if got := effectiveModel(mk(`{"context_size":"1m"}`)); got != "" {
		t.Fatal(got)
	}
}

func TestExcludedNativeTools(t *testing.T) {
	t.Parallel()
	got := ExcludedNativeTools(map[string]bool{"builtin_shell": true, "builtin_todo": true}, "copilot")
	if len(got) != 5 || got[0] != "bash" {
		t.Fatalf("copilot exclusions: %v", got) // todo is Claude only
	}
	cl := ExcludedNativeTools(map[string]bool{"builtin_shell": true, "builtin_todo": true}, "claude")
	has := map[string]bool{}
	for _, n := range cl {
		has[n] = true
	}
	if !has["Bash"] || !has["TodoWrite"] || has["Read"] {
		t.Fatalf("claude exclusions: %v", cl)
	}
}
