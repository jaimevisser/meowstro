package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel/fakeollama"
	"github.com/jaimevisser/meowstro/backend/internal/provider"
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
	clk := clock.NewFake(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC))
	e := newEnvClock(t, clk)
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
	// the idle stop runs on the node clock: it fires when the clock passes the account's idle_stop_secs
	if err := clk.WaitTimer(time.Second, waitLimit); err != nil {
		t.Fatal(err)
	}
	if s := get(); s.State != "ready" || s.IdleStopInSec != 1 {
		t.Fatalf("before the idle stop: %+v", s)
	}
	clk.Advance(time.Second)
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

// autoSwitchEnv is a node with a Purrvisor and fake accounts (all "claude", so a switch keeps the provider) whose
// homes can be put at their usage limit (provider.FakeLimitFile).
type autoSwitchEnv struct {
	*env
	clk  *clock.Fake
	accs map[string]store.Account
	pv   store.Agent
}

func newAutoSwitchEnv(t *testing.T, labels ...string) *autoSwitchEnv {
	clk := clock.NewFake(time.Now())
	e := newEnvClock(t, clk)
	e.m.WaitFirstUsagePollForTest() // the poller's first refresh must not give these fake meters an error
	ctx := context.Background()
	x := &autoSwitchEnv{env: e, clk: clk, accs: map[string]store.Account{}}
	for _, l := range labels {
		a, err := e.m.DB.CreateAccount(ctx, store.Account{Provider: "claude", Protocol: "fake", Label: l, Command: "true"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.m.DB.SetAccountNode(ctx, a.ID, e.m.NodeID, t.TempDir(), "ready"); err != nil {
			t.Fatal(err)
		}
		a, _ = e.m.DB.GetAccount(ctx, a.ID)
		x.accs[l] = a
	}
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Boss", "account_id": x.accs[labels[len(labels)-1]].ID}, &x.pv)
	return x
}

// limit puts an account at its usage limit with Claude's wording ("" lifts it).
func (x *autoSwitchEnv) limit(label, msg string) {
	x.t.Helper()
	dir := filepath.Join(x.accs[label].Nodes[0].HomePath, ".config")
	if msg == "" {
		os.Remove(filepath.Join(dir, provider.FakeLimitFile))
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		x.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, provider.FakeLimitFile), []byte(msg), 0o644); err != nil {
		x.t.Fatal(err)
	}
}

func (x *autoSwitchEnv) kitten(name, label string) store.Agent {
	var a store.Agent
	x.must("POST", "/agents", map[string]any{"kind": "agent", "name": name, "account_id": x.accs[label].ID, "parent_id": x.pv.ID}, &a)
	x.waitSettled(a.ID)
	return a
}

func (x *autoSwitchEnv) agent(id string) store.Agent {
	a, _ := x.m.DB.GetAgent(context.Background(), id)
	return a
}

func (x *autoSwitchEnv) purr(agentID, title string) bool {
	fs, _ := x.m.DB.ListFeed(context.Background(), "")
	for _, f := range fs {
		if f.AgentID == agentID && f.Kind == "purr" && strings.Contains(f.Title, title) {
			return true
		}
	}
	return false
}

// resetsIn is Claude's limit message with a reset d from the node clock (UTC, minute precision).
func (x *autoSwitchEnv) resetsIn(d time.Duration) string {
	return "You've hit your 5-hour limit · resets " + x.clk.Now().Add(d).UTC().Format("3:04pm") + " (UTC)"
}

// A cat whose account hits its usage limit moves to the other account of the provider and its turn runs there;
// the cat, a purr and its Purrvisor say so.
func TestAutoSwitchOnAccountLimit(t *testing.T) {
	t.Parallel()
	x := newAutoSwitchEnv(t, "claude-a", "claude-b")
	k := x.kitten("Limpy", "claude-a")
	x.limit("claude-a", x.resetsIn(2*time.Hour))

	x.must("POST", "/agents/"+k.ID+"/messages", map[string]string{"text": "say carried on"}, nil)
	x.waitOn("the turn ran again on claude-b", func() bool {
		return x.transcriptHas(k.ID, "carried on") && x.settled(k.ID) && x.agent(k.ID).AccountID == x.accs["claude-b"].ID
	})
	for _, want := range []string{"Error (account_limit): You've hit your 5-hour limit", "Switched from claude-a (claude) to claude-b (claude)."} {
		if !x.transcriptHas(k.ID, want) {
			t.Fatalf("transcript lacks %q:\n%s", want, x.transcript(k.ID))
		}
	}
	if !x.purr(k.ID, "Limpy: switched from claude-a to claude-b") {
		t.Fatal("no purr for the switch")
	}
	x.waitTranscript(x.pv.ID, "Switched from claude-a to claude-b: claude-a hit its usage limit, resets")
	if a := x.agent(k.ID); a.Status != "idle" || strings.Contains(x.transcript(k.ID), "Error: ") {
		t.Fatalf("status %s/%s, transcript:\n%s", a.Status, a.StatusText, x.transcript(k.ID))
	}

	// a second cat on the limited account does not move back onto it: it goes to claude-b at once
	k2 := x.kitten("Second", "claude-b")
	x.must("POST", "/agents/"+k2.ID+"/messages", map[string]string{"text": "say fine"}, nil)
	x.waitDelivered(k2.ID, "fine")
	if x.agent(k2.ID).AccountID != x.accs["claude-b"].ID {
		t.Fatal("a cat on a free account moved")
	}

	// opt-out: the turn fails with the account_limit reason, nothing moves
	// a PUT that leaves auto_switch out keeps it on, and only changes what it sends
	var bc core.BalanceConfig
	x.must("PUT", "/settings/balance", map[string]any{"near_pct": 80}, &bc)
	if !bc.AutoSwitch || bc.NearPct != 80 || bc.ExhaustedPct != 95 {
		t.Fatalf("partial PUT: %+v", bc)
	}
	x.must("PUT", "/settings/balance", map[string]any{"near_pct": 90}, nil)
	x.must("PUT", "/settings/balance", map[string]any{"auto_switch": false}, nil)
	x.limit("claude-b", x.resetsIn(time.Hour))
	x.must("POST", "/agents/"+k2.ID+"/messages", map[string]string{"text": "say nope"}, nil)
	x.waitOn("failed on the limit", func() bool { return x.agent(k2.ID).Status == "failed" && !x.m.LoopBusyForTest(k2.ID) })
	if a := x.agent(k2.ID); a.AccountID != x.accs["claude-b"].ID || !strings.HasPrefix(a.StatusText, core.LimitStatusPrefix+"claude-b hit its usage limit") {
		t.Fatalf("opt-out: %+v", a)
	}
}

// With no account that has room, the cat waits on its own account with the reset time and carries on when the
// limit resets: no switch onto an exhausted account, no flapping.
func TestAutoSwitchNoHeadroomWaits(t *testing.T) {
	t.Parallel()
	x := newAutoSwitchEnv(t, "claude-a", "claude-b")
	ctx := context.Background()
	if err := x.m.DB.PutUsage(ctx, x.accs["claude-b"].ID, "5h", 99, 100, store.Now()+3600_000); err != nil { // exhausted
		t.Fatal(err)
	}
	k := x.kitten("Patient", "claude-a")
	x.limit("claude-a", x.resetsIn(2*time.Hour))
	x.must("POST", "/agents/"+k.ID+"/messages", map[string]string{"text": "say after the reset"}, nil)
	x.waitOn("waiting for the reset", func() bool {
		a := x.agent(k.ID)
		return a.Status == "waiting" && x.m.HeldTurnsForTest(k.ID) == 1 && !x.m.LoopBusyForTest(k.ID)
	})
	a := x.agent(k.ID)
	if a.AccountID != x.accs["claude-a"].ID || !strings.HasPrefix(a.StatusText, core.LimitStatusPrefix+"claude-a resets ") ||
		!strings.Contains(a.StatusText, "no other account has room") || strings.Contains(x.transcript(k.ID), "Switched from") {
		t.Fatalf("waiting cat: %+v\n%s", a, x.transcript(k.ID))
	}
	if !x.purr(k.ID, "Patient waits for claude-a") {
		t.Fatal("no purr for the wait")
	}
	x.waitTranscript(x.pv.ID, "claude-a hit its usage limit and no other account has room")

	// the reset: the held turn runs again on claude-a
	raw, err := x.m.DB.GetSetting(ctx, "accounts.limited."+x.accs["claude-a"].ID)
	if err != nil {
		t.Fatal(err)
	}
	var until int64
	json.Unmarshal([]byte(raw), &until)
	d := time.Duration(until-x.clk.Now().UnixMilli()) * time.Millisecond
	if d < 110*time.Minute || d > 2*time.Hour {
		t.Fatalf("limit recorded until %s from now", d)
	}
	if err := x.clk.WaitTimer(d, 10*time.Second); err != nil {
		t.Fatal("no resume timer:", err)
	}
	x.limit("claude-a", "")
	x.clk.Advance(d)
	x.waitOn("carried on after the reset", func() bool { return x.transcriptHas(k.ID, "after the reset") && x.settled(k.ID) })
	if x.agent(k.ID).AccountID != x.accs["claude-a"].ID || x.m.HeldTurnsForTest(k.ID) != 0 {
		t.Fatalf("after reset: %+v", x.agent(k.ID))
	}
}

// At most one automatic switch per turn: the account it moved to is at its limit too, so the cat waits there and
// never moves back to the first one (still limited).
func TestAutoSwitchOncePerTurn(t *testing.T) {
	t.Parallel()
	x := newAutoSwitchEnv(t, "claude-a", "claude-b", "claude-c")
	k := x.kitten("Hopper", "claude-a")
	x.limit("claude-a", x.resetsIn(3*time.Hour))
	x.limit("claude-b", x.resetsIn(time.Hour))
	x.must("POST", "/agents/"+k.ID+"/messages", map[string]string{"text": "say hop"}, nil)
	x.waitOn("waiting after one switch", func() bool {
		return x.agent(k.ID).Status == "waiting" && x.m.HeldTurnsForTest(k.ID) == 1 && !x.m.LoopBusyForTest(k.ID)
	})
	a := x.agent(k.ID)
	if n := strings.Count(x.transcript(k.ID), "Switched from"); n != 1 || a.AccountID == x.accs["claude-a"].ID ||
		!strings.Contains(a.StatusText, "already switched once") {
		t.Fatalf("%d switches, %+v\n%s", n, a, x.transcript(k.ID))
	}
	// a new message on the limited account may switch again, but never back to a limited one
	x.must("POST", "/agents/"+k.ID+"/messages", map[string]string{"text": "say later"}, nil)
	x.waitOn("moved on to the account with room", func() bool {
		return x.transcriptHas(k.ID, "later") && x.settled(k.ID)
	})
	if got := x.agent(k.ID).AccountID; got != x.accs["claude-c"].ID {
		t.Fatalf("ended on %s, want claude-c", got)
	}
}

// accountOn is the account's row for a node in a node's GET /accounts (nil when there is none).
func accountOn(e *env, accountID, nodeID string) *store.AccountNode {
	e.t.Helper()
	var as []store.Account
	e.must("GET", "/accounts", nil, &as)
	for _, a := range as {
		if a.ID == accountID {
			for _, n := range a.Nodes {
				if n.NodeID == nodeID {
					return &n
				}
			}
		}
	}
	return nil
}

// Login once, slice 1: each node reports an account's readiness on itself (its own CLI and credentials) and the
// rows reach every node. Stays serial: it blocks /mesh/secrets for a while with the process-wide transport override.
func TestAccountReadinessPerNode(t *testing.T) {
	slowTest(t)
	var mu sync.Mutex
	installed := map[string]bool{"claude": true} // B's CLIs
	a := newEnv(t)
	b := newEnvOpts(t, envOpts{lookCLI: func(name string) string {
		mu.Lock()
		defer mu.Unlock()
		if installed[name] {
			return "/opt/bin/" + name
		}
		return ""
	}})
	setCLI := func(name string, on bool) { mu.Lock(); installed[name] = on; mu.Unlock() }
	pairAll(a, b)
	bID := b.m.NodeID
	want := func(e *env, acc, node, readiness, hint string) {
		t.Helper()
		n := accountOn(e, acc, node)
		if n == nil || n.Readiness != readiness || !strings.Contains(n.Hint, hint) || (readiness == "ready") != (n.Hint == "") {
			t.Fatalf("account %s on node %s as seen by %s: want %s (hint %q), got %+v", acc, node, e.m.NodeID, readiness, hint, n)
		}
	}

	// the sealed token cannot reach B yet: its holder's /mesh/secrets fails
	var blocked atomic.Bool
	blocked.Store(true)
	overrideTransport(t, func(next http.RoundTripper) http.RoundTripper {
		return rtFunc(func(r *http.Request) (*http.Response, error) {
			if blocked.Load() && strings.Contains(r.URL.Path, "/mesh/secrets") {
				return &http.Response{StatusCode: 503, Status: "503 blocked", Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			}
			return next.RoundTrip(r)
		})
	})
	var tok, login store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "claude", "label": "Claude token", "token": "sk-test-token"}, &tok)
	a.must("POST", "/accounts", map[string]any{"provider": "grok", "label": "Grok login"}, &login)
	want(a, tok.ID, a.m.NodeID, "ready", "")
	want(a, login.ID, a.m.NodeID, "needs_sign_in", "Not signed in")

	syncBoth(a, b)
	want(b, tok.ID, bID, "token_pending", "has not reached")
	if st := b.syncRun(); st.SecretsMissing != 1 {
		t.Fatalf("secrets_missing on B: %d", st.SecretsMissing)
	}
	want(b, login.ID, bID, "cli_missing", provider.InstallHint("grok"))
	syncBoth(a, b)
	// B's rows sync to A (owned rows), so the app connected to A shows B's readiness too
	want(a, tok.ID, bID, "token_pending", "")
	want(a, login.ID, bID, "cli_missing", "grok CLI is not installed")

	// the token arrives: ready on B, and A learns it
	blocked.Store(false)
	syncBoth(a, b)
	syncBoth(a, b)
	want(b, tok.ID, bID, "ready", "")
	want(a, tok.ID, bID, "ready", "")

	// the CLI goes away and comes back: the next check flips it, without a restart, and the login state returns
	setCLI("claude", false)
	want(b, tok.ID, bID, "cli_missing", provider.InstallHint("claude"))
	var eb struct{ Error struct{ Message string } }
	if code := b.do("POST", "/agents", map[string]any{"kind": "agent", "account_id": tok.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "not logged in on this node") {
		t.Fatalf("spawn on an account whose CLI is missing: %d %+v", code, eb)
	}
	setCLI("claude", true)
	want(b, tok.ID, bID, "ready", "")
	setCLI("grok", true)
	b.must("GET", "/providers", nil, nil) // the provider probe runs the check too
	want(b, login.ID, bID, "needs_sign_in", "Not signed in on")
	syncBoth(a, b)
	want(a, login.ID, bID, "needs_sign_in", "")
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// accountByID is the account in a node's GET /accounts (zero when it is not there).
func accountByID(e *env, id string) store.Account {
	e.t.Helper()
	var as []store.Account
	e.must("GET", "/accounts", nil, &as)
	for _, a := range as {
		if a.ID == id {
			return a
		}
	}
	return store.Account{}
}

// Login once, slice 3: a Claude account runs on the synced setup-token everywhere, and its meter node (the one node
// with a browser login) hands its live usage to the other nodes over GET /mesh/usage/{account_id}.
func TestClaudeMeterNode(t *testing.T) {
	t.Parallel()
	a, b := newEnv(t), newEnv(t)
	pairAll(a, b)
	ctx := context.Background()
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "claude", "label": "Claude token", "token": "sk-test-token"}, &acc)

	// no meter node yet: nobody answers for it
	if code, body := a.peerCall(b, "GET", "/mesh/usage/"+acc.ID, nil); code != 409 {
		t.Fatalf("usage from a node that is not the meter: %d %s", code, body)
	}
	if err := a.m.SetMeterNode(ctx, acc.ID); err != nil {
		t.Fatal(err)
	}
	// a settings edit from the app leaves the meter node alone
	a.must("PATCH", "/accounts/"+acc.ID, map[string]any{"settings": map[string]any{"notify": true}}, nil)
	if got := accountByID(a, acc.ID); got.MeterNodeID != a.m.NodeID {
		t.Fatalf("meter node after a settings edit: %q", got.MeterNodeID)
	}

	// the meter node has no live reading yet: B is told why and keeps no numbers
	var r core.MeterReading
	code, body := a.peerCall(b, "GET", "/mesh/usage/"+acc.ID, nil)
	if code != 200 || json.Unmarshal([]byte(body), &r) != nil || r.Live || r.AccountID != acc.ID {
		t.Fatalf("reading without a live meter: %d %s", code, body)
	}
	// only signed peers may ask
	if code := a.do("GET", "/mesh/usage/"+acc.ID, nil, nil); code != 401 && code != 403 {
		t.Fatalf("unsigned usage call: %d", code)
	}

	syncBoth(a, b)
	if onB := accountByID(b, acc.ID); onB.MeterNodeID != a.m.NodeID {
		t.Fatalf("meter node on B: %q", onB.MeterNodeID)
	}
	if err := b.m.RefreshClaudeUsage(ctx, acc.ID); err == nil || !strings.Contains(err.Error(), "has no reading") {
		t.Fatalf("pull without a live reading: %v", err)
	}

	// A reads its meter: B copies the windows
	resets := store.Now() + 3_600_000
	a.m.DB.PutUsage(ctx, acc.ID, "5h", 42, 100, resets)
	a.m.DB.PutUsage(ctx, acc.ID, "week", 7, 100, 0)
	a.m.SetLiveUsageForTest(acc.ID)
	if err := b.m.RefreshClaudeUsage(ctx, acc.ID); err != nil {
		t.Fatalf("pull from the meter node: %v", err)
	}
	var us []store.Usage
	b.must("GET", "/usage", nil, &us)
	seen := map[string]store.UsageWindow{}
	for _, u := range us {
		if u.AccountID == acc.ID {
			for _, w := range u.Windows {
				seen[w.Window] = w
			}
		}
	}
	if w := seen["5h"]; w.Used != 42 || w.Quota != 100 || w.ResetsAt != resets {
		t.Fatalf("5h window on B: %+v (all %+v)", w, seen)
	}
	if w := seen["week"]; w.Used != 7 {
		t.Fatalf("week window on B: %+v", w)
	}
	// B is not the meter: it does not answer for the account
	if code, _ := b.peerCall(a, "GET", "/mesh/usage/"+acc.ID, nil); code != 409 {
		t.Fatalf("usage from B: %d", code)
	}
}
