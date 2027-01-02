package core

import (
	"context"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestParseAgyModels(t *testing.T) {
	t.Parallel()
	out := "Available models:\n\nMODEL\n  gemini-4-hydrogen-medium (default)\n- gemini-3.6-flash-high   Fast, high effort\n* gemini-3.6-flash-low\ngemini-3.6-flash-low\n"
	got := ParseAgyModels(out)
	want := []string{"gemini-4-hydrogen-medium", "gemini-3.6-flash-high", "gemini-3.6-flash-low"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].ID != w {
			t.Fatalf("got %+v", got)
		}
	}
}

func TestAgyAccountEnvForcesFileTokenStorage(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	has := func(provider string) (bool, string) {
		acc, err := m.NewAccount(ctx, store.Account{Provider: provider, Label: provider + " test"}, "")
		if err != nil {
			t.Fatal(err)
		}
		env, err := m.AccountEnv(ctx, acc.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		home := ""
		for _, kv := range env {
			if strings.HasPrefix(kv, "HOME=") {
				home = strings.TrimPrefix(kv, "HOME=")
			}
			if kv == "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1" {
				return true, home
			}
		}
		return false, home
	}
	if ok, home := has("agy"); !ok || !strings.Contains(home, "accounts") {
		t.Fatalf("agy must force file token storage under the account home (home %q)", home)
	}
	if ok, _ := has("claude"); ok {
		t.Fatal("only agy gets the switch")
	}
}
