package core

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestCopilotAccountEnvIsolatesCopilotHome(t *testing.T) {
	t.Setenv("COPILOT_HOME", "/shared/.copilot") // a host value must never reach an account's process
	m := testManager(t)
	ctx := context.Background()
	env := func(provider string) (map[string]string, string) {
		acc, err := m.NewAccount(ctx, store.Account{Provider: provider, Label: provider + " test"}, "")
		if err != nil {
			t.Fatal(err)
		}
		kv, err := m.AccountEnv(ctx, acc.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range kv {
			if k, v, ok := strings.Cut(e, "="); ok {
				out[k] = v
			}
		}
		home, _ := m.AccountHome(ctx, acc.ID)
		return out, home
	}
	cp, home := env("copilot")
	if want := filepath.Join(home, ".copilot"); cp["COPILOT_HOME"] != want {
		t.Fatalf("copilot COPILOT_HOME = %q, want %q", cp["COPILOT_HOME"], want)
	}
	if cl, _ := env("claude"); cl["COPILOT_HOME"] != "" {
		t.Fatalf("claude account got COPILOT_HOME %q", cl["COPILOT_HOME"])
	}
}
