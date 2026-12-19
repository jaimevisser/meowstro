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
