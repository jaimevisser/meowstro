package core

import (
	"context"
	"encoding/json"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const balanceKey = "balance.config" // node-local (not in store.SyncedSettingKeys)

// BalanceConfig returns the thresholds (defaults for unset fields).
func (m *Manager) BalanceConfig(ctx context.Context) BalanceConfig {
	c := DefaultBalanceConfig()
	if raw, err := m.DB.GetSetting(ctx, balanceKey); err == nil {
		_ = json.Unmarshal([]byte(raw), &c)
	}
	if c.Validate() != nil {
		return DefaultBalanceConfig()
	}
	return c
}

// SetBalanceConfig validates and stores the thresholds, then recomputes.
func (m *Manager) SetBalanceConfig(ctx context.Context, c BalanceConfig) error {
	if err := c.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	if err := m.DB.SetSetting(ctx, balanceKey, string(b)); err != nil {
		return err
	}
	go m.recomputeSuggestions()
	return nil
}

// balSnapshot is the accounts and stored meters as the ranking sees them.
func (m *Manager) balSnapshot(ctx context.Context) ([]BalAccount, []store.Usage, error) {
	accs, err := m.DB.ListAccounts(ctx)
	if err != nil {
		return nil, nil, err
	}
	usage, err := m.DB.ListUsage(ctx)
	if err != nil {
		return nil, nil, err
	}
	for i := range usage {
		usage[i].Error = m.UsageError(usage[i].AccountID)
	}
	models := map[string][]string{}
	for _, p := range m.Providers() {
		for _, x := range p.Models {
			if x.ID != "" {
				models[p.ID] = append(models[p.ID], x.ID)
			}
		}
	}
	var ba []BalAccount
	for _, a := range accs {
		ready := false
		for _, n := range a.Nodes {
			if n.NodeID == m.NodeID && n.Status == "ready" {
				ready = true
			}
		}
		if ready && (notAHarness(a) != nil) {
			ready = false
		}
		if ready {
			if _, err := provider.ForProtocol(a.Protocol); err != nil {
				ready = false
			}
		}
		ba = append(ba, BalAccount{ID: a.ID, Label: a.Label, Provider: a.Provider, Ready: ready, Models: models[a.Provider]})
	}
	return ba, usage, nil
}

// PickAccount chooses the account for a new cat when none was named (see PickSpawnAccount).
func (m *Manager) PickAccount(ctx context.Context, wantProvider, wantModel string) (SpawnChoice, error) {
	ba, usage, err := m.balSnapshot(ctx)
	if err != nil {
		return SpawnChoice{}, err
	}
	c, ok := PickSpawnAccount(store.Now(), m.BalanceConfig(ctx), ba, usage, wantProvider, wantModel)
	if !ok {
		if wantModel != "" {
			return c, badf("no ready provider account on this node serves model %q", wantModel)
		}
		return c, badf("no ready provider account on this node; add one in Settings")
	}
	return c, nil
}

// UsageSuggestions computes the suggestions now from the stored meters (no provider call). parent limits it to the
// cats spawned by that agent ("" = all cats).
func (m *Manager) UsageSuggestions(ctx context.Context, parent string) ([]Suggestion, []Skipped, error) {
	ba, usage, err := m.balSnapshot(ctx)
	if err != nil {
		return nil, nil, err
	}
	agents, err := m.DB.ListAgents(ctx, "", "", false)
	if err != nil {
		return nil, nil, err
	}
	var cats []BalCat
	for _, a := range agents {
		if parent != "" && a.ParentID != parent {
			continue
		}
		cats = append(cats, BalCat{ID: a.ID, Name: a.Name, AccountID: a.AccountID, Status: a.Status, Replica: a.Replica,
			Model: strings.TrimSuffix(m.AgentModel(ctx, a).Model, "[1m]")})
	}
	s, sk := Suggest(store.Now(), m.BalanceConfig(ctx), ba, usage, cats)
	return s, sk, nil
}

// balanceLoop recomputes the suggestions (debounced) when a meter or a cat changed and publishes usage.suggestions
// only when the set differs from the last published one.
func (m *Manager) balanceLoop() {
	ch, cancel := m.Bus.Subscribe()
	defer cancel()
	m.recomputeSuggestions()
	var timer *time.Timer
	var fire <-chan time.Time
	for {
		select {
		case <-m.ctx.Done():
			return
		case e := <-ch:
			if (e.Type == "usage.updated" || e.Type == "agent.updated" || e.Type == "agent.created" || e.Type == "account.updated") && fire == nil {
				timer = time.NewTimer(5 * time.Second)
				fire = timer.C
			}
		case <-fire:
			fire = nil
			m.recomputeSuggestions()
		}
	}
}

func (m *Manager) recomputeSuggestions() {
	s, _, err := m.UsageSuggestions(m.ctx, "")
	if err != nil {
		return
	}
	var b strings.Builder
	for _, x := range s {
		b.WriteString(x.AgentID + ">" + x.ToAccountID + ";")
	}
	m.balMu.Lock()
	changed := m.balKey != b.String()
	m.balKey = b.String()
	m.balMu.Unlock()
	if changed {
		m.Bus.Publish("usage.suggestions", "", "", events.UsageSuggestions{Count: len(s)})
	}
}
