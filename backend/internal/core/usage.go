package core

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// usageState is the live-usage bookkeeping of a Manager.
type usageState struct {
	liveUsage sync.Map // accountID → true once a live reading succeeded (cost accounting is then skipped)
	usageErrs sync.Map // accountID → last error text ("" = fine)
	balMu     sync.Mutex
	balKey    string         // fingerprint of the last published suggestion set
	firstPoll sync.WaitGroup // done once the poller's first refresh at start is over (tests wait on it)
}

func (m *Manager) refreshAllUsage() {
	accs, err := m.DB.ListAccounts(m.ctx)
	if err != nil {
		return
	}
	var copilots []string
	for _, a := range accs {
		if a.Provider == "copilot" {
			copilots = append(copilots, a.ID)
		}
	}
	m.maybeRefreshCopilotModels(copilots)
	var agys []string
	for _, a := range accs {
		if a.Provider == "agy" {
			agys = append(agys, a.ID)
		}
	}
	m.maybeRefreshAgyModels(agys)
	var groks []string
	for _, a := range accs {
		if a.Provider == "grok" {
			groks = append(groks, a.ID)
		}
	}
	m.maybeRefreshGrokModels(groks)
	for _, a := range accs {
		m.pollAccountUsage(a)
	}
}

// pollAccountUsage refreshes the live meter of one account and records the outcome.
func (m *Manager) pollAccountUsage(a store.Account) {
	var err error
	switch a.Provider {
	case "claude":
		err = m.RefreshClaudeUsage(m.ctx, a.ID)
	case "copilot":
		err = m.RefreshCopilotUsage(m.ctx, a.ID)
	case "agy":
		err = m.RefreshAgyUsage(m.ctx, a.ID)
	case "grok":
		err = m.RefreshGrokUsage(m.ctx, a.ID)
	default:
		return
	}
	m.noteUsage(a, err)
}

// refreshAfterLogin probes a just-signed-in account at once instead of waiting for the next 2-minute tick: the
// first probe, made while it was still signed out, left "meter unavailable" and an empty model list. It lifts the
// model-list throttle for the account's provider, then refreshes the list and the meter.
func (m *Manager) refreshAfterLogin(accountID string) {
	a, err := m.DB.GetAccount(m.ctx, accountID)
	if err != nil {
		return
	}
	switch a.Provider {
	case "copilot":
		copilotMu.Lock()
		copilotModelsAt = time.Time{}
		copilotMu.Unlock()
		m.maybeRefreshCopilotModels([]string{a.ID})
	case "agy":
		agyMu.Lock()
		agyModelsAt = time.Time{}
		agyMu.Unlock()
		m.maybeRefreshAgyModels([]string{a.ID})
	case "grok":
		grokMu.Lock()
		grokModelsAt = time.Time{}
		grokMu.Unlock()
		m.maybeRefreshGrokModels([]string{a.ID})
	}
	m.pollAccountUsage(a)
}

// UsageError is why the live meter of an account is unavailable ("" when it works).
func (m *Manager) UsageError(accountID string) string {
	v, _ := m.usageErrs.Load(accountID)
	s, _ := v.(string)
	return s
}

// noteUsage records the outcome of a usage refresh and logs when it changes.
func (m *Manager) noteUsage(a store.Account, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if old, _ := m.usageErrs.Load(a.ID); old != msg || (err == nil && old == nil) {
		if err != nil {
			slog.Warn("usage meter unavailable", "provider", a.Provider, "account", a.Label, "err", msg)
		} else {
			slog.Info("usage meter working", "provider", a.Provider, "account", a.Label)
		}
	}
	m.usageErrs.Store(a.ID, msg)
}

// usagePoller keeps the usage meters (Claude, Copilot, Antigravity, Grok) and the Copilot, agy and Grok model lists fresh.
func (m *Manager) usagePoller() {
	t := time.NewTicker(2 * time.Minute)
	defer t.Stop()
	m.refreshAllUsage()
	m.firstPoll.Done()
	m.pruneTurnUsage()
	m.pruneForwards()
	prune := time.NewTicker(24 * time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-prune.C:
			m.pruneTurnUsage()
			m.pruneForwards()
		case <-t.C:
			m.refreshAllUsage()
		}
	}
}

// WaitFirstUsagePollForTest waits until the usage poller's refresh at start is over: accounts a test creates
// afterwards are not refreshed (and given a meter error) until the next 2-minute tick.
func (m *Manager) WaitFirstUsagePollForTest() { m.firstPoll.Wait() }

// pruneTurnUsage drops token rows older than 90 days.
func (m *Manager) pruneTurnUsage() {
	if _, err := m.DB.PruneTurnUsage(m.ctx, store.Now()-90*24*3600*1000); err != nil {
		slog.Warn("prune turn_usage", "err", err)
	}
}
