package core

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Context reuse guidance thresholds. Deterministic and cheap: no model is consulted.
const (
	ReuseFreshTokens   = 30_000  // below this and under ReuseFreshFraction of the window: fresh
	ReuseFreshFraction = 0.25    //
	ReuseCompactTokens = 100_000 // at or above this, or ReuseCompactFraction of the window: compact
	ReuseCompactFrac   = 0.50    //
	ReuseNewTokens     = 250_000 // at or above this, or ReuseNewFraction of the window: new
	ReuseNewFraction   = 0.75    //
)

// EscalateAfter is how many consecutive failed or interrupted check runs, or consecutive unverified reports
// (send-back rounds), make a Purrvisor re-scope or replace a kitten instead of sending it back again.
const EscalateAfter = 3

// providersWithoutCompact cannot run /compact (Copilot answers "Nothing to compact"): a big context there gets /new.
var providersWithoutCompact = map[string]bool{"copilot": true}

// reuseInput is everything the reuse advice depends on.
type reuseInput struct {
	Tokens, Window int64
	Status         string
	Provider       string
	Dirty          int  // uncommitted files
	Unmerged       int  // files changed against the review base (informational)
	GitUnknown     bool // the worktree state cannot be read: no reset guidance
}

// adviseReuse says what to do with a cat's context before it gets new work: fresh, reuse, compact, new, or
// unknown when the size is not reported. compact/new need the cat to be idle or done with a clean tree (else busy),
// so a context reset never races a running turn or discards uncommitted work.
func adviseReuse(in reuseInput) store.ReuseAdvice {
	if in.Tokens <= 0 {
		return store.ReuseAdvice{Advice: "unknown", Reason: "context size not reported"}
	}
	frac := 0.0
	if in.Window > 0 {
		frac = float64(in.Tokens) / float64(in.Window)
	}
	size := fmt.Sprintf("%dk tokens", in.Tokens/1000)
	if in.Window > 0 {
		size += fmt.Sprintf(" (%d%% of the window)", int(frac*100))
	}
	var advice, reason string
	switch {
	case in.Tokens >= ReuseNewTokens || frac >= ReuseNewFraction:
		advice, reason = "new", size+": too big to keep"
	case in.Tokens >= ReuseCompactTokens || frac >= ReuseCompactFrac:
		advice, reason = "compact", size+": compact or start fresh before new work"
		if providersWithoutCompact[in.Provider] {
			advice, reason = "new", size+": "+in.Provider+" cannot /compact, so start a new session"
		}
	case in.Tokens < ReuseFreshTokens && frac < ReuseFreshFraction:
		return store.ReuseAdvice{Advice: "fresh", Reason: size}
	default:
		return store.ReuseAdvice{Advice: "reuse", Reason: size + ": fine for follow-up work"}
	}
	switch {
	case in.Status != "idle" && in.Status != "done":
		return store.ReuseAdvice{Advice: "busy", Reason: "status " + in.Status + "; " + advice + " once it is idle or done (" + size + ")"}
	case in.GitUnknown:
		return store.ReuseAdvice{Advice: "unknown", Reason: "git state unreadable, so uncommitted work cannot be ruled out"}
	case in.Dirty > 0:
		return store.ReuseAdvice{Advice: "busy", Reason: fmt.Sprintf("%d uncommitted files; commit first, then %s (%s)", in.Dirty, advice, size)}
	}
	if in.Unmerged > 0 {
		reason += fmt.Sprintf("; %d files unmerged stay on its branch", in.Unmerged)
	}
	return store.ReuseAdvice{Advice: advice, Reason: reason}
}

// ReuseAdvice is the reuse guidance for a cat now. Git is only read when a compact or new is on the table, through
// the git-info cache (bounded by ctx and GitInfoTimeout).
func (m *Manager) ReuseAdvice(ctx context.Context, a store.Agent) store.ReuseAdvice {
	return m.reuseAdvice(ctx, a, func() GitInfo { return m.GitInfo(ctx, a) })
}

// ReuseAdviceFrom is ReuseAdvice on a git-info snapshot: a stale one counts as unreadable git (no reset guidance).
func (m *Manager) ReuseAdviceFrom(ctx context.Context, a store.Agent, gi GitInfo) store.ReuseAdvice {
	return m.reuseAdvice(ctx, a, func() GitInfo { return gi })
}

func (m *Manager) reuseAdvice(ctx context.Context, a store.Agent, git func() GitInfo) store.ReuseAdvice {
	in := reuseInput{Tokens: a.ContextTokens, Window: a.ContextWindow, Status: a.Status}
	if acc, err := m.DB.GetAccount(ctx, a.AccountID); err == nil {
		in.Provider = acc.Provider
	}
	if in.Tokens >= ReuseCompactTokens || (in.Window > 0 && float64(in.Tokens)/float64(in.Window) >= ReuseCompactFrac) {
		gi := git()
		if gi.Rev.OK && !gi.Stale {
			in.Dirty = gi.Rev.Dirty
		} else {
			in.GitUnknown = true
		}
		if a.WorktreePath != "" {
			in.Unmerged = gi.Changes.Files
		}
	}
	return adviseReuse(in)
}

// failedRuns counts the trailing run of failed or interrupted check runs of an assignment (a pass resets it;
// running ones are skipped), across its required checks (informational ones are ignored).
func failedRuns(asg store.Assignment, tasks []store.Task, root string) int {
	cmds := map[string]bool{}
	required := requiredChecks(asg)
	for i, c := range asg.Checks {
		if required[i] {
			cmds[c.Command] = true
		}
	}
	var runs []store.Task
	for _, t := range tasks {
		if t.AssignmentID != nil && *t.AssignmentID == asg.ID && cmds[t.Command] && filepath.Clean(t.Cwd) == filepath.Clean(root) && t.State != "running" && t.State != "queued" {
			runs = append(runs, t)
		}
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].StartedAt < runs[j].StartedAt })
	n := 0
	for i := len(runs) - 1; i >= 0; i-- {
		t := runs[i]
		interrupted := t.State == "killed" || t.State == "timeout" || (t.State == "failed" && t.ExitCode == nil)
		if !interrupted && t.ExitCode != nil && *t.ExitCode == 0 {
			break
		}
		n++
	}
	return n
}

// escalationFor decides whether a code assignment has failed repeatedly: EscalateAfter consecutive failed or
// interrupted check runs, or EscalateAfter consecutive reports that left it unverified.
func escalationFor(asg store.Assignment, tasks []store.Task, root string) (bool, string) {
	if asg.Kind != "code" {
		return false, ""
	}
	if n := failedRuns(asg, tasks, root); n >= EscalateAfter {
		return true, fmt.Sprintf("%d consecutive failed or interrupted check runs", n)
	}
	if asg.SendBacks >= EscalateAfter {
		return true, fmt.Sprintf("%d reports in a row without passing checks", asg.SendBacks)
	}
	return false, ""
}

// maybeEscalate tells the cat's supervising Purrvisor, once per assignment, to re-scope or replace a kitten whose
// assignment escalates. The claim is taken before sending so concurrent triggers cannot message twice.
func (m *Manager) maybeEscalate(ctx context.Context, a store.Agent, assignmentID string) {
	asg, err := m.DB.GetAssignment(ctx, assignmentID)
	if err != nil || asg.State != "active" || asg.EscalatedAt != 0 || asg.AgentID != a.ID || a.Replica {
		return // a replica's assignment is escalated by its owner
	}
	tasks, err := m.DB.ListTasks(ctx, a.ID)
	if err != nil {
		return
	}
	esc, reason := escalationFor(asg, tasks, m.checkRoot(a))
	if !esc || a.ParentID == "" {
		return
	}
	sup, err := m.DB.GetAgent(ctx, a.ParentID)
	if err != nil || sup.Kind != "purrvisor" || sup.EndedAt != 0 {
		return
	}
	if ok, err := m.DB.ClaimEscalation(ctx, asg.ID); err != nil || !ok {
		return
	}
	text := fmt.Sprintf("Escalation: %s keeps failing its assignment %q (%s). Stop sending it back: re-scope the assignment, replace the kitten, or ask the user with ask_user.", a.Name, truncate(asg.Goal, 80), reason)
	if _, err := m.SendCatMessage(ctx, CatSpec{From: a, To: sup, Kind: "flag", Text: text}); err != nil {
		slog.Warn("escalation message", "agent", a.ID, "err", err)
		m.DB.ReleaseEscalation(ctx, asg.ID)
	}
}
