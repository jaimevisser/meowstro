package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// fakeGrokBin writes a `grok` script that prints stdout, stderr and exits with code for every call.
func fakeGrokBin(t *testing.T, stdout, stderr string, code string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "grok")
	src := "#!/bin/sh\ncat <<'EOF'\n" + stdout + "\nEOF\ncat >&2 <<'EOF'\n" + stderr + "\nEOF\nexit " + code + "\n"
	if err := os.WriteFile(p, []byte(src), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseGrokUsage(t *testing.T) {
	t.Parallel()
	// the object documented in the CLI's user guide (17-sessions.md)
	w, err := ParseGrokUsage([]byte(`{"status":"ok","plan":"Pro","period":"weekly","usedPercent":42.5,"resetsAt":"2026-06-08T00:00:00Z","payAsYouGo":{"mode":"disabled"},"partialFailure":null}`))
	if err != nil || w.Window != "week" || w.Used != 42.5 || w.ResetsAt == 0 {
		t.Fatalf("got %+v %v", w, err)
	}
	w, err = ParseGrokUsage([]byte(`{"status":"ok","plan":null,"period":"monthly","usedPercent":10,"resetsAt":null}`))
	if err != nil || w.Window != "month" || w.ResetsAt != 0 {
		t.Fatalf("got %+v %v", w, err)
	}
	for out, want := range map[string]string{
		`{"status":"apiKey"}`:                    "API key",
		`{"status":"managedByTeam"}`:             "managed by your team",
		`{"status":"modelEndpoint"}`:             "custom model endpoint",
		`{"status":"noBillingData"}`:             "no usage data",
		`{"status":"surprise"}`:                  `status "surprise"`,
		`{"status":"ok","usedPercent":null}`:     "no usable percentage",
		`{"status":"ok","usedPercent":140}`:      "no usable percentage",
		"Usage limits are managed by your team.": "managed by your team",
		"":                                       "printed nothing",
		"garbage":                                "not JSON",
	} {
		if _, err := ParseGrokUsage([]byte(out)); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: got %v, want %q", out, err, want)
		}
	}
}

func TestGrokUsageWindowFromBinary(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ok := fakeGrokBin(t, `{"status":"ok","period":"weekly","usedPercent":30,"resetsAt":"2026-06-08T00:00:00Z"}`, "", "0")
	if w, err := grokUsageWindow(ctx, ok, nil); err != nil || w.Used != 30 {
		t.Fatalf("%+v %v", w, err)
	}
	// verified signed out: exit 1, nothing on stdout, the reason on stderr
	out := fakeGrokBin(t, "", "Error: Not signed in. To authenticate without a browser, run:\n  grok login --device-code", "1")
	if _, err := grokUsageWindow(ctx, out, nil); err == nil || !strings.Contains(err.Error(), "not signed in for this account") {
		t.Fatalf("signed out: %v", err)
	}
	other := fakeGrokBin(t, "", "background service can't report usage yet", "1")
	if _, err := grokUsageWindow(ctx, other, nil); err == nil || !strings.Contains(err.Error(), "can't report usage yet") {
		t.Fatalf("other failure: %v", err)
	}
}

func TestGrokLoggedInFromWhoami(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// verified signed-out reply: exit 0 either way, isAuthenticated says which
	out := fakeGrokBin(t, `{"status":"unauthenticated","isAuthenticated":false,"hasAccessToken":false,"hasRefreshToken":false,"message":"Not logged in"}`, "", "0")
	if grokLoggedIn(ctx, out, nil) {
		t.Fatal("signed out must not count as logged in")
	}
	in := fakeGrokBin(t, `{"status":"authenticated","isAuthenticated":true}`, "", "0")
	if !grokLoggedIn(ctx, in, nil) {
		t.Fatal("authenticated reply must count")
	}
	if grokLoggedIn(ctx, fakeGrokBin(t, "not json", "", "0"), nil) || grokLoggedIn(ctx, fakeGrokBin(t, "", "boom", "2"), nil) {
		t.Fatal("garbage or a failing command is not a login")
	}
}

func TestParseGrokModels(t *testing.T) {
	t.Parallel()
	// verified signed-out output: only the placeholder default
	if got := ParseGrokModels("You are not authenticated.\n\nDefault model: default\n\nAvailable models:\n  * default (default)\n"); len(got) != 0 {
		t.Fatalf("signed out: %+v", got)
	}
	got := ParseGrokModels("Available models:\n  * grok-4.6 (default)\n  - grok-4-fast   quick\n  grok-4-fast\n")
	if len(got) != 2 || got[0].ID != "grok-4.6" || got[1].ID != "grok-4-fast" {
		t.Fatalf("got %+v", got)
	}
}

func TestGrokAccountEnv(t *testing.T) {
	t.Setenv("XAI_API_KEY", "leak")
	t.Setenv("GROK_HOME", "/elsewhere")
	m := testManager(t)
	ctx := context.Background()
	acc, err := m.NewAccount(ctx, store.Account{Provider: "grok", Label: "grok env test"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if acc.Protocol != "grok-cli" || acc.Command != "grok" {
		t.Fatalf("account %+v", acc)
	}
	env, err := m.AccountEnv(ctx, acc.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	var home, groks string
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "HOME="):
			home = strings.TrimPrefix(kv, "HOME=")
		case strings.HasPrefix(kv, "GROK_HOME="):
			groks += kv + ";"
		case strings.HasPrefix(kv, "XAI_API_KEY="):
			t.Fatalf("the node's XAI_API_KEY leaked into the account env")
		}
	}
	if !strings.Contains(home, "accounts") || groks != "GROK_HOME="+filepath.Join(home, ".grok")+";" {
		t.Fatalf("home %q GROK_HOME %q", home, groks)
	}
}

func TestInstallCommandOnlyWithRunnerOrBrew(t *testing.T) {
	t.Parallel()
	m := &Manager{}
	for id, want := range map[string]string{
		"grok": "brew install --cask grok-build", "claude": "brew install --cask claude-code",
		"copilot": "brew install copilot-cli gh", "agy": "", "fake": "",
	} {
		m.Cfg.InstallRunner = func(context.Context, []string) ([]byte, error) { return nil, nil }
		if got := m.installCommand(id); got != want {
			t.Errorf("%s: %q want %q", id, got, want)
		}
	}
}
