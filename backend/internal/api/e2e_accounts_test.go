package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/localmodel/fakeollama"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestLoginWizardFake(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var ps []struct {
		ID        string
		Dev       bool
		Installed bool
	}
	e.must("GET", "/providers", nil, &ps)
	found := false
	for _, p := range ps {
		if p.ID == "fake" && p.Dev && p.Installed {
			found = true
		}
	}
	if !found {
		t.Fatalf("fake provider missing: %+v", ps)
	}
	var l struct {
		ID        string
		State     string
		AccountID string `json:"account_id"`
	}
	e.must("POST", "/logins", map[string]any{"provider": "fake", "label": "Demo"}, &l)
	if l.AccountID == "" {
		t.Fatal("no account created")
	}
	eventually(t, "login done", func() bool {
		e.must("GET", "/logins/"+l.ID, nil, &l)
		return l.State == "done"
	})
	var accs []struct{ ID, Label string }
	e.must("GET", "/accounts", nil, &accs)
	ok := false
	for _, a := range accs {
		ok = ok || a.ID == l.AccountID
	}
	if !ok {
		t.Fatal("account missing after login")
	}
	if code := e.do("POST", "/logins", map[string]any{"provider": "nope"}, nil); code != 400 {
		t.Fatalf("unknown provider: got %d", code)
	}
}

func TestProviderDefaults(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var d map[string]map[string]string
	e.must("PUT", "/providers/fake/defaults", map[string]any{"kind": "purrvisor", "model": "opus", "effort": "high"}, &d)
	if d["purrvisor"]["model"] != "opus" || d["agent"]["model"] != "" {
		t.Fatalf("defaults %+v", d)
	}
	var ps []struct {
		ID       string
		Defaults map[string]map[string]string
	}
	e.must("GET", "/providers", nil, &ps)
	for _, p := range ps {
		if p.ID == "fake" && p.Defaults["purrvisor"]["effort"] != "high" {
			t.Fatalf("providers defaults %+v", p)
		}
	}
	if code := e.do("PUT", "/providers/nope/defaults", map[string]any{"kind": "agent"}, nil); code != 400 {
		t.Fatalf("unknown provider: %d", code)
	}
}

func fakeOllamaBinary(t *testing.T) string {
	exe, _ := os.Executable()
	p := filepath.Join(t.TempDir(), "ollama")
	os.WriteFile(p, []byte("#!/bin/sh\n"+fakeollama.EnvVar+"=1 exec '"+exe+"' \"$@\"\n"), 0o755)
	return p
}

func TestLocalModel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var fakeAcc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &fakeAcc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": fakeAcc.ID}, &pv)

	type status struct {
		AccountID     *string `json:"account_id"`
		State         string  `json:"state"`
		Model         string  `json:"model"`
		StartedByUs   bool    `json:"started_by_us"`
		IdleStopInSec int     `json:"idle_stop_in_secs"`
		Error         string  `json:"error"`
	}
	get := func() status { var s status; e.must("GET", "/local-model", nil, &s); return s }

	// no account: inert, the tool is not offered, nothing starts
	if s := get(); s.AccountID != nil || s.State != "stopped" {
		t.Fatalf("status without account: %+v", s)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool local_llm {"prompt":"hi"}`}, nil)
	eventually(t, "tool not offered", func() bool { return strings.Contains(e.transcript(pv.ID), "unknown tool, not allowed") })
	var eb struct {
		Error struct{ Code, Message string }
	}
	if code := e.do("POST", "/local-model/start", nil, &eb); code != 400 || !strings.Contains(eb.Error.Message, "no local model account") {
		t.Fatalf("start without account: %d %+v", code, eb)
	}

	// the account: provider ollama, no login, settings in the account
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "label": "Local", "command": fakeOllamaBinary(t),
		"settings": map[string]any{"model": "qwen3:4b-instruct", "idle_stop_secs": 1}}, &acc)
	if acc.Protocol != "local-llm" || len(acc.Nodes) != 1 || acc.Nodes[0].Status != "ready" {
		t.Fatalf("account %+v", acc)
	}
	if s := get(); s.AccountID == nil || *s.AccountID != acc.ID || s.State != "stopped" || s.Model != "qwen3:4b-instruct" {
		t.Fatalf("status with account (nothing started yet): %+v", s)
	}
	// cats cannot run on it, explicitly or by default
	if code := e.do("POST", "/agents", map[string]any{"name": "Nope", "account_id": acc.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "not an agent harness") {
		t.Fatalf("spawn on local model: %d %+v", code, eb)
	}

	// the tool: lazy start, answer, idle stop
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool local_llm {"prompt":"summarize this","max_tokens":64}`}, nil)
	eventually(t, "local answer", func() bool {
		return strings.Contains(e.transcript(pv.ID), "fake reply to: summarize this (num_predict 64)")
	})
	if s := get(); s.State != "ready" || !s.StartedByUs {
		t.Fatalf("status after a call: %+v", s)
	}
	eventually(t, "idle stop", func() bool { return get().State == "stopped" })

	// manual start and stop
	var s status
	e.must("POST", "/local-model/start", nil, &s)
	if s.State != "ready" || !s.StartedByUs {
		t.Fatalf("start: %+v", s)
	}
	e.must("POST", "/local-model/stop", nil, &s)
	if s.State != "stopped" {
		t.Fatalf("stop: %+v", s)
	}
	evs, _ := e.m.DB.ListEvents(context.Background(), 0, 2000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "local_model.state" {
			n++
		}
	}
	if n < 4 {
		t.Fatalf("want local_model.state events, got %d", n)
	}

	// a model that is not installed says so, and nothing else is used instead
	e.must("PATCH", "/accounts/"+acc.ID, map[string]any{"settings": map[string]any{"model": "missing:model", "idle_stop_secs": 1}}, nil)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool local_llm {"prompt":"x"}`}, nil)
	eventually(t, "missing model", func() bool { return strings.Contains(e.transcript(pv.ID), "ollama pull missing:model") })

	// removing the account stops the server we started
	e.must("POST", "/local-model/start", nil, &s)
	e.must("DELETE", "/accounts/"+acc.ID, nil, nil)
	if s := get(); s.State != "stopped" || s.AccountID != nil {
		t.Fatalf("after removing the account: %+v", s)
	}
}

func TestLocalModelSetupAndPull(t *testing.T) {
	// ollama is on PATH (the fake) in this test only
	bin := fakeOllamaBinary(t)
	t.Setenv("PATH", filepath.Dir(bin)+":"+os.Getenv("PATH"))
	e := newEnv(t)
	var eb struct {
		Error struct{ Code, Message string }
	}
	type pull struct {
		Model, State, Error string
		Completed, Total    int64
	}
	var setup struct {
		Binary struct {
			Found       bool
			Path        string
			InstallHint string `json:"install_hint"`
		}
		Models []struct {
			Name      string
			SizeBytes int64 `json:"size_bytes"`
			Installed bool
		}
		Suggested []struct {
			Name      string
			SizeGB    float64 `json:"size_gb"`
			Installed bool
		}
		State string
		Pull  *pull
	}
	// no account yet: setup still works and lists the installed models
	e.must("GET", "/local-model/setup", nil, &setup)
	if !setup.Binary.Found || setup.Binary.Path != bin || setup.Binary.InstallHint != "brew install ollama" ||
		len(setup.Models) != 1 || setup.Models[0].Name != "qwen3:4b-instruct" || !setup.Models[0].Installed ||
		setup.Suggested[0].Name != "qwen3:4b-instruct" || !setup.Suggested[0].Installed || setup.Pull != nil {
		t.Fatalf("setup: %+v", setup)
	}
	var st struct {
		AccountID *string `json:"account_id"`
	}
	e.must("GET", "/local-model", nil, &st)
	if st.AccountID != nil {
		t.Fatal("setup must not create an account")
	}

	// pull: 202, progress events, done
	var p pull
	if code := e.do("POST", "/local-model/pull", map[string]string{"model": "tiny:model"}, &p); code != 202 || p.State != "pulling" || p.Model != "tiny:model" {
		t.Fatalf("pull: %d %+v", code, p)
	}
	if code := e.do("POST", "/local-model/pull", map[string]string{"model": "other:model"}, &eb); code != 409 {
		t.Fatalf("second pull: %d %+v", code, eb)
	}
	eventually(t, "pull done", func() bool {
		e.must("GET", "/local-model/setup", nil, &setup)
		return setup.Pull != nil && setup.Pull.State == "done"
	})
	has := false
	for _, m := range setup.Models {
		has = has || m.Name == "tiny:model"
	}
	if !has {
		t.Fatalf("pulled model not installed: %+v", setup.Models)
	}
	evs, _ := e.m.DB.ListEvents(context.Background(), 0, 2000)
	var progress, done int
	for _, ev := range evs {
		if ev.Type != "local_model.pull" {
			continue
		}
		var pl pull
		json.Unmarshal(ev.Payload, &pl)
		if pl.State == "pulling" {
			progress++
		}
		if pl.State == "done" && pl.Model == "tiny:model" {
			done++
		}
	}
	if progress < 1 || done != 1 {
		t.Fatalf("local_model.pull events: %d pulling, %d done", progress, done)
	}

	// cancel, and nothing to cancel
	if code := e.do("DELETE", "/local-model/pull", nil, &eb); code != 409 && code != 404 {
		t.Fatalf("cancel with a finished pull: %d", code)
	}
	e.must("POST", "/local-model/pull", map[string]string{"model": "slow:model"}, nil)
	var cp pull
	e.must("DELETE", "/local-model/pull", nil, &cp)
	if cp.State != "error" || cp.Error != "cancelled" {
		t.Fatalf("cancel: %+v", cp)
	}
	if code := e.do("POST", "/local-model/pull", map[string]string{"model": ""}, &eb); code != 400 {
		t.Fatalf("empty model: %d", code)
	}

	// the account path: validated, then created without a login
	if code := e.do("POST", "/accounts", map[string]any{"provider": "ollama", "label": "L"}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "settings.model") {
		t.Fatalf("no model: %d %+v", code, eb)
	}
	if code := e.do("POST", "/accounts", map[string]any{"provider": "ollama", "protocol": "claude-headless", "label": "L", "settings": map[string]any{"model": "qwen3:4b"}}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "local-llm") {
		t.Fatalf("wrong protocol: %d %+v", code, eb)
	}
	if code := e.do("POST", "/accounts", map[string]any{"provider": "claude", "protocol": "local-llm", "label": "L", "settings": map[string]any{"model": "x"}}, &eb); code != 400 {
		t.Fatalf("local-llm on another provider: %d", code)
	}
	var acc store.Account
	// the add flow sends no label: the backend names the account itself
	var unnamed store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "protocol": "local-llm", "settings": map[string]any{"model": "tiny:model"}}, &unnamed)
	if unnamed.Label != "Local model" {
		t.Fatalf("default label: %q", unnamed.Label)
	}
	e.must("DELETE", "/accounts/"+unnamed.ID, nil, nil)
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "protocol": "local-llm", "label": "Local", "settings": map[string]any{"model": "tiny:model"}}, &acc)
	if acc.Protocol != "local-llm" || len(acc.Nodes) != 1 || acc.Nodes[0].Status != "ready" || !strings.Contains(string(acc.Settings), "tiny:model") {
		t.Fatalf("account: %+v", acc)
	}
	var s2 struct {
		AccountID *string `json:"account_id"`
		Model     string
	}
	e.must("GET", "/local-model", nil, &s2)
	if s2.AccountID == nil || s2.Model != "tiny:model" {
		t.Fatalf("status: %+v", s2)
	}
}

func TestAgyProviderAndAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var ps []struct {
		ID      string
		Name    string
		Methods []struct{ ID string }
		Efforts []struct{ ID string }
	}
	e.must("GET", "/providers", nil, &ps)
	found := false
	for _, p := range ps {
		if p.ID == "agy" {
			found = p.Name == "Google Antigravity" && len(p.Methods) == 1 && p.Methods[0].ID == "login" && len(p.Efforts) == 7
		}
	}
	if !found {
		t.Fatalf("agy missing from the catalog: %+v", ps)
	}
	var acc struct{ ID, Provider, Protocol, Command string }
	e.must("POST", "/accounts", map[string]any{"provider": "agy", "label": "Google · personal"}, &acc)
	if acc.Protocol != "agy-cli" || acc.Command != "agy" {
		t.Fatalf("account %+v", acc)
	}
	var d struct{ Model string }
	if code := e.do("PUT", "/providers/agy/defaults", map[string]any{"kind": "agent", "effort": "xhigh"}, &d); code != 200 {
		t.Fatalf("defaults %d", code)
	}
}

func TestGrokProviderAndAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var ps []struct {
		ID      string
		Name    string
		Methods []struct{ ID string }
		Efforts []struct{ ID string }
	}
	e.must("GET", "/providers", nil, &ps)
	found := false
	for _, p := range ps {
		if p.ID == "grok" {
			found = p.Name == "Grok Build" && len(p.Methods) == 2 && p.Methods[0].ID == "build" && len(p.Efforts) == 4
		}
	}
	if !found {
		t.Fatalf("grok missing from the catalog: %+v", ps)
	}
	var acc struct{ ID, Provider, Protocol, Command string }
	e.must("POST", "/accounts", map[string]any{"provider": "grok", "label": "xAI · personal"}, &acc)
	if acc.Protocol != "grok-cli" || acc.Command != "grok" {
		t.Fatalf("account %+v", acc)
	}
	// the Litter box lists the account; without a working meter it says why instead of showing numbers
	var usage []struct {
		AccountID string `json:"account_id"`
		Provider  string
		Windows   []struct{ Window string }
	}
	e.must("GET", "/usage", nil, &usage)
	row := false
	for _, u := range usage {
		if u.AccountID == acc.ID {
			row = len(u.Windows) == 0
		}
	}
	if !row {
		t.Fatalf("grok account missing from the usage list: %+v", usage)
	}
	var d struct{ Model string }
	if code := e.do("PUT", "/providers/grok/defaults", map[string]any{"kind": "agent", "effort": "high"}, &d); code != 200 {
		t.Fatalf("defaults %d", code)
	}
}

func TestProviderInstall(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var ran [][]string
	started, release := make(chan struct{}), make(chan struct{})
	e := newEnvOpts(t, envOpts{installRunner: func(ctx context.Context, argv []string) ([]byte, error) {
		mu.Lock()
		ran = append(ran, argv)
		mu.Unlock()
		switch argv[len(argv)-1] {
		case "claude-code":
			return []byte("Error: boom"), errors.New("exit status 1")
		case "gh": // copilot: block until released
			close(started)
			<-release
		}
		return []byte("==> Installed"), nil
	}})
	var res struct {
		OK       bool
		Output   string
		Error    string
		Provider struct{ ID string }
	}
	e.must("POST", "/providers/grok/install", map[string]any{}, &res)
	if !res.OK || res.Output != "==> Installed" || res.Provider.ID != "grok" {
		t.Fatalf("grok install: %+v", res)
	}
	if got := strings.Join(ran[0], " "); got != "brew install --cask grok-build" {
		t.Fatalf("ran %q", got)
	}
	e.must("POST", "/providers/claude/install", map[string]any{}, &res)
	if res.OK || res.Error == "" || !strings.Contains(res.Output, "boom") {
		t.Fatalf("failing install: %+v", res)
	}
	// agy, the fake provider and unknown ids have no command; a client cannot supply one.
	for _, id := range []string{"agy", "fake", "nope"} {
		if code := e.do("POST", "/providers/"+id+"/install", map[string]any{"command": "rm -rf /"}, nil); code != 400 {
			t.Fatalf("%s: %d", id, code)
		}
	}
	// One install per provider at a time.
	done := make(chan int)
	go func() { done <- e.do("POST", "/providers/copilot/install", map[string]any{}, nil) }()
	<-started
	if code := e.do("POST", "/providers/copilot/install", map[string]any{}, nil); code != 409 {
		t.Fatalf("second install: %d", code)
	}
	close(release)
	if code := <-done; code != 200 {
		t.Fatalf("first install: %d", code)
	}
	if got := strings.Join(ran[len(ran)-1], " "); got != "brew install copilot-cli gh" {
		t.Fatalf("ran %q", got)
	}
}
