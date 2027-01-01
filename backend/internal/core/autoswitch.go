package core

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Automatic account switch on a usage limit (docs/providers.md#usage-limits). A turn whose error the provider
// adapter classifies as an account limit (provider.DetectLimit, failure reason "account_limit") does not fail the
// cat: the account is recorded as limited until its reset, the cat moves to the best other account (PickSwitchAccount,
// the spawn ranking) through SwitchAccountKeep and the turn runs again there. At most one automatic switch per turn:
// a retried turn that hits a limit again waits. With no account that has room the cat waits ("waiting", status text
// LimitStatusPrefix…) and the turn runs again, on its own account, when that account's limit resets.

const (
	// limitKeyPrefix + account id: node-local setting, unix ms until which the account is at its usage limit.
	limitKeyPrefix = "accounts.limited."
	// LimitStatusPrefix starts the status text of a cat that waits for an account limit to reset.
	LimitStatusPrefix = "Account limit: "
	// FailAccountLimit is the failure reason of a turn stopped by an account usage limit.
	FailAccountLimit = "account_limit"
)

// limitUnknownWait is how long an account counts as limited when neither the provider nor its meter says when the
// limit resets, and the shortest wait before a retry (a reset already in the past must not retry in a loop).
const limitUnknownWait = 30 * time.Minute

// limitHit is a turn stopped by an account usage limit (runTurn's result; nil for any other end).
type limitHit struct {
	acc store.Account
	lim provider.Limit
}

// limitedUntil is when the account's recorded limit resets (unix ms); 0 when it is not limited now. An expired
// record is deleted on read.
func (m *Manager) limitedUntil(ctx context.Context, accountID string) int64 {
	v, err := m.DB.GetSetting(ctx, limitKeyPrefix+accountID)
	if err != nil {
		return 0
	}
	until, _ := strconv.ParseInt(v, 10, 64)
	if until <= m.clk.Now().UnixMilli() {
		// reset passed (or unreadable): drop the record so the settings do not pile up
		if err := m.DB.DeleteSetting(ctx, limitKeyPrefix+accountID); err != nil {
			slog.Warn("prune account limit", "account", accountID, "err", err)
		}
		return 0
	}
	return until
}

// markLimited records the account as limited and returns until when (unix ms): the provider's reset, else the
// account meter's next reset, else limitUnknownWait from now; never sooner than limitUnknownWait's floor.
func (m *Manager) markLimited(ctx context.Context, accountID string, l provider.Limit) int64 {
	now := m.clk.Now().UnixMilli()
	until := l.ResetsAt
	if until <= now {
		until = 0
		if us, err := m.DB.ListUsage(ctx); err == nil {
			for _, u := range us {
				if u.AccountID != accountID {
					continue
				}
				for _, w := range u.Windows {
					if w.ResetsAt > now && (until == 0 || w.ResetsAt < until) && w.Percent >= 90 {
						until = w.ResetsAt
					}
				}
			}
		}
	}
	if floor := now + limitUnknownWait.Milliseconds(); until == 0 {
		until = floor
	} else if until < now+time.Minute.Milliseconds() {
		until = now + time.Minute.Milliseconds()
	}
	if err := m.DB.SetSetting(ctx, limitKeyPrefix+accountID, strconv.FormatInt(until, 10)); err != nil {
		slog.Warn("record account limit", "account", accountID, "err", err)
	}
	return until
}

// clockText is a reset time for people: "20:40" today, else "Jan 5 09:00" (node local time).
func (m *Manager) clockText(ms int64) string {
	t := time.UnixMilli(ms).In(time.Local)
	now := m.clk.Now().In(time.Local)
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// pickLimitSwitch is the account the cat moves to, if any has room (PickSwitchAccount over the node's snapshot).
func (m *Manager) pickLimitSwitch(ctx context.Context, a store.Agent, from store.Account) (SpawnChoice, bool) {
	ba, usage, err := m.balSnapshot(ctx)
	if err != nil {
		return SpawnChoice{}, false
	}
	limited := map[string]bool{}
	var self BalAccount
	for _, x := range ba {
		if x.ID == from.ID {
			self = x
		} else if m.limitedUntil(ctx, x.ID) > 0 {
			limited[x.ID] = true
		}
	}
	if self.ID == "" {
		self = BalAccount{ID: from.ID, Label: from.Label, Provider: from.Provider}
	}
	model := strings.TrimSuffix(m.AgentModel(ctx, a).Model, "[1m]")
	if agentSetting(a, "model") == "" {
		model = "" // the provider default: every account of the provider serves it
	}
	return PickSwitchAccount(m.clk.Now().UnixMilli(), m.BalanceConfig(ctx), ba, usage, self, model, limited)
}

// onAccountLimit handles a turn stopped by an account limit. held is the turn's input, run again after a switch or
// when the limit resets; switched says the turn already was an automatic switch's retry (no second switch).
func (m *Manager) onAccountLimit(agentID string, r *runner, hit limitHit, held queuedPrompt, switched bool) {
	ctx := m.ctx
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil || a.EndedAt != 0 {
		return
	}
	until := m.markLimited(ctx, hit.acc.ID, hit.lim)
	resets := m.clockText(until)
	m.SystemNote(ctx, a, "Error ("+FailAccountLimit+"): "+truncate(hit.lim.Text, 2000))
	if !m.BalanceConfig(ctx).AutoSwitch {
		m.setStatus(a, "failed", truncate(fmt.Sprintf("%s%s hit its usage limit, resets %s", LimitStatusPrefix, hit.acc.Label, resets), 200))
		return
	}
	if !switched {
		if c, ok := m.pickLimitSwitch(ctx, a, hit.acc); ok {
			to, _ := m.DB.GetAccount(ctx, c.AccountID)
			m.setStatus(a, "idle", "switching account") // SwitchAccount refuses a "working" cat; the loop still runs (loopBusy)
			if err := m.SwitchAccountKeep(ctx, a.ID, c.AccountID, false); err == nil {
				line := fmt.Sprintf("Switched from %s to %s: %s hit its usage limit, resets %s.", hit.acc.Label, to.Label, hit.acc.Label, resets)
				m.tellLimit(ctx, a, a.Name+": switched from "+hit.acc.Label+" to "+to.Label, line+" "+c.Reason, line, false) // SwitchAccountKeep wrote the transcript line
				held.text = fmt.Sprintf("[meowstro notification] Your last turn stopped because account %s hit its usage limit; you now run on %s. Carry on with it:\n\n%s", hit.acc.Label, to.Label, held.text)
				held.switched = true
				r.mu.Lock()
				r.queue = append([]queuedPrompt{held}, r.queue...)
				r.mu.Unlock()
				return
			}
			slog.Warn("automatic account switch", "agent", a.ID, "to", c.AccountID, "err", err)
		}
	}
	// nothing to move to (or this was the retry already): wait for the reset, then run the turn again
	why := "no other account has room"
	if switched {
		why = "already switched once for this turn"
	}
	status := fmt.Sprintf("%s%s resets %s; %s", LimitStatusPrefix, hit.acc.Label, resets, why)
	a, _ = m.DB.GetAgent(ctx, agentID)
	m.setStatus(a, "waiting", truncate(status, 200))
	line := fmt.Sprintf("%s hit its usage limit and %s: %s waits and carries on at %s.", hit.acc.Label, why, a.Name, resets)
	m.tellLimit(ctx, a, a.Name+" waits for "+hit.acc.Label+" (resets "+resets+")", line, line, true)
	held.switched = false // after the reset the turn may switch again
	held.text = fmt.Sprintf("[meowstro notification] Your last turn stopped because account %s hit its usage limit; it has reset now. Carry on with it:\n\n%s", hit.acc.Label, stripLimitPrefix(held.text))
	r.mu.Lock()
	r.held = append(r.held, held)
	if r.holdTimer != nil {
		r.holdTimer.Stop()
	}
	r.holdTimer = m.clk.AfterFunc(time.Duration(until-m.clk.Now().UnixMilli())*time.Millisecond, func() { m.resumeHeld(agentID, r) })
	r.mu.Unlock()
}

// stripLimitPrefix drops an earlier limit notification from a held turn's text, so a turn that waits twice does not
// carry two.
func stripLimitPrefix(s string) string {
	const p = "[meowstro notification] Your last turn stopped because account "
	for strings.HasPrefix(s, p) {
		_, rest, ok := strings.Cut(s, ":\n\n")
		if !ok {
			break
		}
		s = rest
	}
	return s
}

// tellLimit writes the transcript line, a purr on the cat and pokes its Purrvisor (NotifyParent, kind "done": the
// cat is not stuck, but its supervisor should know it moved or waits).
func (m *Manager) tellLimit(ctx context.Context, a store.Agent, title, body, note string, transcript bool) {
	if transcript {
		m.SystemNote(ctx, a, note)
	}
	if _, err := m.PostFeed(ctx, FeedSpec{AgentID: a.ID, Kind: "purr", Title: title, Body: body}); err != nil {
		slog.Warn("account limit purr", "agent", a.ID, "err", err)
	}
	m.NotifyParent(ctx, a, "done", note)
}

// resumeHeld runs the turns held for an account limit again (the limit's reset time came).
func (m *Manager) resumeHeld(agentID string, r *runner) {
	r.mu.Lock()
	held := r.held
	r.held, r.holdTimer = nil, nil
	r.mu.Unlock()
	if len(held) == 0 || m.ctx.Err() != nil {
		return
	}
	a, err := m.DB.GetAgent(m.ctx, agentID)
	if err != nil || a.EndedAt != 0 {
		return
	}
	if limitWaiting(a) {
		m.setStatus(a, "idle", "")
	}
	for _, q := range held {
		m.enqueuePrompt(agentID, q)
	}
}

// dropHeld forgets turns held for an account limit (Cancel).
func (r *runner) dropHeld() {
	if r.holdTimer != nil {
		r.holdTimer.Stop()
	}
	r.held, r.holdTimer = nil, nil
}

// HeldTurnsForTest is how many turns wait for an account limit's reset.
func (m *Manager) HeldTurnsForTest(agentID string) int {
	r := m.runnerFor(agentID)
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.held)
}
