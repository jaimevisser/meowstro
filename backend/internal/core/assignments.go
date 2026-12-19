package core

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// AssignmentSpec is an assignment as the supervisor or user wrote it. Kind is code (default), review or research.
type AssignmentSpec struct {
	Goal       string
	Scope      string
	Acceptance string
	Kind       string
	Checks     []store.AssignmentCheck
}

// Revision is a worktree's clean-HEAD state. OK is false when git cannot tell, which never verifies.
type Revision struct {
	Head  string
	Dirty int
	OK    bool
}

// Verification is derived on read from the active assignment, the current revision and the bound check runs.
// State: none (no active assignment), verified (code only), unverified, reviewed (review/research acknowledged).
type Verification struct {
	AssignmentID string        `json:"assignment_id,omitempty"`
	Kind         string        `json:"kind,omitempty"`
	State        string        `json:"state"`
	Reasons      []string      `json:"reasons"`
	Checks       []CheckStatus `json:"checks"`
	Revision     RevisionView  `json:"revision"`
}

// CheckStatus is the latest bound run of one declared check: passed, failed, interrupted, running, missing or stale.
type CheckStatus struct {
	Label   string `json:"label"`
	Command string `json:"command"`
	State   string `json:"state"`
	TaskID  string `json:"task_id,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// RevisionView is the current revision as reported to clients.
type RevisionView struct {
	Head       string `json:"head"`
	DirtyFiles int    `json:"dirty_files"`
	OK         bool   `json:"ok"`
}

// observeRevision reads a cat's worktree at this moment: clean HEAD and uncommitted file count. A cat without git
// (scratch) or with git errors has OK false.
func (m *Manager) observeRevision(ctx context.Context, a store.Agent) Revision {
	obs, err := gitx.Observe(ctx, m.agentCwdPath(a))
	if err != nil || obs.Head == "" {
		return Revision{}
	}
	return Revision{Head: obs.Head, Dirty: obs.DirtyFiles, OK: true}
}

// OpenAssignment validates and stores the next assignment of a cat, closing the active one. Call it before the
// work is delivered, so no run or report can attach to the wrong assignment.
func (m *Manager) OpenAssignment(ctx context.Context, a store.Agent, s AssignmentSpec) (store.Assignment, error) {
	s.Goal = strings.TrimSpace(s.Goal)
	if s.Goal == "" {
		return store.Assignment{}, badf("assignment goal is required")
	}
	if s.Kind == "" {
		s.Kind = "code"
	}
	if s.Kind != "code" && s.Kind != "review" && s.Kind != "research" {
		return store.Assignment{}, badf("assignment kind must be code, review or research")
	}
	checks := []store.AssignmentCheck{}
	for _, c := range s.Checks {
		c.Command = strings.TrimSpace(c.Command)
		if c.Command == "" {
			return store.Assignment{}, badf("assignment check %q has no command", c.Label)
		}
		if strings.TrimSpace(c.Label) == "" {
			c.Label = truncate(c.Command, 40)
		}
		checks = append(checks, c)
	}
	asg, err := m.DB.CreateAssignment(ctx, store.Assignment{AgentID: a.ID, Goal: s.Goal, Scope: s.Scope, Acceptance: s.Acceptance,
		Kind: s.Kind, Checks: checks, BaseHead: m.observeRevision(ctx, a).Head})
	if err != nil {
		return asg, err
	}
	m.Bus.Publish("assignment.updated", a.ID, a.ProjectID, map[string]any{"id": asg.ID, "agent_id": a.ID, "state": asg.State})
	return asg, nil
}

// AckAssignment records a supervisor's or user's acknowledgement of an active review or research assignment.
func (m *Manager) AckAssignment(ctx context.Context, agentID, assignmentID, by, note string) (store.Assignment, error) {
	asg, err := m.DB.GetAssignment(ctx, assignmentID)
	if err != nil || asg.AgentID != agentID {
		return store.Assignment{}, store.ErrNotFound
	}
	if asg.State != "active" {
		return asg, badf("assignment is closed")
	}
	if asg.Kind == "code" {
		return asg, badf("code assignments verify on their checks, not on acknowledgement")
	}
	if err := m.DB.AckAssignment(ctx, asg.ID, store.AssignmentAck{By: by, At: store.Now(), Note: strings.TrimSpace(note)}); err != nil {
		return asg, err
	}
	asg, _ = m.DB.GetAssignment(ctx, asg.ID)
	a, _ := m.DB.GetAgent(ctx, agentID)
	m.Bus.Publish("assignment.updated", agentID, a.ProjectID, map[string]any{"id": asg.ID, "agent_id": agentID, "state": asg.State})
	return asg, nil
}

// AssignmentVerification is the verification of a cat's active assignment, computed now.
func (m *Manager) AssignmentVerification(ctx context.Context, agentID string) (Verification, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return Verification{}, err
	}
	rev := m.observeRevision(ctx, a)
	asg, err := m.DB.ActiveAssignment(ctx, agentID)
	if err == store.ErrNotFound {
		return Verification{State: "none", Reasons: []string{"no active assignment"}, Checks: []CheckStatus{},
			Revision: RevisionView{Head: rev.Head, DirtyFiles: rev.Dirty, OK: rev.OK}}, nil
	}
	if err != nil {
		return Verification{}, err
	}
	tasks, err := m.DB.ListTasks(ctx, agentID)
	if err != nil {
		return Verification{}, err
	}
	return assessAssignment(asg, rev, tasks, m.agentCwdPath(a)), nil
}

// assessAssignment decides a verification from its inputs only. Verified needs every declared check to pass on
// its latest bound run at the current clean HEAD, with a clean worktree now. Anything unknown fails closed.
func assessAssignment(asg store.Assignment, rev Revision, tasks []store.Task, root string) Verification {
	v := Verification{AssignmentID: asg.ID, Kind: asg.Kind, Reasons: []string{}, Checks: []CheckStatus{},
		Revision: RevisionView{Head: rev.Head, DirtyFiles: rev.Dirty, OK: rev.OK}}
	for _, c := range asg.Checks {
		v.Checks = append(v.Checks, checkStatus(asg, c, rev, tasks, root))
	}
	if asg.Kind != "code" {
		if asg.Ack != nil {
			v.State = "reviewed"
			return v
		}
		v.State = "unverified"
		v.Reasons = append(v.Reasons, "review and research are verified only by supervisor acknowledgement")
		return v
	}
	if len(asg.Checks) == 0 {
		v.Reasons = append(v.Reasons, "no checks declared")
	}
	if !rev.OK {
		v.Reasons = append(v.Reasons, "git state unavailable")
	} else if rev.Dirty > 0 {
		v.Reasons = append(v.Reasons, "uncommitted changes are not covered by any check")
	}
	for _, cs := range v.Checks {
		if cs.State != "passed" {
			v.Reasons = append(v.Reasons, "check "+cs.Label+": "+cs.State)
		}
	}
	v.State = "unverified"
	if len(v.Reasons) == 0 {
		v.State = "verified"
	}
	return v
}

// checkStatus is the latest run bound to this assignment with the same command at the worktree root. A later
// non-passing run overrides an earlier pass. Historical runs (no assignment) never match.
func checkStatus(asg store.Assignment, c store.AssignmentCheck, rev Revision, tasks []store.Task, root string) CheckStatus {
	cs := CheckStatus{Label: c.Label, Command: c.Command, State: "missing"}
	var latest *store.Task
	for i := range tasks {
		t := &tasks[i]
		if t.AssignmentID == nil || *t.AssignmentID != asg.ID || t.Command != c.Command || filepath.Clean(t.Cwd) != filepath.Clean(root) {
			continue
		}
		if latest == nil || t.StartedAt >= latest.StartedAt {
			latest = t
		}
	}
	if latest == nil {
		cs.Reason = "no run bound to this assignment"
		return cs
	}
	cs.TaskID = latest.ID
	switch {
	case latest.State == "running":
		cs.State = "running"
	case latest.State == "killed" || latest.State == "timeout" || (latest.State == "failed" && latest.ExitCode == nil):
		cs.State = "interrupted"
	case latest.ExitCode == nil || *latest.ExitCode != 0:
		cs.State = "failed"
	case latest.HeadStart == "" || latest.HeadStart != latest.HeadEnd || latest.DirtyStart != 0 || latest.DirtyEnd != 0:
		cs.State, cs.Reason = "stale", "ran on a changed or unknown tree"
	case !rev.OK:
		cs.State, cs.Reason = "stale", "git state unknown now"
	case rev.Head != latest.HeadEnd:
		cs.State, cs.Reason = "stale", "HEAD moved after the run"
	default:
		cs.State = "passed"
	}
	return cs
}

// revisionNow is the revision a run starts or ends at, as stored on the task.
func (m *Manager) revisionNow(ctx context.Context, a store.Agent) (string, int) {
	rev := m.observeRevision(ctx, a)
	return rev.Head, rev.Dirty
}
