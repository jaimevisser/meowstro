package core

import (
	"context"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// AssignmentSpec is an assignment as the supervisor or user wrote it. Kind is code (default), review or research.
type AssignmentSpec struct {
	Goal         string
	Scope        string
	Constraints  string
	Deliverables []string
	Acceptance   string
	Kind         string
	Checks       []store.AssignmentCheck
	// Requirements are what must be true before the work is complete (see requirements.go). Empty: the defaults of Kind.
	Requirements []store.Requirement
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
	AssignmentID  string `json:"assignment_id,omitempty"`
	AssignmentSeq int    `json:"assignment_seq,omitempty"`
	// Superseded is set on a report's verification when the assignment it was recorded on is no longer active.
	Superseded bool          `json:"superseded,omitempty"`
	Kind       string        `json:"kind,omitempty"`
	State      string        `json:"state"`
	Reasons    []string      `json:"reasons"`
	Checks     []CheckStatus `json:"checks"`
	Revision   RevisionView  `json:"revision"`
	// Reported is the cat's last report_done on this assignment: a claim, never verification. Null if none.
	Reported *ReportedView `json:"reported"`
	// Completion is the derived state of the assignment's requirements (requirements.go); State agrees with it.
	Completion Completion `json:"completion"`
	// Escalate is set once a code assignment has failed repeatedly (see escalationFor); the supervisor re-scopes.
	Escalate       bool   `json:"escalate"`
	EscalateReason string `json:"escalate_reason,omitempty"`
}

// ReportedView is what the cat last reported on an assignment. Head is the HEAD at report time when the tree was
// clean, "" otherwise.
type ReportedView struct {
	AssignmentID string `json:"assignment_id"`
	Summary      string `json:"summary"`
	At           int64  `json:"at"`
	Head         string `json:"head"`
}

// CheckStatus is the latest bound run of one declared check: passed, failed, interrupted, running, missing or stale.
type CheckStatus struct {
	Label   string `json:"label"`
	Command string `json:"command"`
	State   string `json:"state"`
	TaskID  string `json:"task_id,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Informational is set on a declared check no requirement depends on: shown, never required or counted.
	Informational bool `json:"informational,omitempty"`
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
	if a.Replica { // the worktree is on the owner: unknown here (verification fails closed)
		return Revision{}
	}
	obs, err := gitx.Observe(ctx, m.agentCwdPath(a))
	if err != nil || obs.Head == "" {
		return Revision{}
	}
	return Revision{Head: obs.Head, Dirty: obs.DirtyFiles, OK: true}
}

// checkRoot is the directory a check run must have run in to count: the cat's worktree root. A replica's tasks
// arrive with an empty cwd for that root (the path is the owner's), so the root is empty there too.
func (m *Manager) checkRoot(a store.Agent) string {
	if a.Replica {
		return ""
	}
	return m.agentCwdPath(a)
}

// CheckRoot is checkRoot for callers outside the package (tests recording a check task the way the node does).
func (m *Manager) CheckRoot(a store.Agent) string { return m.checkRoot(a) }

// normalizeAssignment checks a spec without touching the store, so a bad one is refused before anything is created.
// A check without a label is named by its position ("check 2"), never by its command.
func normalizeAssignment(s AssignmentSpec) (AssignmentSpec, error) {
	s.Goal = strings.TrimSpace(s.Goal)
	s.Scope = strings.TrimSpace(s.Scope)
	s.Acceptance = strings.TrimSpace(s.Acceptance)
	if s.Goal == "" {
		return s, badf("assignment goal is required")
	}
	if s.Kind == "" {
		s.Kind = "code"
	}
	if s.Kind != "code" && s.Kind != "review" && s.Kind != "research" && s.Kind != "general" {
		return s, badf("assignment kind must be code, review, research or general")
	}
	s.Constraints = strings.TrimSpace(s.Constraints)
	dels := []string{}
	for _, d := range s.Deliverables {
		if d = strings.TrimSpace(d); d != "" {
			dels = append(dels, d)
		}
	}
	s.Deliverables = dels
	checks := []store.AssignmentCheck{}
	for i, c := range s.Checks {
		c.Command = strings.TrimSpace(c.Command)
		if c.Command == "" {
			return s, badf("assignment check %d has no command", i+1)
		}
		if strings.TrimSpace(c.Label) == "" {
			c.Label = fmt.Sprintf("check %d", i+1)
		}
		checks = append(checks, c)
	}
	s.Checks = checks
	reqs, err := normalizeRequirements(s.Requirements, checks)
	if err != nil {
		return s, err
	}
	s.Requirements = reqs
	return s, nil
}

// OpenAssignment validates and stores the next assignment of a cat, closing the active one. Call it before the
// work is delivered, so no run or report can attach to the wrong assignment.
func (m *Manager) OpenAssignment(ctx context.Context, a store.Agent, s AssignmentSpec) (store.Assignment, error) {
	if err := m.RequireOwner(ctx, "agent", a.ID); err != nil {
		return store.Assignment{}, err
	}
	s, err := normalizeAssignment(s)
	if err != nil {
		return store.Assignment{}, err
	}
	if s.Requirements, err = m.resolveReviewers(ctx, a.ProjectID, a.ID, s.Requirements); err != nil {
		return store.Assignment{}, err
	}
	asg, err := m.DB.CreateAssignment(ctx, store.Assignment{AgentID: a.ID, Goal: s.Goal, Scope: s.Scope, Acceptance: s.Acceptance,
		Kind: s.Kind, Checks: s.Checks, Constraints: s.Constraints, Deliverables: s.Deliverables, Requirements: s.Requirements, BaseHead: m.observeRevision(ctx, a).Head})
	if err != nil {
		return asg, err
	}
	m.Bus.Publish("assignment.updated", a.ID, a.ProjectID, events.AssignmentUpdated{ID: asg.ID, AgentID: a.ID, State: asg.State})
	return asg, nil
}

// AckAssignment records a supervisor's or user's acknowledgement of an active legacy review or research assignment
// (one without declared requirements). Everything else is decided with review_assignment, bound to a submission.
func (m *Manager) AckAssignment(ctx context.Context, agentID, assignmentID, by, note string) (store.Assignment, error) {
	asg, err := m.DB.GetAssignment(ctx, assignmentID)
	if err != nil || asg.AgentID != agentID {
		return store.Assignment{}, store.ErrNotFound
	}
	if err := m.RequireOwner(ctx, "agent", agentID); err != nil {
		return asg, err
	}
	if asg.State != "active" {
		return asg, badf("assignment is closed")
	}
	if asg.Kind == "code" {
		return asg, badf("code assignments verify on their checks, not on acknowledgement")
	}
	if asg.Kind == "general" {
		return asg, badf("general assignments are reviewed with review_assignment on a submission, not ack")
	}
	if len(asg.Requirements) > 0 {
		return asg, badf("this assignment declares requirements: decide them with review_assignment, not ack")
	}
	if err := m.DB.AckAssignment(ctx, asg.ID, store.AssignmentAck{By: by, At: store.Now(), Note: strings.TrimSpace(note)}); err != nil {
		return asg, err
	}
	asg, _ = m.DB.GetAssignment(ctx, asg.ID)
	a, _ := m.DB.GetAgent(ctx, agentID)
	m.Bus.Publish("assignment.updated", agentID, a.ProjectID, events.AssignmentUpdated{ID: asg.ID, AgentID: agentID, State: asg.State})
	return asg, nil
}

// deliverWithAssignment opens spec (when set) as the cat's next assignment and runs deliver with it. If deliver fails
// the opening is undone, so a message that never reached the cat leaves its assignment alone. The opening happens
// before deliver, so the turn a delivered message starts binds to the new assignment.
func (m *Manager) deliverWithAssignment(ctx context.Context, a store.Agent, spec *AssignmentSpec, deliver func(store.Assignment) error) error {
	if spec == nil {
		return deliver(store.Assignment{})
	}
	prev := ""
	if cur, err := m.DB.ActiveAssignment(ctx, a.ID); err == nil {
		prev = cur.ID
	}
	asg, err := m.OpenAssignment(ctx, a, *spec)
	if err != nil {
		return err
	}
	if err := deliver(asg); err != nil {
		if rerr := m.DB.RevertAssignment(ctx, asg.ID, prev); rerr != nil {
			slog.Warn("revert assignment", "agent", a.ID, "err", rerr)
		}
		m.publishAssignment(ctx, a.ID, a.ProjectID, &prev)
		return err
	}
	return nil
}

// SendAssigned is SendWithAttachments that also makes spec the cat's next assignment (a reused kitten's new work).
// The cat is sent the assignment's brief with the text; follow-up prompts without a spec leave the assignment alone.
func (m *Manager) SendAssigned(ctx context.Context, agentID, text string, attachments []string, spec *AssignmentSpec) error {
	if spec == nil {
		return m.SendWithAttachments(ctx, agentID, text, attachments)
	}
	if t := strings.TrimSpace(text); strings.HasPrefix(t, "/") || strings.HasPrefix(t, "!") {
		return badf("a slash command cannot carry an assignment")
	}
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return err
	}
	as := *spec
	if strings.TrimSpace(as.Goal) == "" {
		as.Goal = text
	}
	return m.deliverWithAssignment(ctx, a, &as, func(asg store.Assignment) error {
		return m.send(ctx, agentID, deliveredText(asg, m.agentCwd(a), text), attachments, "user", asg.ID)
	})
}

// isPlainAssignment is a code goal with nothing else: its delivery is just the goal's text.
func isPlainAssignment(asg store.Assignment) bool {
	return asg.Kind == "code" && asg.Scope == "" && asg.Acceptance == "" && asg.Constraints == "" && len(asg.Deliverables) == 0 &&
		len(asg.Checks) == 0 && len(asg.Requirements) == 0
}

// assignmentBrief is what a cat is told about structured work: goal, scope, constraints, deliverables, acceptance,
// the requirements that make it complete and the exact checks, which run in cwd (the worktree root).
func assignmentBrief(asg store.Assignment, cwd string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Assignment #%d (%s): %s\n", asg.Seq, asg.Kind, asg.Goal)
	if asg.Scope != "" {
		fmt.Fprintf(&b, "Scope: %s\n", asg.Scope)
	}
	if asg.Constraints != "" {
		fmt.Fprintf(&b, "Constraints: %s\n", asg.Constraints)
	}
	if len(asg.Deliverables) > 0 {
		b.WriteString("Deliverables:\n")
		for _, d := range asg.Deliverables {
			fmt.Fprintf(&b, "- %s\n", d)
		}
	}
	if asg.Acceptance != "" {
		fmt.Fprintf(&b, "Acceptance: %s\n", asg.Acceptance)
	}
	reqs, explicit := effectiveRequirements(asg)
	hasCheck, onlyChecks := false, true
	for _, r := range reqs {
		hasCheck = hasCheck || r.Type == reqCheck
		onlyChecks = onlyChecks && r.Type == reqCheck
	}
	if explicit {
		b.WriteString("Requirements (every one must be satisfied on your current submission before this assignment is complete):\n")
		for _, r := range reqs {
			fmt.Fprintf(&b, "- %s [%s] %s\n", r.ID, r.Type, r.Label)
		}
	}
	required := requiredChecks(asg)
	var req, ref []store.AssignmentCheck
	for i, c := range asg.Checks {
		if required[i] {
			req = append(req, c)
		} else {
			ref = append(ref, c)
		}
	}
	if len(req) > 0 {
		if onlyChecks {
			fmt.Fprintf(&b, "Required checks (run each in %s, exactly as written; a passing run of every required check verifies this assignment):\n", cwd)
		} else {
			fmt.Fprintf(&b, "Required checks (run each in %s, exactly as written; a passing run of every required check satisfies only the check requirements, not the others listed above):\n", cwd)
		}
		for _, c := range req {
			fmt.Fprintf(&b, "- %s: %s\n", c.Label, c.Command)
		}
		b.WriteString("Commit your work before starting the checks with task_start: 'verified' needs every required check to pass on a clean tree whose HEAD is the one you report. Start each check with task_start using exactly the command shown: piping it through tee, tail or grep (or wrapping it) makes a different command that does not count as the check. If a check cannot be run, ask your supervisor with ask_user instead of skipping it.\n")
	}
	if len(ref) > 0 {
		fmt.Fprintf(&b, "Reference commands (informational: nothing requires you to run them and no verification depends on them; they would run in %s):\n", cwd)
		for _, c := range ref {
			fmt.Fprintf(&b, "- %s: %s\n", c.Label, c.Command)
		}
	}
	if !explicit && (asg.Kind == "review" || asg.Kind == "research") {
		b.WriteString("This is a " + asg.Kind + " assignment: it is never verified automatically. Only your supervisor's acknowledgement marks it reviewed.\n")
		return strings.TrimRight(b.String(), "\n")
	}
	if !onlyChecks {
		b.WriteString("report_done does not complete this assignment by itself: check requirements need passing runs, review and sign-off requirements need their decision, and an evidence requirement is met by the references you pass to report_done. The assignment is complete only when every requirement is satisfied on your current submission.\n")
	}
	for _, r := range reqs {
		if line := requirementGuidance(r, hasCheck); line != "" {
			b.WriteString(line + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// requirementGuidance says, for one requirement, what it needs and who satisfies it. Checks are described with the
// checks block instead. Empty for a check.
func requirementGuidance(r store.Requirement, hasCheck bool) string {
	bind := ""
	if hasCheck {
		bind = " With checks in this assignment, it applies to the clean commit you report: commit before reporting, and report again after any change to HEAD."
	}
	switch r.Type {
	case reqSupervisorReview:
		return fmt.Sprintf("%s (supervisor_review): your supervisor approves or returns what you submit with report_done; you cannot satisfy it. A return keeps the assignment incomplete until you fix it and report_done again.%s", r.ID, bind)
	case reqPeerReview:
		return fmt.Sprintf("%s (peer_review, %s): the named cat decides it with peer_review_assignment, on the submission you report; you cannot satisfy it. A return keeps the assignment incomplete until you report_done again.%s", r.ID, r.Label, bind)
	case reqHumanSignoff:
		return fmt.Sprintf("%s (human_signoff): only the user gives it, in the app; you cannot satisfy it. It grants you no permission and replaces no approval.", r.ID)
	case reqEvidence:
		return fmt.Sprintf("%s (evidence): pass evidence to report_done, one entry per file, link, commit or note you rely on ({kind: file|link|commit|note, ref, note?}). It is met by presence only: the references are recorded as your claim and nobody checks them.%s", r.ID, bind)
	}
	return ""
}

// deliveredText is the text a cat is sent for an assignment. Plain work is just the text. Structured work is its
// brief, followed by the text when the text says more than the goal, so a goal is never repeated.
func deliveredText(asg store.Assignment, cwd, text string) string {
	t := strings.TrimSpace(text)
	if isPlainAssignment(asg) {
		if t == "" {
			return asg.Goal
		}
		if t == asg.Goal || strings.TrimSpace(asg.Goal) == "" {
			return t
		}
		return assignmentBrief(asg, cwd) + "\n\nMessage:\n" + t // an explicit goal that differs from the message is kept
	}
	if t == "" || t == asg.Goal {
		return assignmentBrief(asg, cwd)
	}
	return assignmentBrief(asg, cwd) + "\n\nMessage:\n" + t
}

// activeBrief is the brief of the cat's active structured assignment, "" for none or plain work. A fresh provider
// session has no memory of it, so the turn that starts one carries it again.
func (m *Manager) activeBrief(ctx context.Context, a store.Agent) string {
	asg, err := m.DB.ActiveAssignment(ctx, a.ID)
	if err != nil || isPlainAssignment(asg) {
		return ""
	}
	return assignmentBrief(asg, m.agentCwd(a))
}

// publishAssignment tells clients an assignment changed: its state, its report, or the end of a run bound to it.
func (m *Manager) publishAssignment(ctx context.Context, agentID, projectID string, asgID *string) {
	if asgID == nil {
		return
	}
	asg, err := m.DB.GetAssignment(ctx, *asgID)
	if err != nil {
		return
	}
	m.Bus.Publish("assignment.updated", agentID, projectID, events.AssignmentUpdated{ID: asg.ID, AgentID: agentID, State: asg.State})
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
	return assessAssignment(asg, rev, tasks, m.checkRoot(a)), nil
}

// ReportVerification is the verification of the assignment a report was recorded on (see AssignmentVerificationOf).
func (m *Manager) ReportVerification(ctx context.Context, agentID, asgID string) (Verification, error) {
	if asgID == "" {
		return m.AssignmentVerification(ctx, agentID)
	}
	return m.AssignmentVerificationOf(ctx, agentID, asgID)
}

// AssignmentVerificationOf is the verification of one of the cat's assignments, computed now. It is the assignment's
// own state, reported claim and checks, never the active one's. When the assignment is no longer active it is
// marked superseded. store.ErrNotFound when the assignment is not the cat's.
func (m *Manager) AssignmentVerificationOf(ctx context.Context, agentID, asgID string) (Verification, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return Verification{}, err
	}
	asg, err := m.DB.GetAssignment(ctx, asgID)
	if err != nil {
		return Verification{}, err
	}
	if asg.AgentID != agentID {
		return Verification{}, store.ErrNotFound
	}
	tasks, err := m.DB.ListTasks(ctx, agentID)
	if err != nil {
		return Verification{}, err
	}
	v := assessAssignment(asg, m.observeRevision(ctx, a), tasks, m.checkRoot(a))
	v.Superseded = asg.State != "active"
	return v, nil
}

// VerificationSummary is the cheap per-row view for list_agents: state and first reason of the active assignment.
// Empty when the cat has no active assignment, so rows without one add nothing.
func (m *Manager) VerificationSummary(ctx context.Context, a store.Agent) (state, reason string, err error) {
	v, ok, err := m.ActiveVerification(ctx, a)
	if err != nil || !ok {
		return "", "", err
	}
	if len(v.Reasons) > 0 {
		reason = v.Reasons[0]
	}
	return v.State, reason, nil
}

// ActiveVerification is the verification of the cat's active assignment (ok false without one), reading git state
// and tasks only when a check requirement needs them: manual-only requirements need no git.
func (m *Manager) ActiveVerification(ctx context.Context, a store.Agent) (Verification, bool, error) {
	return m.activeVerification(ctx, a, func() Revision { return m.observeRevision(ctx, a) })
}

// ActiveVerificationFrom is ActiveVerification on a git-info snapshot (no git of its own): for list views, where a
// stale snapshot has no revision and so reads as "git state unavailable".
func (m *Manager) ActiveVerificationFrom(ctx context.Context, a store.Agent, gi GitInfo) (Verification, bool, error) {
	return m.activeVerification(ctx, a, func() Revision { return gi.Rev })
}

func (m *Manager) activeVerification(ctx context.Context, a store.Agent, rev func() Revision) (Verification, bool, error) {
	asg, err := m.DB.ActiveAssignment(ctx, a.ID)
	if err == store.ErrNotFound {
		return Verification{}, false, nil
	}
	if err != nil {
		return Verification{}, false, err
	}
	if !bindsChecks(asg) {
		return assessAssignment(asg, Revision{}, nil, ""), true, nil
	}
	tasks, err := m.DB.ListTasks(ctx, a.ID)
	if err != nil {
		return Verification{}, false, err
	}
	return assessAssignment(asg, rev(), tasks, m.checkRoot(a)), true, nil
}

// RecordReport stores a report_done on the assignment that was active when the cat's current turn started (the
// active one when no turn start was recorded), so a late report cannot land on a newer assignment. It returns that
// assignment's id ("" when the cat has none). evidence is what the cat claims with the report: references, never
// verified. Peer reviewers of a submission on an active assignment are asked to review it.
func (m *Manager) RecordReport(ctx context.Context, a store.Agent, summary string, evidence ...store.AssignmentEvidence) (string, error) {
	id, err := m.turnAssignmentID(ctx, a.ID)
	if err != nil {
		return "", err
	}
	if id == "" {
		if len(evidence) > 0 {
			return "", badf("evidence needs an assignment, and this cat has none")
		}
		return "", nil
	}
	rev := m.observeRevision(ctx, a)
	head := ""
	if rev.OK && rev.Dirty == 0 {
		head = rev.Head
	}
	asg, err := m.DB.GetAssignment(ctx, id)
	if err != nil {
		return "", err
	}
	tasks, err := m.DB.ListTasks(ctx, a.ID)
	if err != nil {
		return "", err
	}
	unverified := checkRequirementsPending(assessAssignment(asg, rev, tasks, m.checkRoot(a)).Completion)
	if err := m.DB.SetAssignmentReport(ctx, id, store.AssignmentReport{Summary: summary, At: store.Now(), Head: head, Evidence: evidence, Unverified: unverified}); err != nil {
		return "", err
	}
	m.publishAssignment(ctx, a.ID, a.ProjectID, &id)
	m.maybeEscalate(ctx, a, id)
	if asg, err := m.DB.GetAssignment(ctx, id); err == nil && asg.State == "active" {
		m.requestPeerReviews(ctx, asg, a)
	}
	return id, nil
}

// noteTurnAssignment remembers the cat's active assignment at the start of a turn ("" when it has none).
func (m *Manager) noteTurnAssignment(ctx context.Context, agentID string) {
	id := ""
	asg, err := m.DB.ActiveAssignment(ctx, agentID)
	switch {
	case err == nil:
		id = asg.ID
	case err != store.ErrNotFound:
		slog.Warn("turn assignment", "agent", agentID, "err", err)
	}
	m.turnAsg.Store(agentID, id)
}

// turnAssignmentID is the assignment recorded at the current turn's start; without a record, the active one.
func (m *Manager) turnAssignmentID(ctx context.Context, agentID string) (string, error) {
	if v, ok := m.turnAsg.Load(agentID); ok {
		return v.(string), nil
	}
	asg, err := m.DB.ActiveAssignment(ctx, agentID)
	if err == store.ErrNotFound {
		return "", nil
	}
	return asg.ID, err
}

// assessAssignment decides a verification from its inputs only. Verified needs every declared check to pass on
// its latest bound run at the current clean HEAD, with a clean worktree now. Anything unknown fails closed.
func assessAssignment(asg store.Assignment, rev Revision, tasks []store.Task, root string) Verification {
	v := Verification{AssignmentID: asg.ID, AssignmentSeq: asg.Seq, Kind: asg.Kind, Reasons: []string{}, Checks: []CheckStatus{},
		Revision: RevisionView{Head: rev.Head, DirtyFiles: rev.Dirty, OK: rev.OK}}
	if asg.Report != nil {
		v.Reported = &ReportedView{AssignmentID: asg.ID, Summary: asg.Report.Summary, At: asg.Report.At, Head: asg.Report.Head}
	}
	for _, c := range asg.Checks {
		v.Checks = append(v.Checks, checkStatus(asg, c, rev, tasks, root))
	}
	v.Completion = deriveCompletion(asg, rev, v.Checks)
	markInformational(asg, v.Checks)
	_, explicit := effectiveRequirements(asg)
	if explicit {
		v.State, v.Reasons = stateFromCompletion(asg, v.Completion)
		v.Escalate, v.EscalateReason = escalationFor(asg, tasks, root)
		return v
	}
	if asg.Kind != "code" {
		v.State, v.Reasons = stateFromCompletion(asg, v.Completion)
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
			v.Reasons = append(v.Reasons, checkReason(cs))
		}
	}
	v.State = "unverified"
	if len(v.Reasons) == 0 && v.Completion.State == completionSatisfied {
		v.State = "verified"
	}
	v.Escalate, v.EscalateReason = escalationFor(asg, tasks, root)
	return v
}

// checkReason words a non-passing check for humans. "missing" means no run matched the declared command, never
// that a run failed; the command itself is not repeated, only the declared label.
func checkReason(cs CheckStatus) string {
	r := "check " + cs.Label + ": " + cs.State
	switch {
	case cs.State == "missing":
		return r + " (declared check has no matching run: none found with the exact declared command at the worktree root under this assignment)"
	case cs.Reason != "":
		return r + " (" + cs.Reason + ")"
	}
	return r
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
		cs.Reason = "no run found matching the declared command at the worktree root, bound to this assignment"
		return cs
	}
	cs.TaskID = latest.ID
	switch {
	case latest.State == "running" || latest.State == "queued":
		cs.State = "running"
	case latest.State == "killed" || latest.State == "timeout" || (latest.State == "failed" && latest.ExitCode == nil):
		cs.State = "interrupted"
	case latest.ExitCode == nil || *latest.ExitCode != 0:
		cs.State = "failed"
		if latest.ExitCode != nil {
			cs.Reason = fmt.Sprintf("matching run exited %d", *latest.ExitCode)
		}
	case latest.HeadStart == "" || latest.HeadStart != latest.HeadEnd || latest.DirtyStart != 0 || latest.DirtyEnd != 0:
		cs.State, cs.Reason = "stale", "ran on a changed or unknown tree"
	case latest.NodeID != "" && (latest.Snapshot == "" || latest.SnapshotDirty != 0 || latest.BaseHead != latest.HeadStart):
		// a placed run counts only when the snapshot it ran on is exactly the clean HEAD tree the cat had at the
		// start and at the end (edits, deletions and files the snapshot leaves out all make it differ)
		cs.State, cs.Reason = "stale", "ran on a snapshot that differs from the cat's clean tree"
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
