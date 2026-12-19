package core

import (
	"context"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// maxReportChecks is how many recent finished background tasks a report lists as check evidence.
const maxReportChecks = 5

// ReportEvidence is what Meowstro observed about an agent's work when it reports done. It is kept apart from the
// agent's own claims: a task run is only its exit code and timing, never a verdict that the work is verified.
type ReportEvidence struct {
	Branch        string        `json:"branch"`
	Head          string        `json:"head"`
	DirtyFiles    int           `json:"dirty_files"`
	ChangesVsBase store.Changes `json:"changes_vs_base"`
	Checks        []CheckRun    `json:"checks"`
	Error         string        `json:"error,omitempty"`
}

// Verification states. Wave 1 has no binding of checks to the reported revision, so nothing is ever "verified";
// Wave 2 (assignment and revision binding) adds the verified state without changing the reasons' meaning.
const (
	VerificationUnverified = "unverified"
)

// Verification says whether the reported work is verified. It is separate from the agent's status and approvals.
type Verification struct {
	State   string   `json:"state"`
	Reasons []string `json:"reasons"`
}

// AssessVerification explains why the observed evidence does not verify the work. Checks are historical: they
// ran somewhere in the worktree, not against this assignment or revision, so they are never counted as proof.
func AssessVerification(ev ReportEvidence) Verification {
	v := Verification{State: VerificationUnverified, Reasons: []string{"no check is bound to the reported revision yet"}}
	if ev.Error != "" {
		v.Reasons = append(v.Reasons, "git state unavailable")
	}
	if ev.ChangesVsBase.Files == 0 {
		v.Reasons = append(v.Reasons, "no files changed against the base, so there is nothing to verify")
	}
	if ev.DirtyFiles > 0 {
		v.Reasons = append(v.Reasons, "uncommitted changes are not covered by any check")
	}
	if len(ev.Checks) == 0 {
		v.Reasons = append(v.Reasons, "no finished background check observed")
	}
	fresh, interrupted := false, false
	for _, ck := range ev.Checks {
		fresh = fresh || ck.AfterHeadCommit
		interrupted = interrupted || ck.State == "killed" || ck.State == "failed"
	}
	if len(ev.Checks) > 0 && !fresh {
		v.Reasons = append(v.Reasons, "every observed check started before HEAD's commit")
	}
	if interrupted {
		v.Reasons = append(v.Reasons, "an observed check was interrupted")
	}
	return v
}

// CheckRun is a finished background task of the agent. AfterHeadCommit says it started after HEAD's commit time.
type CheckRun struct {
	Name            string `json:"name"`
	Command         string `json:"command"`
	State           string `json:"state"`
	ExitCode        *int   `json:"exit_code"`
	StartedAt       int64  `json:"started_at"`
	AfterHeadCommit bool   `json:"after_head_commit"`
}

// ReportEvidence reads the agent's worktree (branch, HEAD, uncommitted files) and its recent finished tasks.
// changes is the change count the caller already decided on.
func (m *Manager) ReportEvidence(ctx context.Context, a store.Agent, changes store.Changes) ReportEvidence {
	ev := ReportEvidence{ChangesVsBase: changes, Checks: []CheckRun{}}
	wt, err := m.DB.AgentWorktree(ctx, a.ID)
	if err != nil || wt.Path == "" {
		ev.Error = "no worktree"
	} else if obs, err := gitx.Observe(ctx, wt.Path); err != nil {
		ev.Error = err.Error()
	} else {
		ev.Branch, ev.Head, ev.DirtyFiles = obs.Branch, obs.Head, obs.DirtyFiles
		tasks, _ := m.DB.ListTasks(ctx, a.ID)
		for i := len(tasks) - 1; i >= 0 && len(ev.Checks) < maxReportChecks; i-- {
			t := tasks[i]
			if t.State == "running" {
				continue
			}
			ev.Checks = append(ev.Checks, CheckRun{Name: t.Name, Command: t.Command, State: t.State, ExitCode: t.ExitCode,
				StartedAt: t.StartedAt, AfterHeadCommit: obs.HeadTime > 0 && t.StartedAt > obs.HeadTime*1000})
		}
	}
	return ev
}
