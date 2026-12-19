package core

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Requirements make an assignment's completion explicit and composable (docs/api.md, "General delegation"). G1 knows
// two types: check (a declared check passes) and supervisor_review (the supervisor approves the current submission).
const (
	reqCheck            = "check"
	reqSupervisorReview = "supervisor_review"

	completionIncomplete = "incomplete"
	completionSatisfied  = "satisfied"
	completionReturned   = "returned"

	reviewApprove = "approve"
	reviewReturn  = "return"
)

// RequirementState is one requirement's derived state: pending | satisfied | failed | returned.
type RequirementState struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Label  string `json:"label"`
	State  string `json:"state"`
	By     string `json:"by,omitempty"`
	At     int64  `json:"at,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Completion is derived on read from the requirements, never stored and never taken from the cat's report.
// Satisfied needs at least one requirement and every one satisfied; an empty set is never satisfied.
type Completion struct {
	State        string             `json:"state"`
	Submission   int                `json:"submission"`
	Requirements []RequirementState `json:"requirements"`
	Reasons      []string           `json:"reasons"`
	// Path is how a supervisor_review is decided: "review" (approve/return on a submission) or "ack" (legacy
	// review/research without requirements). Empty when no supervisor_review applies.
	Path string `json:"path,omitempty"`
}

// normalizeRequirements validates declared requirements against the declared checks, before anything is created.
// Unknown types (including those of later slices), missing or duplicate ids and check references that match no
// declared check are refused.
func normalizeRequirements(in []store.Requirement, checks []store.AssignmentCheck) ([]store.Requirement, error) {
	out := []store.Requirement{}
	seen := map[string]bool{}
	labels := map[string]int{}
	for _, c := range checks {
		labels[c.Label]++
	}
	for i, r := range in {
		r.ID, r.Type, r.Label = strings.TrimSpace(r.ID), strings.TrimSpace(r.Type), strings.TrimSpace(r.Label)
		if r.ID == "" {
			return nil, badf("requirement %d has no id", i+1)
		}
		if seen[r.ID] {
			return nil, badf("duplicate requirement id %q", r.ID)
		}
		seen[r.ID] = true
		switch r.Type {
		case reqCheck:
			ref, _ := r.Params["check"].(string)
			ref = strings.TrimSpace(ref)
			if ref == "" {
				return nil, badf("requirement %q: a check needs params.check, the label of a declared check", r.ID)
			}
			switch labels[ref] {
			case 0:
				return nil, badf("requirement %q refers to check %q, which is not declared", r.ID, ref)
			case 1:
			default:
				return nil, badf("requirement %q: check label %q is declared more than once", r.ID, ref)
			}
			r.Params = map[string]any{"check": ref}
		case reqSupervisorReview:
			r.Params = nil
		default:
			return nil, badf("requirement %q: unknown type %q (use check or supervisor_review)", r.ID, r.Type)
		}
		if r.Label == "" {
			r.Label = r.ID
		}
		out = append(out, r)
	}
	return out, nil
}

// effectiveRequirements is the assignment's requirement list. Declared requirements (explicit) are used as they are.
// Otherwise the defaults of the kind apply: code -> one check per declared check; review, research and general ->
// supervisor_review. A legacy non-code assignment's declared checks therefore stay informational.
func effectiveRequirements(asg store.Assignment) (reqs []store.Requirement, explicit bool) {
	if len(asg.Requirements) > 0 {
		return asg.Requirements, true
	}
	if asg.Kind == "code" {
		for i, c := range asg.Checks {
			reqs = append(reqs, store.Requirement{ID: fmt.Sprintf("check-%d", i+1), Type: reqCheck, Label: c.Label, Params: map[string]any{"check": c.Label, "index": i}})
		}
		return reqs, false
	}
	return []store.Requirement{{ID: "review", Type: reqSupervisorReview, Label: "Supervisor review"}}, false
}

// bindsChecks is whether any check requirement applies, i.e. whether the assignment needs git and task runs.
func bindsChecks(asg store.Assignment) bool {
	reqs, _ := effectiveRequirements(asg)
	for _, r := range reqs {
		if r.Type == reqCheck {
			return true
		}
	}
	return false
}

// requiredChecks is the set of declared-check indexes a check requirement depends on. Legacy default requirements
// name their check by position, so duplicate labels stay distinct; explicit ones name a unique label.
func requiredChecks(asg store.Assignment) map[int]bool {
	reqs, _ := effectiveRequirements(asg)
	out := map[int]bool{}
	for _, r := range reqs {
		if r.Type != reqCheck {
			continue
		}
		if i := checkIndex(r, asg.Checks); i >= 0 {
			out[i] = true
		}
	}
	return out
}

// checkIndex is the index in checks a check requirement refers to, -1 when there is none.
func checkIndex(r store.Requirement, checks []store.AssignmentCheck) int {
	if i, ok := r.Params["index"].(int); ok && i >= 0 && i < len(checks) {
		return i
	}
	ref, _ := r.Params["check"].(string)
	for i, c := range checks {
		if c.Label == ref {
			return i
		}
	}
	return -1
}

func markInformational(asg store.Assignment, checks []CheckStatus) {
	required := requiredChecks(asg)
	for i := range checks {
		checks[i].Informational = !required[i]
	}
}

// deriveCompletion derives completion from the requirements, the check statuses (one per declared check) and the
// reviews of the current submission. Reviews bind to the submission seq; with any check requirement they also bind
// to the clean HEAD that was submitted, and count only while the worktree is clean at that same HEAD, so a later
// commit that passes the checks never inherits an older review.
func deriveCompletion(asg store.Assignment, rev Revision, checks []CheckStatus) Completion {
	reqs, explicit := effectiveRequirements(asg)
	c := Completion{State: completionIncomplete, Submission: asg.Submission, Requirements: []RequirementState{}, Reasons: []string{}}
	if len(reqs) == 0 {
		c.Reasons = append(c.Reasons, "no requirements declared: nothing can be satisfied")
		return c
	}
	hasCheck := bindsChecks(asg)
	for _, r := range reqs {
		if r.Type == reqSupervisorReview {
			c.Path = "review"
			if legacyAckPath(asg) {
				c.Path = "ack"
			}
		}
	}
	submittedHead := ""
	if asg.Report != nil {
		submittedHead = asg.Report.Head
	}
	all, returned := true, false
	for _, r := range reqs {
		rs := RequirementState{ID: r.ID, Type: r.Type, Label: r.Label, State: "pending"}
		switch r.Type {
		case reqCheck:
			i := checkIndex(r, asg.Checks)
			ok := i >= 0 && i < len(checks)
			var cs CheckStatus
			if ok {
				cs = checks[i]
			}
			switch {
			case !ok:
				rs.State, rs.Reason = "failed", "declared check not found"
			case cs.State == "passed" && rev.OK && rev.Dirty == 0:
				rs.State = "satisfied"
			case cs.State == "passed":
				rs.Reason = "worktree has uncommitted changes or git state is unavailable"
			case cs.State == "failed" || cs.State == "interrupted":
				rs.State, rs.Reason = "failed", cs.State
				if cs.Reason != "" {
					rs.Reason = cs.State + ": " + cs.Reason
				}
			case cs.State == "missing":
				rs.Reason = "declared check " + cs.Label + ": no matching run found"
			default:
				rs.Reason = cs.State
				if cs.Reason != "" {
					rs.Reason += ": " + cs.Reason
				}
			}
		case reqSupervisorReview:
			reviewRequirement(&rs, asg, explicit, hasCheck, submittedHead, rev)
		}
		if rs.State == "returned" {
			returned = true
		}
		if rs.State != "satisfied" {
			all = false
			c.Reasons = append(c.Reasons, requirementReason(rs))
		}
		c.Requirements = append(c.Requirements, rs)
	}
	switch {
	case returned:
		c.State = completionReturned
	case all:
		c.State = completionSatisfied
	}
	return c
}

func requirementReason(rs RequirementState) string {
	if rs.Type == reqCheck && rs.Reason != "" {
		return "check " + rs.Label + ": " + rs.State + " (" + rs.Reason + ")"
	}
	r := "requirement " + rs.Label + " (" + rs.Type + "): " + rs.State
	if rs.Reason != "" {
		r += " (" + rs.Reason + ")"
	}
	return r
}

// legacyAckPath is whether the assignment is decided with the legacy ack: a review or research assignment without
// declared requirements. Every other assignment with a supervisor_review is decided with review_assignment, never ack.
func legacyAckPath(asg store.Assignment) bool {
	return len(asg.Requirements) == 0 && (asg.Kind == "review" || asg.Kind == "research")
}

func reviewRequirement(rs *RequirementState, asg store.Assignment, explicit, hasCheck bool, submittedHead string, rev Revision) {
	if legacyAckPath(asg) {
		if asg.Ack != nil {
			rs.State, rs.By, rs.At = "satisfied", asg.Ack.By, asg.Ack.At
		} else {
			rs.Reason = "awaiting supervisor acknowledgement (ack): this legacy assignment is decided with ack, not review"
		}
		return
	}
	if asg.Submission == 0 {
		rs.Reason = "nothing submitted yet: waiting for report_done"
		return
	}
	var cur *store.AssignmentReview
	stale := 0
	for i := range asg.Reviews {
		rv := &asg.Reviews[i]
		if rv.RequirementID != rs.ID {
			continue
		}
		if rv.Submission == asg.Submission {
			cur = rv
		} else if rv.Submission > stale {
			stale = rv.Submission
		}
	}
	if cur == nil {
		rs.Reason = fmt.Sprintf("awaiting review of submission #%d", asg.Submission)
		if stale > 0 {
			rs.Reason += fmt.Sprintf(" (the review of #%d is stale)", stale)
		}
		return
	}
	rs.By, rs.At = cur.By, cur.At
	if cur.Decision == reviewReturn {
		rs.State = "returned"
		rs.Reason = fmt.Sprintf("returned for changes; waiting for a new submission after #%d", cur.Submission)
		if cur.Note != "" {
			rs.Reason += ": " + cur.Note
		}
		return
	}
	if hasCheck {
		switch {
		case submittedHead == "" || cur.Head != submittedHead:
			rs.By, rs.At = "", 0
			rs.Reason = "the submission was not a clean commit, so no review can bind to it"
			return
		case !rev.OK || rev.Dirty > 0 || rev.Head != submittedHead:
			rs.By, rs.At = "", 0
			rs.Reason = "the review applies to the submitted commit, which is no longer the current clean HEAD: report_done again"
			return
		}
	}
	rs.State = "satisfied"
}

// stateFromCompletion is the verification state of an assignment with declared requirements. Satisfied is
// "verified" when a check requirement is part of it, otherwise "reviewed"; anything pending is "unverified".
func stateFromCompletion(asg store.Assignment, c Completion) (string, []string) {
	if c.State == completionSatisfied {
		if bindsChecks(asg) {
			return "verified", []string{}
		}
		return "reviewed", []string{}
	}
	return "unverified", append([]string{}, c.Reasons...)
}

// checkRequirementsPending is whether a check requirement is not yet satisfied: what a report counts as a failed
// attempt for escalation, so a review still pending never does.
func checkRequirementsPending(c Completion) bool {
	for _, r := range c.Requirements {
		if r.Type == reqCheck && r.State != "satisfied" {
			return true
		}
	}
	return false
}

// ReviewResult is a decision's outcome: the stored review (its JSON fields stay flat) plus what this call did.
// Changed is false for a repeat of an already recorded decision. Delivered is set only when this call tried to tell
// the cat of a return: false means the decision was saved but the message did not reach the cat (Warning says so).
type ReviewResult struct {
	store.AssignmentReview
	Changed   bool   `json:"changed"`
	Delivered *bool  `json:"delivered,omitempty"`
	Warning   string `json:"warning,omitempty"`
}

// ReviewAssignment records a supervisor's (or the user's) decision on one supervisor_review requirement of a cat's
// assignment. The decision names the assignment and the submission it reviewed; both are compared with the current
// ones atomically with the write, so a decision on an older submission or a closed assignment is refused. A return
// tells the cat and keeps the assignment from completing until it submits again. from is the deciding cat (nil for
// the user); the assignee never decides on its own work.
func (m *Manager) ReviewAssignment(ctx context.Context, from *store.Agent, agentID, asgID string, submission int, reqID, decision, note string) (ReviewResult, error) {
	if decision != reviewApprove && decision != reviewReturn {
		return ReviewResult{}, badf("decision must be approve or return")
	}
	note = strings.TrimSpace(note)
	if decision == reviewReturn && note == "" {
		return ReviewResult{}, badf("a return needs a note saying what to change")
	}
	if from != nil && from.ID == agentID {
		return ReviewResult{}, badf("an agent cannot review its own work")
	}
	asg, err := m.DB.GetAssignment(ctx, asgID)
	if err != nil || asg.AgentID != agentID {
		return ReviewResult{}, store.ErrNotFound
	}
	if legacyAckPath(asg) {
		return ReviewResult{}, badf("this legacy %s assignment is decided with ack, not review_assignment", asg.Kind)
	}
	reqs, _ := effectiveRequirements(asg)
	found := false
	for _, r := range reqs {
		found = found || (r.ID == reqID && r.Type == reqSupervisorReview)
	}
	if !found {
		return ReviewResult{}, badf("the assignment has no supervisor_review requirement %q", reqID)
	}
	if decision == reviewApprove && bindsChecks(asg) && (asg.Report == nil || asg.Report.Head == "") && asg.Submission == submission {
		return ReviewResult{}, badf("submission #%d was reported with uncommitted changes, so it cannot be approved: have the cat commit and report_done again", submission)
	}
	by := "user"
	if from != nil {
		by = from.Name
	}
	rv, changed, err := m.DB.ReviewAssignment(ctx, agentID, asgID, submission, store.AssignmentReview{RequirementID: reqID, Decision: decision, By: by, Note: note})
	if err == store.ErrReviewClosed {
		return ReviewResult{AssignmentReview: rv}, badf("submission #%d was already returned (the whole submission is closed): wait for the cat's next report_done before deciding again", submission)
	}
	if err == store.ErrStaleReview {
		return ReviewResult{AssignmentReview: rv}, badf("stale review: the assignment is no longer active or its current submission is #%d, not #%d", asg.Submission, submission)
	}
	if err != nil {
		return ReviewResult{AssignmentReview: rv}, err
	}
	res := ReviewResult{AssignmentReview: rv, Changed: changed}
	a, _ := m.DB.GetAgent(ctx, agentID)
	m.Bus.Publish("assignment.updated", agentID, a.ProjectID, map[string]any{"id": asgID, "agent_id": agentID, "state": asg.State})
	if decision == reviewReturn && !changed {
		res.Warning = "already recorded; delivery not retried (if the first attempt failed, the cat has not seen this note: send it with send_message)"
	}
	if decision == reviewReturn && changed {
		text := fmt.Sprintf("Your report on assignment #%d was returned for changes: %s\nFix it, then call report_done again; the assignment stays incomplete until you do.", asg.Seq, note)
		if from != nil {
			_, err = m.SendCatMessage(ctx, CatSpec{From: *from, To: a, Kind: "prompt", Text: text, Deliver: text})
		} else {
			err = m.SendWithAttachments(ctx, agentID, text, nil)
		}
		delivered := err == nil
		res.Delivered = &delivered
		if err != nil {
			res.Warning = "decision saved, message not delivered: " + err.Error()
			slog.Warn("review return not delivered", "agent", agentID, "err", err)
		}
	}
	return res, nil
}
