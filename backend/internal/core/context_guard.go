package core

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The context guard keeps kitten contexts small without a Purrvisor resetting them by hand. When the turn loop is
// about to start a turn for a kitten (kind "agent", never a Purrvisor) whose last known context (Agent.ContextTokens,
// the same source as list_agents' reuse field) is above ContextGuardKey tokens, it first resets the context:
//
//   - the prompt starts new work (a prompt that opens an assignment, or a work queue dispatch): a new session whose
//     first turn carries the recap of the earlier conversation (the account-switch recap, session.recap_pending);
//   - otherwise: a /compact turn of its own (a provider that cannot /compact gets the new session instead).
//
// Then the prompt is delivered. The guard runs only between turns, inside the loop (runner.running stays true, so
// loopBusy holds across the reset and the prompt), and the /compact turn sets runner.compact, so no mid-turn
// rider is attached to it (TakeMidTurn). A cancel during the reset drops the held prompt.
const (
	ContextGuardKey           = "agents.context_guard_tokens" // node setting, tokens; 0 = off
	defaultContextGuardTokens = 120_000
)

type guardAction int

const (
	guardNone guardAction = iota
	guardCompact
	guardNew
)

// contextGuardAction decides what the guard does before a turn carrying batch: nothing, a /compact or a new session.
func contextGuardAction(kind, provider string, tokens int64, threshold int, batch []queuedPrompt) guardAction {
	if threshold <= 0 || kind != "agent" || tokens <= int64(threshold) || len(batch) == 0 {
		return guardNone
	}
	newWork := false
	for _, q := range batch {
		if isCompact(q.text) {
			return guardNone // the batch is a /compact already (takeBatch runs it alone)
		}
		newWork = newWork || q.asgID != "" || q.workID != ""
	}
	if newWork || providersWithoutCompact[provider] {
		return guardNew
	}
	return guardCompact
}

// contextGuardThreshold is the ContextGuardKey setting (default defaultContextGuardTokens, 0 = off).
func (m *Manager) contextGuardThreshold(ctx context.Context) int {
	return m.intSetting(ctx, ContextGuardKey, defaultContextGuardTokens)
}

// contextGuardFor reads the cat and decides the guard's action for the next turn (see contextGuardAction).
func (m *Manager) contextGuardFor(ctx context.Context, agentID string, batch []queuedPrompt) (guardAction, store.Agent) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil || a.EndedAt != 0 || a.Kind != "agent" || a.ContextTokens <= 0 {
		return guardNone, a
	}
	th := m.contextGuardThreshold(ctx)
	if th <= 0 || a.ContextTokens <= int64(th) {
		return guardNone, a
	}
	prov := ""
	if acc, err := m.DB.GetAccount(ctx, a.AccountID); err == nil {
		prov = acc.Provider
	}
	return contextGuardAction(a.Kind, prov, a.ContextTokens, th, batch), a
}

// runContextGuard resets the cat's context before the held prompt is delivered. It runs on the turn loop with the
// runner still running; ctx is the cancel context the prompt's turn will use too.
func (m *Manager) runContextGuard(ctx context.Context, a store.Agent, act guardAction) {
	size := fmt.Sprintf("%dk", a.ContextTokens/1000)
	switch act {
	case guardCompact:
		m.runTurn(ctx, a.ID, "/compact", nil, "")
		if ctx.Err() == nil {
			m.SystemNote(context.Background(), a, "Context guard: compacted at "+size+" before this message.")
		}
	case guardNew:
		if _, err := m.DB.CreateRecapSession(ctx, a.ID); err != nil {
			slog.Warn("context guard: new session", "agent", a.ID, "err", err)
			return
		}
		m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{ContextTokens: events.Ptr[int64](0), ContextWindow: events.Ptr[int64](0)})
		m.SystemNote(ctx, a, "Context guard: started a new session at "+size+" before this assignment (it gets a recap of the conversation so far).")
	}
}

// ContextHint is the advice added to a Purrvisor's tool result when its own context is above the guard threshold
// ("" otherwise). Purrvisors are never reset automatically: they decide.
func (m *Manager) ContextHint(ctx context.Context, agentID string) string {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil || a.Kind != "purrvisor" {
		return ""
	}
	th := m.contextGuardThreshold(ctx)
	if th <= 0 || a.ContextTokens <= int64(th) {
		return ""
	}
	return fmt.Sprintf("context %dk: consider compact_self / new_self", a.ContextTokens/1000)
}
