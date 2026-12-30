package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestRedactorSplitAndShort(t *testing.T) {
	r := newRedactor([]vaultSecret{{"A_KEY", "supersecret-1234"}, {"S_KEY", "short"}})
	var out string
	for _, c := range []string{"x supersec", "ret-12", "34 y super", "secret-nope\n", "short ", "tail supers"} {
		out += string(r.Push([]byte(c)))
	}
	r.final = true
	out += string(r.Push(nil))
	want := "x ‹secret:A_KEY› y supersecret-nope\nshort tail supers"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
	if newRedactor([]vaultSecret{{"S", "abc"}}) != nil {
		t.Fatal("values shorter than 8 are not redacted")
	}
}

func TestVaultNeverOverridesEnvAndReservesProviderPrefixes(t *testing.T) {
	m := testManager(t)
	ctx := context.Background()
	p, err := m.DB.CreateProject(ctx, store.Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"CLAUDE_X", "ANTHROPIC_API_KEY", "COPILOT_FOO", "GITHUB_TOKEN", "COPILOT_GITHUB_TOKEN", "CLAUDE_CODE_EFFORT_LEVEL"} {
		if _, err := m.CreateSecret(ctx, "", SecretInput{Name: &n}); err == nil || !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s: want a bad-request error, got %v", n, err)
		}
	}
	for _, n := range []string{"SAME_KEY", "FREE_KEY"} {
		n := n
		if _, err := m.CreateSecret(ctx, "", SecretInput{Name: &n, Value: ptr("vault-" + n), Mode: ptr(VaultAuto)}); err != nil {
			t.Fatal(err)
		}
	}
	a := store.Agent{ProjectID: p.ID}
	// this is the one place turns, task_start processes and canvas terminals add the vault (withProjectCredential)
	env := m.withVault(ctx, a, []string{"X=1", "SAME_KEY=account"})
	got := strings.Join(env, "|")
	if !strings.Contains(got, "SAME_KEY=account") || strings.Contains(got, "SAME_KEY=vault-SAME_KEY") || !strings.Contains(got, "FREE_KEY=vault-FREE_KEY") {
		t.Fatalf("env: %v", env)
	}
}
