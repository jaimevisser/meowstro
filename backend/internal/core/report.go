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

// CheckRun is a finished background task of the agent, identified by its id only. Neither its command nor its name
// is carried: names are often derived from commands, and truncating a command is not redaction.
type CheckRun struct {
	TaskID    string `json:"task_id"`
	State     string `json:"state"`
	ExitCode  *int   `json:"exit_code"`
	StartedAt int64  `json:"started_at"` // unix ms
	// AssignmentID is the assignment the task ran under; empty for a task started outside any assignment.
	AssignmentID string `json:"assignment_id,omitempty"`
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
		if t.State == "running" || t.State == "queued" {
			continue
		}
		run := CheckRun{TaskID: t.ID, State: t.State, ExitCode: t.ExitCode, StartedAt: t.StartedAt}
		if t.AssignmentID != nil {
			run.AssignmentID = *t.AssignmentID
		}
		checks = append(checks, run)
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
