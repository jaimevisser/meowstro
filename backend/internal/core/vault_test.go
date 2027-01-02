package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestVaultNeverOverridesEnvAndReservesProviderPrefixes(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	p, err := m.DB.CreateProject(ctx, store.Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"CLAUDE_X", "ANTHROPIC_API_KEY", "COPILOT_FOO", "GITHUB_TOKEN", "COPILOT_GITHUB_TOKEN", "CLAUDE_CODE_EFFORT_LEVEL"} {
		if _, err := m.Vault.Create(ctx, "", vault.Input{Name: &n}); err == nil || !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s: want a bad-request error, got %v", n, err)
		}
	}
	for _, n := range []string{"SAME_KEY", "FREE_KEY"} {
		n := n
		if _, err := m.Vault.Create(ctx, "", vault.Input{Name: &n, Value: ptr("vault-" + n), Mode: ptr(vault.Auto)}); err != nil {
			t.Fatal(err)
		}
	}
	a := store.Agent{ProjectID: p.ID}
	// this is the one place turns, task_start processes and canvas terminals add the vault (withProjectCredential)
	env := m.Vault.Env(ctx, a, []string{"X=1", "SAME_KEY=account"})
	got := strings.Join(env, "|")
	if !strings.Contains(got, "SAME_KEY=account") || strings.Contains(got, "SAME_KEY=vault-SAME_KEY") || !strings.Contains(got, "FREE_KEY=vault-FREE_KEY") {
		t.Fatalf("env: %v", env)
	}
}
