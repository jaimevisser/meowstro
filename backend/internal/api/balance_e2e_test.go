package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Two providers (claude, copilot) that both run the scripted Fake adapter: cross-provider balancing end to end.
func TestBalancingSuggestionsAndCrossProviderSwitch(t *testing.T) {
	t.Parallel()
	// the Copilot account serves Claude Haiku 4.5 under its own id (list as the Copilot CLI reports it)
	e := newEnvSeed(t, auth.Config{}, func(db *store.DB) {
		db.SetSetting(context.Background(), "copilot_models", `[{"id":"claude-haiku-4.5","name":"Haiku 4.5"},{"id":"gpt-5","name":"GPT-5"}]`)
	})
	// the poller's refresh at start must not see the accounts below: it would give their (fake) meters an error
	e.m.WaitFirstUsagePollForTest()
	ctx := context.Background()
	mk := func(provider, label string) store.Account {
		a, err := e.m.DB.CreateAccount(ctx, store.Account{Provider: provider, Protocol: "fake", Label: label, Command: "true"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.m.DB.SetAccountNode(ctx, a.ID, e.m.NodeID, t.TempDir(), "ready"); err != nil {
			t.Fatal(err)
		}
		return a
	}
	cl1, cl2, co := mk("claude", "claude-1"), mk("claude", "claude-2"), mk("copilot", "copilot-1")
	now := store.Now()
	put := func(a store.Account, w string, used float64, resets int64) {
		if err := e.m.DB.PutUsage(ctx, a.ID, w, used, 100, resets); err != nil {
			t.Fatal(err)
		}
	}
	put(cl1, "5h", 97, now+3600_000)
	put(cl1, "week", 20, now+100*3600_000)
	put(cl2, "5h", 99, now+3600_000) // exhausted too: not a target
	put(co, "month", 10, now+300*3600_000)

	e.m.Bus.Publish("usage.updated", "", "", events.UsageUpdated{AccountID: cl1.ID}) // what a meter refresh does

	spawn := func(name, parent, model string, acc store.Account) store.Agent {
		body := map[string]any{"kind": "agent", "name": name, "account_id": acc.ID, "settings": map[string]any{"model": model, "effort": "high"}}
		if parent != "" {
			body["parent_id"] = parent
		}
		var a store.Agent
		e.must("POST", "/agents", body, &a)
		return a
	}
	pv := spawn("Whiskers", "", "", cl2)
	_ = pv
	hk := spawn("Haiku", "", "haiku", cl1)
	op := spawn("Opus", "", "opus", cl1)
	plain := spawn("Plain", "", "", cl1)
	for _, a := range []store.Agent{hk, op, plain} {
		id := a.ID
		eventually(t, a.Name+" idle", func() bool {
			var cur store.Agent
			e.must("GET", "/agents/"+id, nil, &cur)
			return cur.Status == "idle"
		})
	}

	// only the Haiku cat has a target: Copilot serves it as claude-haiku-4.5; Opus has no equivalent, Plain has no model
	var sg []core.Suggestion
	e.must("GET", "/usage/suggestions", nil, &sg)
	var got *core.Suggestion
	for i := range sg {
		if sg[i].AgentID == op.ID || sg[i].AgentID == plain.ID {
			t.Fatalf("unexpected suggestion %+v", sg[i])
		}
		if sg[i].AgentID == hk.ID {
			got = &sg[i]
		}
	}
	if got == nil || got.ToAccountID != co.ID || got.ToProvider != "copilot" || got.ToModel != "claude-haiku-4.5" || got.FromAccountID != cl1.ID ||
		got.FromPercent != 97 || !strings.Contains(got.Reason, "Model haiku → claude-haiku-4.5") {
		t.Fatalf("suggestions %+v", sg)
	}
	var ex struct {
		Suggestions []core.Suggestion
		Skipped     []core.Skipped
	}
	e.must("GET", "/usage/suggestions?explain=1", nil, &ex)
	if len(ex.Suggestions) != len(sg) {
		t.Fatalf("explain %+v", ex)
	}

	// the set change is announced once (debounced recompute)
	eventually(t, "usage.suggestions event", func() bool {
		evs, _ := e.m.DB.ListEvents(ctx, 0, 1000)
		for _, ev := range evs {
			if ev.Type == "usage.suggestions" {
				return true
			}
		}
		return false
	})

	// a working cat gets none
	e.must("POST", "/agents/"+plain.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"w\",\"command\":\"sleep 1\"}"}, nil)

	// keep_model refuses a model the target does not serve, and nothing changes
	if c := e.do("PATCH", "/agents/"+op.ID, map[string]any{"account_id": co.ID, "keep_model": true}, nil); c != 400 {
		t.Fatalf("opus keep_model: %d", c)
	}
	var cur store.Agent
	e.must("GET", "/agents/"+op.ID, nil, &cur)
	if cur.AccountID != cl1.ID || !strings.Contains(string(cur.Settings), `"model":"opus"`) {
		t.Fatalf("opus changed: %+v", cur)
	}

	// the move: model id mapped, effort dropped (Copilot knows it, so kept), new session, note in the transcript
	e.must("PATCH", "/agents/"+hk.ID, map[string]any{"account_id": co.ID, "keep_model": true}, &cur)
	if cur.AccountID != co.ID || !strings.Contains(string(cur.Settings), `"model":"claude-haiku-4.5"`) {
		t.Fatalf("haiku after move: %+v", cur)
	}
	if tr := e.transcript(hk.ID); !strings.Contains(tr, "Switched from claude-1 (claude) to copilot-1 (copilot). Model haiku → claude-haiku-4.5.") {
		t.Fatalf("note missing: %s", tr)
	}
	var sessions int
	if err := e.m.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM session WHERE agent_id=? AND recap_pending=1`, hk.ID).Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("expected one new session with a recap pending: %d %v", sessions, err)
	}

	// without keep_model an unservable model is reset, as before
	e.must("PATCH", "/agents/"+op.ID, map[string]any{"account_id": co.ID}, &cur)
	if strings.Contains(string(cur.Settings), `"model"`) {
		t.Fatalf("model not reset: %s", cur.Settings)
	}

	// settings
	var cfg core.BalanceConfig
	e.must("GET", "/settings/balance", nil, &cfg)
	if cfg != core.DefaultBalanceConfig() {
		t.Fatalf("defaults %+v", cfg)
	}
	if c := e.do("PUT", "/settings/balance", map[string]any{"near_pct": 99}, nil); c != 400 {
		t.Fatalf("invalid config: %d", c)
	}
	e.must("PUT", "/settings/balance", map[string]any{"exhausted_pct": 98, "near_pct": 96}, &cfg)
	if cfg.ExhaustedPct != 98 || cfg.NearPct != 96 || cfg.HorizonHours != 6 {
		t.Fatalf("saved %+v", cfg)
	}
	time.Sleep(10 * time.Millisecond)
}

func TestBalancingMCPTools(t *testing.T) {
	t.Parallel()
	e := newEnvSeed(t, auth.Config{}, func(db *store.DB) {
		db.SetSetting(context.Background(), "copilot_models", `[{"id":"claude-haiku-4.5","name":"Haiku 4.5"}]`)
	})
	// the poller's refresh at start must not see the accounts below: it would give their (fake) meters an error
	e.m.WaitFirstUsagePollForTest()
	ctx := context.Background()
	mk := func(provider, label string) store.Account {
		a, _ := e.m.DB.CreateAccount(ctx, store.Account{Provider: provider, Protocol: "fake", Label: label, Command: "true"})
		e.m.DB.SetAccountNode(ctx, a.ID, e.m.NodeID, t.TempDir(), "ready")
		return a
	}
	cl, co := mk("claude", "cl"), mk("copilot", "co")
	now := store.Now()
	e.m.DB.PutUsage(ctx, cl.ID, "5h", 98, 100, now+3600_000)
	e.m.DB.PutUsage(ctx, co.ID, "month", 5, 100, now+300*3600_000)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p"}, &proj)
	var pv, mine, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": cl.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"name": "Mine", "account_id": cl.ID, "parent_id": pv.ID, "settings": map[string]any{"model": "haiku"}}, &mine)
	e.must("POST", "/agents", map[string]any{"name": "Other", "account_id": cl.ID, "settings": map[string]any{"model": "haiku"}}, &other)
	for _, id := range []string{pv.ID, mine.ID, other.ID} {
		id := id
		eventually(t, "idle", func() bool {
			var a store.Agent
			e.must("GET", "/agents/"+id, nil, &a)
			return a.Status == "idle"
		})
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool usage_suggestions {}"}, nil)
	eventually(t, "own kitten suggested only", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "Mine") && strings.Contains(tr, "claude-haiku-4.5") && !strings.Contains(tr, "Other")
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool switch_account {"agent":"Other","account":"co"}`}, nil)
	eventually(t, "not own kitten refused", func() bool { return strings.Contains(e.transcript(pv.ID), "was not spawned by you") })
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool switch_account {"agent":"Mine","account":"co"}`}, nil)
	eventually(t, "switched", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+mine.ID, nil, &a)
		return a.AccountID == co.ID && strings.Contains(string(a.Settings), "claude-haiku-4.5")
	})
	var o store.Agent
	e.must("GET", "/agents/"+other.ID, nil, &o)
	if o.AccountID != cl.ID {
		t.Fatal("someone else's kitten moved")
	}
}

// POST /agents without account_id picks the account whose shortest window resets first among those with room; an
// explicit account is used as given. The choice is in the response and in a purr feed item.
func TestSpawnPicksAccountAutomatically(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.m.WaitFirstUsagePollForTest()
	ctx := context.Background()
	mk := func(label string) store.Account {
		a, err := e.m.DB.CreateAccount(ctx, store.Account{Provider: "claude", Protocol: "fake", Label: label, Command: "true"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.m.DB.SetAccountNode(ctx, a.ID, e.m.NodeID, t.TempDir(), "ready"); err != nil {
			t.Fatal(err)
		}
		return a
	}
	late, soon, full := mk("late"), mk("soon"), mk("full")
	now := store.Now()
	put := func(a store.Account, used float64, resets int64) {
		if err := e.m.DB.PutUsage(ctx, a.ID, "5h", used, 100, resets); err != nil {
			t.Fatal(err)
		}
	}
	put(late, 10, now+4*3600_000)
	put(soon, 50, now+1*3600_000)
	put(full, 96, now+30*60_000) // resets first but is nearly spent

	var a store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Auto"}, &a)
	if a.AccountID != soon.ID || a.AccountChoice == nil || a.AccountChoice.AccountID != soon.ID || !strings.Contains(a.AccountChoice.Reason, "soon") {
		t.Fatalf("auto pick: %+v", a)
	}
	items, _ := e.m.DB.ListFeed(ctx, "open")
	found := false
	for _, f := range items {
		if f.AgentID == a.ID && f.Kind == "purr" && strings.Contains(f.Body, a.AccountChoice.Reason) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no purr feed item with the reason: %+v", items)
	}

	var b store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Pinned", "account_id": late.ID}, &b)
	if b.AccountID != late.ID || b.AccountChoice != nil {
		t.Fatalf("explicit account changed: %+v", b)
	}
}
