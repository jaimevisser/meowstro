package core

import (
	"context"
	"log/slog"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// maxReportChecks is how many recent finished background tasks a report lists as check evidence.
const maxReportChecks = 5

// ReportEvidence is what Meowstro observed about an agent's work when it reports done. It is kept apart from the
// agent's own claims: a task run is only its exit code and timing, never a verdict that the work is verified.
// An empty checks list means none was observed; checks_unavailable says the tasks could not be read at all.
type ReportEvidence struct {
	Branch            string        `json:"branch"`
	Head              string        `json:"head"`
	DirtyFiles        int           `json:"dirty_files"`
	ChangesVsBase     store.Changes `json:"changes_vs_base"`
	GitUnavailable    string        `json:"git_unavailable,omitempty"`
	Checks            []CheckRun    `json:"checks"`
	ChecksUnavailable string        `json:"checks_unavailable,omitempty"`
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
	if ev.GitUnavailable != "" {
		v.Reasons = append(v.Reasons, "git state unavailable")
	}
	if ev.ChecksUnavailable != "" {
		v.Reasons = append(v.Reasons, "checks unavailable: background tasks could not be read")
	}
	if ev.ChangesVsBase.Files == 0 {
		v.Reasons = append(v.Reasons, "no files changed against the base, so there is nothing to verify")
	}
	if ev.DirtyFiles > 0 {
		v.Reasons = append(v.Reasons, "uncommitted changes are not covered by any check")
	}
	if len(ev.Checks) == 0 && ev.ChecksUnavailable == "" {
		v.Reasons = append(v.Reasons, "no finished background check observed")
	}
	for _, ck := range ev.Checks {
		if ck.State == "killed" || ck.State == "failed" {
			v.Reasons = append(v.Reasons, "an observed check was interrupted")
			break
		}
	}
	return v
}

// CheckRun is a finished background task of the agent: identified by id and name only, never by its command
// (commands can carry secrets, and truncating them is not redaction).
type CheckRun struct {
	TaskID    string `json:"task_id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	ExitCode  *int   `json:"exit_code"`
	StartedAt int64  `json:"started_at"` // unix ms
}

// observedChecks lists the most recent finished tasks, newest first. A read error is reported, not skipped.
func observedChecks(tasks []store.Task, err error) ([]CheckRun, string) {
	checks := []CheckRun{}
	if err != nil {
		slog.Warn("report evidence: list tasks", "err", err)
		return checks, "background tasks could not be read"
	}
	for i := len(tasks) - 1; i >= 0 && len(checks) < maxReportChecks; i-- {
		t := tasks[i]
		if t.State == "running" {
			continue
		}
		checks = append(checks, CheckRun{TaskID: t.ID, Name: t.Name, State: t.State, ExitCode: t.ExitCode, StartedAt: t.StartedAt})
	}
	return checks, ""
}

// ReportEvidence reads the agent's worktree (branch, HEAD, uncommitted files) and its recent finished tasks.
// A git failure does not hide the tasks, and a task read failure does not hide the git state.
// changes is the change count the caller already decided on.
func (m *Manager) ReportEvidence(ctx context.Context, a store.Agent, changes store.Changes) ReportEvidence {
	ev := ReportEvidence{ChangesVsBase: changes}
	if wt, err := m.DB.AgentWorktree(ctx, a.ID); err != nil || wt.Path == "" {
		ev.GitUnavailable = "agent has no worktree"
	} else if obs, err := gitx.Observe(ctx, wt.Path); err != nil {
		slog.Warn("report evidence: git observe", "agent", a.ID, "err", err)
		ev.GitUnavailable = "git state could not be read"
	} else {
		ev.Branch, ev.Head, ev.DirtyFiles = obs.Branch, obs.Head, obs.DirtyFiles
	}
	tasks, err := m.DB.ListTasks(ctx, a.ID)
	ev.Checks, ev.ChecksUnavailable = observedChecks(tasks, err)
	return ev
}
