package core

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

func testManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{DataDir: dir, NodeName: "test", Version: "test", DockerProbe: noDocker}, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func sorted(m map[string]bool) string {
	var l []string
	for k := range m {
		l = append(l, k)
	}
	sort.Strings(l)
	return strings.Join(l, ",")
}

func TestEnabledToysIsAnAllowList(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	catalog := []string{"whoami", "ask_user", "terminal_send", "terminal_read", "canvas_add", "builtin_shell"}
	kitten := func(settings string) store.Agent { return store.Agent{Kind: "agent", Settings: []byte(settings)} }

	// only the listed toys are on; locked toys stay on even though they are not listed
	got := m.DisabledToys(ctx, kitten(`{"enabled_toys":["terminal_read"]}`), catalog)
	if sorted(got) != "builtin_shell,canvas_add,terminal_send" {
		t.Fatalf("allow-list: %s", sorted(got))
	}
	// an empty list means essentials only
	if got := m.DisabledToys(ctx, kitten(`{"enabled_toys":[]}`), catalog); sorted(got) != "builtin_shell,canvas_add,terminal_read,terminal_send" {
		t.Fatalf("empty allow-list: %s", sorted(got))
	}
	// a toy added in a later version is off for a kitten with an allow-list
	if got := m.DisabledToys(ctx, kitten(`{"enabled_toys":["terminal_read"]}`), append(catalog, "brand_new")); !got["brand_new"] {
		t.Fatal("new toys must not leak into an allow-listed kitten")
	}
	// the allow-list wins over disabled_toys; without one, disabled_toys and the kind defaults apply as before
	if got := m.DisabledToys(ctx, kitten(`{"enabled_toys":["canvas_add"],"disabled_toys":["canvas_add"]}`), catalog); got["canvas_add"] {
		t.Fatal("enabled_toys should win over disabled_toys")
	}
	if got := m.DisabledToys(ctx, kitten(`{"disabled_toys":["canvas_add"]}`), catalog); sorted(got) != "canvas_add" {
		t.Fatalf("disabled_toys: %s", sorted(got))
	}
	// the only kitten default is local_llm, which is off until the user turns it on
	if got := m.DisabledToys(ctx, kitten(`{}`), catalog); sorted(got) != "local_llm" {
		t.Fatalf("defaults: %s", sorted(got))
	}
}

func TestValidateModelChoice(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	for _, c := range []struct {
		provider, model, effort, ctx string
		wantErr                      string
	}{
		{"claude", "", "", "", ""},
		{"claude", "haiku", "medium", "1m", ""},
		{"claude", "gpt-5", "", "", `model "gpt-5" is not available on Claude; choose one of: opus, sonnet, haiku`},
		{"claude", "", "extreme", "", `effort "extreme"`},
		{"copilot", "", "", "1m", "context_size is not supported by GitHub Copilot"},
		{"copilot", "", "low", "", ""},
		{"nope", "", "", "", `unknown provider "nope"`},
	} {
		err := m.ValidateModelChoice(c.provider, c.model, c.effort, c.ctx)
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%+v: unexpected error %v", c, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%+v: error %v, want %q", c, err, c.wantErr)
		}
	}
}
