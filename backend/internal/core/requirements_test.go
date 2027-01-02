package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func reviewReq() store.Requirement {
	return store.Requirement{ID: "rev", Type: "supervisor_review", Label: "Sign-off"}
}
func checkReq(label string) store.Requirement {
	return store.Requirement{ID: "c-" + label, Type: "check", Label: label, Params: map[string]any{"check": label}}
}

func TestNormalizeRejectsBadRequirements(t *testing.T) {
	t.Parallel()
	checks := []store.AssignmentCheck{{Label: "unit", Command: "go test"}}
	for name, tc := range map[string]struct {
		reqs []store.Requirement
		want string
	}{
		"unknown type":          {[]store.Requirement{{ID: "a", Type: "telepathy"}}, "unknown type"},
		"typo of later type":    {[]store.Requirement{{ID: "a", Type: "peer"}}, "unknown type"},
		"peer without reviewer": {[]store.Requirement{{ID: "a", Type: "peer_review"}}, "params.reviewer"},
		"missing id":            {[]store.Requirement{{Type: "supervisor_review"}}, "no id"},
		"duplicate id":          {[]store.Requirement{reviewReq(), reviewReq()}, "duplicate requirement id"},
		"undeclared check":      {[]store.Requirement{checkReq("lint")}, "not declared"},
		"check without ref":     {[]store.Requirement{{ID: "a", Type: "check"}}, "params.check"},
		"duplicate check id":    {[]store.Requirement{checkReq("unit"), checkReq("unit")}, "duplicate requirement id"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := normalizeAssignment(AssignmentSpec{Goal: "g", Kind: "general", Checks: checks, Requirements: tc.reqs})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
	n, err := normalizeAssignment(AssignmentSpec{Goal: "g", Kind: "general", Checks: checks, Deliverables: []string{" a ", ""}, Requirements: []store.Requirement{checkReq("unit"), reviewReq()}})
	if err != nil || len(n.Requirements) != 2 || !slices.Equal(n.Deliverables, []string{"a"}) {
		t.Fatalf("valid spec: %+v %v", n, err)
	}
}

// Nothing is created for a spec that is refused: no agent, no assignment.
func TestSpawnWithBadRequirementsCreatesNothing(t *testing.T) {
	t.Parallel()
	m, db, _, _ := newAssignmentFixture(t)
	ctx := context.Background()
	before, _ := db.ListAgents(ctx, "", "", false)
	_, err := m.SpawnAgent(ctx, SpawnSpec{Name: "New", Kind: "agent", Task: "t", Assignment: &AssignmentSpec{Goal: "g", Requirements: []store.Requirement{{ID: "x", Type: "nope"}}}})
	if err == nil {
		t.Fatal("expected refusal")
	}
	if after, _ := db.ListAgents(ctx, "", "", false); len(after) != len(before) {
		t.Fatalf("agents created: %d -> %d", len(before), len(after))
	}
}

func TestPlainSpawnOpensChecklessAssignment(t *testing.T) {
	t.Parallel()
	as, err := spawnAssignment(SpawnSpec{Task: "fix the bug"})
	if err != nil || as == nil || as.Goal != "fix the bug" || as.Kind != "code" || len(as.Checks) != 0 || len(as.Requirements) != 0 {
		t.Fatalf("plain spawn: %+v %v", as, err)
	}
}

func completionOf(asg store.Assignment, rev Revision, tasks []store.Task) Verification {
	return assessAssignment(asg, rev, tasks, "/wt")
}

func TestCompletionDerivation(t *testing.T) {
	t.Parallel()
	zero := 0
	clean2 := Revision{Head: "h2", OK: true}
	pass := func(head string) store.Task {
		id := "A"
		return store.Task{ID: "t", AssignmentID: &id, Command: "go test", Cwd: "/wt", State: "exited", ExitCode: &zero, HeadStart: head, HeadEnd: head, StartedAt: 1}
	}
	checks := []store.AssignmentCheck{{Label: "unit", Command: "go test"}}
	rv := func(seq int, decision, head string) store.AssignmentReview {
		return store.AssignmentReview{AssignmentID: "A", Submission: seq, RequirementID: "rev", Decision: decision, By: "Whiskers", Head: head}
	}
	rep := func(head string) *store.AssignmentReport { return &store.AssignmentReport{Summary: "done", Head: head} }

	proposal := store.Assignment{ID: "A", Kind: "general", Requirements: []store.Requirement{reviewReq()}}
	hybrid := store.Assignment{ID: "A", Kind: "general", Checks: checks, Requirements: []store.Requirement{checkReq("unit"), reviewReq()}}

	cases := map[string]struct {
		asg    store.Assignment
		rev    Revision
		tasks  []store.Task
		state  string // verification state
		comp   string // completion state
		reason string
	}{
		"proposal: nothing submitted":                                {proposal, Revision{}, nil, "unverified", "incomplete", "nothing submitted"},
		"proposal: submitted, not reviewed":                          {with(proposal, 1, rep(""), nil), Revision{}, nil, "unverified", "incomplete", "awaiting review of submission #1"},
		"proposal: approved, no git needed":                          {with(proposal, 1, rep(""), []store.AssignmentReview{rv(1, "approve", "")}), Revision{}, nil, "reviewed", "satisfied", ""},
		"proposal: resubmitted, old stale":                           {with(proposal, 2, rep(""), []store.AssignmentReview{rv(1, "approve", "")}), Revision{}, nil, "unverified", "incomplete", "#1 is stale"},
		"proposal: returned blocks":                                  {with(proposal, 1, rep(""), []store.AssignmentReview{rv(1, "return", "")}), Revision{}, nil, "unverified", "returned", "returned for changes"},
		"proposal: legacy ack is not a review":                       {with(proposal, 1, rep(""), nil), Revision{}, nil, "unverified", "incomplete", ""},
		"hybrid: checks pass, no review":                             {with(hybrid, 1, rep("h2"), nil), clean2, []store.Task{pass("h2")}, "unverified", "incomplete", "awaiting review"},
		"hybrid: both satisfied":                                     {with(hybrid, 1, rep("h2"), []store.AssignmentReview{rv(1, "approve", "h2")}), clean2, []store.Task{pass("h2")}, "verified", "satisfied", ""},
		"hybrid: review only, check missing":                         {with(hybrid, 1, rep("h2"), []store.AssignmentReview{rv(1, "approve", "h2")}), clean2, nil, "unverified", "incomplete", "no matching run"},
		"hybrid: later HEAD passes checks, old review not inherited": {with(hybrid, 1, rep("h1"), []store.AssignmentReview{rv(1, "approve", "h1")}), clean2, []store.Task{pass("h2")}, "unverified", "incomplete", "no longer the current clean HEAD"},
		"hybrid: submitted dirty cannot bind":                        {with(hybrid, 1, rep(""), []store.AssignmentReview{rv(1, "approve", "")}), clean2, []store.Task{pass("h2")}, "unverified", "incomplete", "not a clean commit"},
		"hybrid: returned":                                           {with(hybrid, 1, rep("h2"), []store.AssignmentReview{rv(1, "return", "h2")}), clean2, []store.Task{pass("h2")}, "unverified", "returned", ""},
		"code without checks never satisfied":                        {store.Assignment{ID: "A", Kind: "code"}, clean2, nil, "unverified", "incomplete", "no requirements"},
		"checkless general default is review":                        {store.Assignment{ID: "A", Kind: "general"}, Revision{}, nil, "unverified", "incomplete", "nothing submitted"},
		"legacy ack still reviews research":                          {store.Assignment{ID: "A", Kind: "research", Ack: &store.AssignmentAck{By: "W"}}, Revision{}, nil, "reviewed", "satisfied", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			v := completionOf(tc.asg, tc.rev, tc.tasks)
			if v.State != tc.state || v.Completion.State != tc.comp {
				t.Fatalf("state %q completion %q, want %q/%q: %+v", v.State, v.Completion.State, tc.state, tc.comp, v)
			}
			if tc.reason != "" && !strings.Contains(strings.Join(v.Completion.Reasons, ";")+strings.Join(v.Reasons, ";"), tc.reason) {
				t.Fatalf("reasons %v / %v lack %q", v.Completion.Reasons, v.Reasons, tc.reason)
			}
			if tc.state == "unverified" && v.State == "verified" {
				t.Fatal("early success")
			}
		})
	}
}

func with(a store.Assignment, submission int, rep *store.AssignmentReport, reviews []store.AssignmentReview) store.Assignment {
	a.Submission, a.Report, a.Reviews = submission, rep, reviews
	return a
}

// A legacy non-code assignment that lists checks keeps them informational: no requirement, no imperative in the brief.
func TestLegacyNonCodeChecksAreInformational(t *testing.T) {
	t.Parallel()
	asg := store.Assignment{ID: "A", Seq: 1, Kind: "research", Goal: "survey", Checks: []store.AssignmentCheck{{Label: "x", Command: "go test ./..."}}}
	v := completionOf(asg, Revision{Head: "h", OK: true}, nil)
	if len(v.Checks) != 1 || !v.Checks[0].Informational || len(v.Completion.Requirements) != 1 || v.Completion.Requirements[0].Type != "supervisor_review" {
		t.Fatalf("checks must be informational: %+v", v)
	}
	b := assignmentBrief(asg, "/wt")
	for _, bad := range []string{"Commit your work", "verifies this assignment", "hecks (run each"} {
		if strings.Contains(b, bad) {
			t.Fatalf("brief has imperative %q:\n%s", bad, b)
		}
	}
	if !strings.Contains(b, "informational") || !strings.Contains(b, "go test ./...") {
		t.Fatalf("brief:\n%s", b)
	}
}

func TestBriefListsRequirementsAndPendingReview(t *testing.T) {
	t.Parallel()
	asg := store.Assignment{ID: "A", Seq: 2, Kind: "general", Goal: "invoice", Constraints: "no PII", Deliverables: []string{"pdf"},
		Checks: []store.AssignmentCheck{{Label: "unit", Command: "go test"}}, Requirements: []store.Requirement{checkReq("unit"), reviewReq()}}
	b := assignmentBrief(asg, "/wt")
	for _, want := range []string{"Constraints: no PII", "- pdf", "c-unit [check] unit", "rev [supervisor_review] Sign-off", "report_done does not complete this assignment by itself", "Commit your work before starting the checks", "A return keeps the assignment incomplete"} {
		if !strings.Contains(b, want) {
			t.Fatalf("brief lacks %q:\n%s", want, b)
		}
	}
}

// Decisions name the assignment and submission; a stale pair, a closed assignment and self review are refused, and a
// return holds completion until the cat submits again.
func TestReviewAssignmentLifecycle(t *testing.T) {
	t.Parallel()
	m, db, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	asg, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "proposal", Kind: "general", Requirements: []store.Requirement{reviewReq()}})
	if err != nil {
		t.Fatal(err)
	}
	review := func(seq int, decision, note string) error {
		_, err := m.ReviewAssignment(ctx, &parent, kid.ID, asg.ID, seq, "rev", decision, note)
		return err
	}
	if err := review(0, "approve", ""); err == nil {
		t.Fatal("review before any submission must be refused")
	}
	if _, err := m.RecordReport(ctx, kid, "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReviewAssignment(ctx, &kid, kid.ID, asg.ID, 1, "rev", "approve", ""); err == nil {
		t.Fatal("self review must be refused")
	}
	if err := review(2, "approve", ""); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("wrong submission: %v", err)
	}
	if err := review(1, "approve", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != "satisfied" || v.State != "reviewed" {
		t.Fatalf("after approve: %+v", v)
	}
	if _, err := m.RecordReport(ctx, kid, "v2"); err != nil { // resubmission resets the review
		t.Fatal(err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != "incomplete" {
		t.Fatalf("after resubmit: %+v", v.Completion)
	}
	if err := review(2, "return", ""); err == nil {
		t.Fatal("return needs a note")
	}
	if err := review(2, "return", "add totals"); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != "returned" || v.State != "unverified" {
		t.Fatalf("after return: %+v", v)
	}
	if err := review(2, "approve", ""); err == nil || !strings.Contains(err.Error(), "already returned") {
		t.Fatalf("approve after return on the same submission must be refused: %v", err)
	}
	if err := review(2, "return", "add totals"); err != nil { // repeating the decision is a no-op
		t.Fatal(err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != "returned" {
		t.Fatalf("a refused or repeated decision must leave the return: %+v", v.Completion)
	}
	if _, err := m.RecordReport(ctx, kid, "v3"); err != nil {
		t.Fatal(err)
	}
	if err := review(2, "approve", ""); err == nil {
		t.Fatal("old submission is stale after resubmission")
	}
	if err := review(3, "approve", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != "satisfied" {
		t.Fatalf("approve on the resubmission: %+v", v.Completion)
	}
	next, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "next"})
	if err != nil {
		t.Fatal(err)
	}
	if err := review(3, "approve", ""); err == nil {
		t.Fatalf("closed assignment (next %s) must refuse a review", next.ID)
	}
	if _, err := m.ReviewAssignment(ctx, &parent, kid.ID, "nope", 1, "rev", "approve", ""); err == nil {
		t.Fatal("unknown assignment")
	}
	_ = db
}

// Legacy ack is refused on an assignment that declares requirements; explicit reviews are the only path there.
func TestAckRefusedWithRequirements(t *testing.T) {
	t.Parallel()
	m, _, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	asg, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "p", Kind: "general", Requirements: []store.Requirement{reviewReq()}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AckAssignment(ctx, kid.ID, asg.ID, "W", ""); err == nil {
		t.Fatal("ack must be refused")
	}
}

// Ack belongs to legacy review/research only: never to the default general assignment, and never over a return.
func TestAckOnlyForLegacyReviewResearch(t *testing.T) {
	t.Parallel()
	m, _, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	gen, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "p", Kind: "general"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AckAssignment(ctx, kid.ID, gen.ID, "W", ""); err == nil || !strings.Contains(err.Error(), "review_assignment") {
		t.Fatalf("ack on default general must be refused: %v", err)
	}
	acked := store.Assignment{ID: "G", Kind: "general", Submission: 1, Ack: &store.AssignmentAck{By: "W"}}
	if c := deriveCompletion(acked, Revision{}, nil); c.State != completionIncomplete {
		t.Fatalf("a stray ack must not satisfy general: %+v", c)
	}
	acked.Submission = 0
	if c := deriveCompletion(acked, Revision{}, nil); c.State != completionIncomplete {
		t.Fatalf("a stray ack must not satisfy general before any report: %+v", c)
	}
	res, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "look", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordReport(ctx, kid, "found"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReviewAssignment(ctx, &parent, kid.ID, res.ID, 1, "review", "return", "dig deeper"); err == nil || !strings.Contains(err.Error(), "ack") {
		t.Fatalf("review on a legacy research assignment must be refused and point to ack: %v", err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.Path != "ack" || v.Completion.State != completionIncomplete {
		t.Fatalf("legacy path: %+v", v.Completion)
	} else if r := v.Completion.Requirements[0].Reason; !strings.Contains(r, "ack") {
		t.Fatalf("reason must name the ack path: %q", r)
	}
	if _, err := m.AckAssignment(ctx, kid.ID, res.ID, "W", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != completionSatisfied || v.State != "reviewed" {
		t.Fatalf("ack satisfies legacy research: %+v", v)
	}
}

// completion.path tells the UI which buttons apply.
func TestCompletionPath(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		asg  store.Assignment
		path string
	}{
		"default general":       {store.Assignment{Kind: "general"}, "review"},
		"explicit review":       {store.Assignment{Kind: "code", Requirements: []store.Requirement{reviewReq()}}, "review"},
		"legacy research":       {store.Assignment{Kind: "research"}, "ack"},
		"legacy review":         {store.Assignment{Kind: "review"}, "ack"},
		"explicit on review":    {store.Assignment{Kind: "review", Requirements: []store.Requirement{reviewReq()}}, "review"},
		"code with only checks": {store.Assignment{Kind: "code", Checks: []store.AssignmentCheck{{Label: "a", Command: "x"}}}, ""},
	} {
		if got := deriveCompletion(tc.asg, Revision{}, nil).Path; got != tc.path {
			t.Errorf("%s: path %q, want %q", name, got, tc.path)
		}
	}
}

// A return on one requirement closes the whole submission across review types: a peer's decision on another requirement
// of it is refused in the same transaction, and a repeat of the return changes nothing and says so.
func TestReturnClosesAcrossReviewTypes(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	asg, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "g", Kind: "general", Requirements: []store.Requirement{
		{ID: "sup", Type: "supervisor_review"},
		{ID: "pr", Type: "peer_review", Params: map[string]any{"reviewer": "Rev"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "v1"); err != nil {
		t.Fatal(err)
	}
	first, err := c.m.ReviewAssignment(ctx, &c.parent, c.kid.ID, asg.ID, 1, "sup", "return", "fix the totals")
	if err != nil || !first.Changed {
		t.Fatalf("return A: %+v %v", first, err)
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "pr", "approve", ""); err == nil || !strings.Contains(err.Error(), "already returned") {
		t.Fatalf("approve B after return A must be refused: %v", err)
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "pr", "return", "and the dates"); err == nil || !strings.Contains(err.Error(), "already returned") {
		t.Fatalf("return B after return A must be refused: %v", err)
	}
	again, err := c.m.ReviewAssignment(ctx, &c.parent, c.kid.ID, asg.ID, 1, "sup", "return", "fix the totals")
	if err != nil || again.Changed || again.At != first.At {
		t.Fatalf("repeat return must be a no-op: %+v %v", again, err)
	}
	v, _ := c.m.AssignmentVerification(ctx, c.kid.ID)
	if v.Completion.State != "returned" || v.Completion.Requirements[1].State == "satisfied" {
		t.Fatalf("completion after refused decisions: %+v", v.Completion)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "v2"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 2, "pr", "approve", ""); err != nil {
		t.Fatalf("a new submission reopens review: %v", err)
	}
}

// A return on any requirement closes the whole submission, a repeat is reported unchanged by the transaction itself,
// and the next submission reopens every requirement.
func TestReturnClosesWholeSubmission(t *testing.T) {
	t.Parallel()
	m, db, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	asg, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "p", Kind: "general", Requirements: []store.Requirement{
		{ID: "a", Type: "supervisor_review", Label: "A"}, {ID: "b", Type: "supervisor_review", Label: "B"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordReport(ctx, kid, "v1"); err != nil {
		t.Fatal(err)
	}
	review := func(seq int, req, decision, note string) error {
		_, err := m.ReviewAssignment(ctx, &parent, kid.ID, asg.ID, seq, req, decision, note)
		return err
	}
	if err := review(1, "a", "return", "fix"); err != nil {
		t.Fatal(err)
	}
	if err := review(1, "b", "approve", ""); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("approve of B after a return of A must be refused: %v", err)
	}
	if err := review(1, "b", "return", "x"); err == nil {
		t.Fatal("a second return on the closed submission must be refused")
	}
	_, changed, err := db.ReviewAssignment(ctx, kid.ID, asg.ID, 1, store.AssignmentReview{RequirementID: "a", Decision: "return", By: "W", Note: "fix"})
	if err != nil || changed {
		t.Fatalf("repeat return: changed=%v err=%v", changed, err)
	}
	if err := review(1, "a", "return", "fix"); err != nil {
		t.Fatalf("repeat return must be a no-op: %v", err)
	}
	if _, err := m.RecordReport(ctx, kid, "v2"); err != nil {
		t.Fatal(err)
	}
	if err := review(2, "a", "approve", ""); err != nil {
		t.Fatal(err)
	}
	if err := review(2, "b", "approve", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != completionSatisfied {
		t.Fatalf("both approved on the resubmission: %+v", v.Completion)
	}
}

// A return whose message cannot be delivered is still saved, and says so; a retry only returns the stored decision
// and never claims the cat was told.
func TestReturnDeliveryFailureIsExplicit(t *testing.T) {
	t.Parallel()
	m, _, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	asg, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "p", Kind: "general"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordReport(ctx, kid, "v1"); err != nil {
		t.Fatal(err)
	}
	ghost := store.Agent{ID: "ghost", Name: "Ghost", Kind: "purrvisor"} // not a known cat: delivery fails
	res, err := m.ReviewAssignment(ctx, &ghost, kid.ID, asg.ID, 1, "review", "return", "add totals")
	if err != nil {
		t.Fatalf("a saved decision must not be an error: %v", err)
	}
	if !res.Changed || res.Delivered == nil || *res.Delivered || !strings.Contains(res.Warning, "decision saved, message not delivered") {
		t.Fatalf("failed delivery must be explicit: %+v", res)
	}
	if v, _ := m.AssignmentVerification(ctx, kid.ID); v.Completion.State != completionReturned {
		t.Fatalf("the return must be stored: %+v", v.Completion)
	}
	retry, err := m.ReviewAssignment(ctx, &ghost, kid.ID, asg.ID, 1, "review", "return", "add totals")
	if err != nil {
		t.Fatal(err)
	}
	if retry.Changed || retry.Delivered != nil || !strings.Contains(retry.Warning, "already recorded; delivery not retried") {
		t.Fatalf("a retry must not claim delivery: %+v", retry)
	}
}

// A peer's return closes the submission for every review type: the supervisor's approval and the user's sign-off of other
// requirements are refused, a repeat of the return is a no-op, and no decision crosses between types.
func TestPeerReturnClosesSupervisorAndSignOff(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	asg, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "g", Kind: "general", Requirements: []store.Requirement{
		{ID: "pr", Type: "peer_review", Params: map[string]any{"reviewer": "Rev"}},
		{ID: "sup", Type: "supervisor_review"},
		{ID: "sign", Type: "human_signoff"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "pr", "return", "fix it"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.ReviewAssignment(ctx, &c.parent, c.kid.ID, asg.ID, 1, "sup", "approve", ""); err == nil || !strings.Contains(err.Error(), "already returned") {
		t.Fatalf("supervisor approve after a peer return: %v", err)
	}
	if _, err := c.m.SignOffAssignment(ctx, c.kid.ID, asg.ID, 1, "sign", "approve", ""); err == nil || !strings.Contains(err.Error(), "already returned") {
		t.Fatalf("sign-off after a peer return: %v", err)
	}
	again, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "pr", "return", "fix it")
	if err != nil || again.Changed || again.Delivered != nil {
		t.Fatalf("repeat peer return must change nothing and tell nobody again: %+v %v", again, err)
	}
	if _, err := c.m.ReviewAssignment(ctx, &c.parent, c.kid.ID, asg.ID, 1, "sign", "approve", ""); err == nil {
		t.Fatal("a supervisor decision must never reach the sign-off")
	}
	if _, err := c.m.SignOffAssignment(ctx, c.kid.ID, asg.ID, 1, "sup", "approve", ""); err == nil {
		t.Fatal("a sign-off must never reach the supervisor review")
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "sup", "approve", ""); err == nil {
		t.Fatal("a peer decision must never reach the supervisor review")
	}
	v, _ := c.m.AssignmentVerification(ctx, c.kid.ID)
	if v.Completion.State != "returned" {
		t.Fatalf("completion: %+v", v.Completion)
	}
	for _, r := range v.Completion.Requirements {
		if r.State == "satisfied" {
			t.Fatalf("no requirement may be satisfied on a returned submission: %+v", r)
		}
	}
}

// not the reviewer, and a cat of another project.
type g2Cast struct {
	m                                         *Manager
	db                                        *store.DB
	parent, kid, peer, other, outsider, alone store.Agent
}

func g2Fixture(t *testing.T) g2Cast {
	t.Helper()
	m, db, _, parent := newAssignmentFixture(t)
	ctx := context.Background()
	p1, err := db.CreateProject(ctx, store.Project{Name: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := db.CreateProject(ctx, store.Project{Name: "p2"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, projectID string) store.Agent {
		a, err := db.CreateAgent(ctx, store.Agent{Name: name, Kind: "agent", ParentID: parent.ID, ProjectID: projectID, NodeID: m.NodeID, AccountID: parent.AccountID, Status: "idle"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	return g2Cast{m: m, db: db, parent: parent, kid: mk("Asg", p1.ID), peer: mk("Rev", p1.ID), other: mk("Third", p1.ID),
		outsider: mk("Out", p2.ID), alone: mk("Lone", "")}
}

func peerReq(reviewer string) []store.Requirement {
	return []store.Requirement{{ID: "pr", Type: "peer_review", Params: map[string]any{"reviewer": reviewer}}}
}

// A peer decision names the assignment and submission; self, wrong, outside, stale and closed are refused, and the
// same refusals hold over REST, where a peer review is never decided.
func TestPeerReviewRefusals(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	for name, ref := range map[string]string{"unknown reviewer": "Nobody", "assignee names itself": "Asg", "reviewer of another project": "Out"} {
		if _, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "g", Kind: "general", Requirements: peerReq(ref)}); err == nil {
			t.Fatalf("%s: assignment opened", name)
		}
	}
	asg, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "g", Kind: "general", Requirements: peerReq("Rev")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "v1"); err != nil {
		t.Fatal(err)
	}
	decide := func(from store.Agent, seq int) error {
		_, err := c.m.PeerReviewAssignment(ctx, from, asg.ID, seq, "pr", "approve", "")
		return err
	}
	if err := decide(c.kid, 1); err == nil || !strings.Contains(err.Error(), "own work") {
		t.Fatalf("self review: %v", err)
	}
	if err := decide(c.other, 1); err == nil || !strings.Contains(err.Error(), "not the reviewer") {
		t.Fatalf("wrong reviewer: %v", err)
	}
	if err := decide(c.outsider, 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cat of another project: %v", err)
	}
	if err := decide(c.peer, 2); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale submission: %v", err)
	}
	if _, err := c.m.ReviewAssignment(ctx, nil, c.kid.ID, asg.ID, 1, "pr", "approve", ""); err == nil || !strings.Contains(err.Error(), "peer_review") {
		t.Fatalf("user REST must not decide a peer review: %v", err)
	}
	if v, _ := c.m.AssignmentVerification(ctx, c.kid.ID); v.Completion.State != "incomplete" {
		t.Fatalf("refused decisions changed completion: %+v", v.Completion)
	}
	if err := decide(c.peer, 1); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.m.AssignmentVerification(ctx, c.kid.ID); v.Completion.State != "satisfied" || v.State != "reviewed" {
		t.Fatalf("after peer approval: %+v", v)
	}
	if _, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "next"}); err != nil {
		t.Fatal(err)
	}
	if err := decide(c.peer, 1); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("closed assignment: %v", err)
	}
}

// A return holds completion until the cat submits again; the old review then counts as stale and the peer must decide the
// new submission.
func TestPeerReturnThenResubmit(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	asg, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "g", Kind: "general", Requirements: peerReq("Rev")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "pr", "return", " "); err == nil {
		t.Fatal("a return needs a note")
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "pr", "return", "add the totals"); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.m.AssignmentVerification(ctx, c.kid.ID); v.Completion.State != "returned" || v.State != "unverified" {
		t.Fatalf("after return: %+v", v)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "v2"); err != nil {
		t.Fatal(err)
	}
	v, _ := c.m.AssignmentVerification(ctx, c.kid.ID)
	if v.Completion.State != "incomplete" || v.Completion.Submission != 2 || v.Completion.Requirements[0].State != "pending" {
		t.Fatalf("after resubmit: %+v", v.Completion)
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 1, "pr", "approve", ""); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("the returned submission cannot be approved: %v", err)
	}
	if _, err := c.m.PeerReviewAssignment(ctx, c.peer, asg.ID, 2, "pr", "approve", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.m.AssignmentVerification(ctx, c.kid.ID); v.Completion.State != "satisfied" {
		t.Fatalf("after second approval: %+v", v.Completion)
	}
}

// A human sign-off is the user's alone and grants nothing: no agent may give it, it replaces no supervisor review, and
// the cat gets no merge permission or approval from it.
func TestSignOffGrantsNoAction(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	asg, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "g", Kind: "general", Requirements: []store.Requirement{
		{ID: "sup", Type: "supervisor_review"}, {ID: "sign", Type: "human_signoff", Label: "Client sign-off"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "v1"); err != nil {
		t.Fatal(err)
	}
	for _, from := range []*store.Agent{&c.parent, &c.kid} {
		if _, err := c.m.ReviewAssignment(ctx, from, c.kid.ID, asg.ID, 1, "sign", "approve", ""); err == nil {
			t.Fatalf("agent %s gave a human sign-off", from.Name)
		}
	}
	before, _ := c.db.GetAgent(ctx, c.kid.ID)
	if _, err := c.m.SignOffAssignment(ctx, c.kid.ID, asg.ID, 1, "sign", "approve", ""); err != nil {
		t.Fatal(err)
	}
	v, _ := c.m.AssignmentVerification(ctx, c.kid.ID)
	if v.Completion.State != "incomplete" || v.State != "unverified" {
		t.Fatalf("sign-off must not satisfy the supervisor review: %+v", v)
	}
	if got := v.Completion.Requirements; got[0].State != "pending" || got[1].State != "satisfied" {
		t.Fatalf("requirements: %+v", got)
	}
	after, _ := c.db.GetAgent(ctx, c.kid.ID)
	if agentSettingBool(after, "can_merge") || agentSettingBool(before, "can_merge") || string(after.Settings) != string(before.Settings) {
		t.Fatalf("sign-off changed the cat's settings: %s -> %s", before.Settings, after.Settings)
	}
	if a, _ := c.db.GetAssignment(ctx, asg.ID); a.Ack != nil {
		t.Fatal("sign-off recorded a legacy acknowledgement")
	}
	if _, err := c.m.ReviewAssignment(ctx, &c.parent, c.kid.ID, asg.ID, 1, "sup", "approve", ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.m.AssignmentVerification(ctx, c.kid.ID); v.Completion.State != "satisfied" || v.State != "reviewed" {
		t.Fatalf("both decisions given: %+v", v)
	}
}

// Evidence is a claim: any well-formed reference satisfies it, nothing is fetched or checked, and each submission
// carries its own claims.
func TestEvidenceIsClaimedNotChecked(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	for name, bad := range map[string]store.AssignmentEvidence{"unknown kind": {Kind: "video", Ref: "x"}, "empty ref": {Kind: "file", Ref: "  "}} {
		if _, err := NormalizeEvidence([]store.AssignmentEvidence{bad}); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	claims, err := NormalizeEvidence([]store.AssignmentEvidence{{Kind: " link ", Ref: " https://example.invalid/never-fetched "}, {Kind: "note", Ref: "phoned the client"}})
	if err != nil || claims[0].Kind != "link" || claims[0].Ref != "https://example.invalid/never-fetched" || claims[1].Kind != "note" {
		t.Fatalf("normalized: %+v %v", claims, err)
	}
	if _, err := c.m.OpenAssignment(ctx, c.kid, AssignmentSpec{Goal: "g", Kind: "general", Requirements: []store.Requirement{{ID: "ev", Type: "evidence"}}}); err != nil {
		t.Fatal(err)
	}
	state := func() RequirementState {
		v, _ := c.m.AssignmentVerification(ctx, c.kid.ID)
		return v.Completion.Requirements[0]
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "no refs"); err != nil {
		t.Fatal(err)
	}
	if rs := state(); rs.State != "pending" || !strings.Contains(rs.Reason, "no evidence claimed") {
		t.Fatalf("no refs: %+v", rs)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "with refs", claims...); err != nil {
		t.Fatal(err)
	}
	if rs := state(); rs.State != "satisfied" || !strings.Contains(rs.Reason, "not verified") {
		t.Fatalf("with refs: %+v", rs)
	}
	if _, err := c.m.RecordReport(ctx, c.kid, "resubmitted without refs"); err != nil {
		t.Fatal(err)
	}
	if rs := state(); rs.State != "pending" {
		t.Fatalf("a new submission carries its own claims: %+v", rs)
	}
	if _, err := c.m.RecordReport(ctx, c.alone, "no assignment", claims...); err == nil {
		t.Fatal("evidence without an assignment must be refused")
	}
}

// Checks, supervisor, peer and sign-off requirements together: verified only when all four hold, every pending one
// named by the derived completion, and the brief names each requirement.
func TestHybridRequirementsReconcile(t *testing.T) {
	t.Parallel()
	checks := []store.AssignmentCheck{{Label: "unit", Command: "go test"}}
	reqs := []store.Requirement{checkReq("unit"), {ID: "ev", Type: "evidence", Label: "Invoice refs"},
		{ID: "pr", Type: "peer_review", Label: "Peer review by Rev", Params: map[string]any{"reviewer": "R1"}},
		{ID: "hs", Type: "human_signoff", Label: "Client sign-off"}}
	aid, zero := "A", 0
	base := store.Assignment{ID: "A", Seq: 1, Kind: "general", Goal: "invoice", Checks: checks, Requirements: reqs}
	clean := Revision{Head: "h2", OK: true}
	pass := store.Task{ID: "t", AssignmentID: &aid, Command: "go test", Cwd: "/wt", State: "exited", ExitCode: &zero, HeadStart: "h2", HeadEnd: "h2", StartedAt: 1}
	rv := func(req string) store.AssignmentReview {
		return store.AssignmentReview{AssignmentID: "A", Submission: 1, RequirementID: req, Decision: "approve", By: "x", Head: "h2"}
	}
	submitted := with(base, 1, &store.AssignmentReport{Summary: "invoice", Head: "h2"}, []store.AssignmentReview{rv("pr"), rv("hs")})
	submitted.Evidence = []store.AssignmentEvidence{{Kind: "file", Ref: "invoice.pdf"}}

	done := assessAssignment(submitted, clean, []store.Task{pass}, "/wt")
	if done.State != "verified" || done.Completion.State != "satisfied" || len(done.Completion.Reasons) != 0 {
		t.Fatalf("all four hold: %+v", done)
	}
	noEvidence := submitted
	noEvidence.Evidence = nil
	noPeer := with(base, 1, submitted.Report, []store.AssignmentReview{rv("hs")})
	noPeer.Evidence = submitted.Evidence
	for name, tc := range map[string]struct {
		asg    store.Assignment
		reason string
	}{
		"no evidence": {noEvidence, "no evidence claimed"},
		"no peer":     {noPeer, "awaiting review of submission #1"},
		"no sign-off": {with(base, 1, submitted.Report, []store.AssignmentReview{rv("pr")}), "Client sign-off"},
	} {
		v := assessAssignment(tc.asg, clean, []store.Task{pass}, "/wt")
		if v.State == "verified" || v.Completion.State != "incomplete" || !strings.Contains(strings.Join(v.Completion.Reasons, ";"), tc.reason) {
			t.Fatalf("%s: %+v", name, v)
		}
		pending := 0
		for _, r := range v.Completion.Requirements {
			if r.State != "satisfied" {
				pending++
			}
		}
		if pending != len(v.Completion.Reasons) {
			t.Fatalf("%s: %d pending but reasons %v", name, pending, v.Completion.Reasons)
		}
	}
	b := assignmentBrief(submitted, "/wt")
	for _, want := range []string{"c-unit [check]", "ev [evidence]", "pr [peer_review] Peer review by Rev", "hs [human_signoff] Client sign-off", "ev (evidence): pass evidence to report_done", "pr (peer_review, Peer review by Rev): the named cat", "hs (human_signoff): only the user"} {
		if !strings.Contains(b, want) {
			t.Fatalf("brief lacks %q:\n%s", want, b)
		}
	}
}

// Only required checks are ordered in the brief and only they count toward escalation.
func TestExplicitSubsetOfChecks(t *testing.T) {
	t.Parallel()
	asg := store.Assignment{ID: "A", Seq: 1, Kind: "code", Goal: "g",
		Checks:       []store.AssignmentCheck{{Label: "unit", Command: "go test"}, {Label: "lint", Command: "golangci-lint run"}},
		Requirements: []store.Requirement{checkReq("unit")}}
	b := assignmentBrief(asg, "/wt")
	req, ref, _ := strings.Cut(b, "Reference commands")
	if !strings.Contains(req, "Required checks") || !strings.Contains(req, "- unit: go test") || strings.Contains(req, "golangci-lint") {
		t.Fatalf("required section wrong:\n%s", b)
	}
	if !strings.Contains(ref, "informational") || !strings.Contains(ref, "- lint: golangci-lint run") {
		t.Fatalf("reference section wrong:\n%s", b)
	}
	fail := 1
	var tasks []store.Task
	for i := 0; i < EscalateAfter; i++ {
		tasks = append(tasks, store.Task{AssignmentID: &asg.ID, Command: "golangci-lint run", Cwd: "/wt", State: "failed", ExitCode: &fail, StartedAt: int64(i + 1)})
	}
	if esc, _ := escalationFor(asg, tasks, "/wt"); esc {
		t.Fatal("failed informational runs must not escalate")
	}
	for i := range tasks {
		tasks[i].Command = "go test"
	}
	if esc, _ := escalationFor(asg, tasks, "/wt"); !esc {
		t.Fatal("failed required runs must escalate")
	}
}

// Legacy default requirements bind by position, so two checks sharing a label stay distinct.
func TestLegacyDuplicateLabelsStayDistinct(t *testing.T) {
	t.Parallel()
	root := "/wt"
	zero := 0
	asg := store.Assignment{ID: "A", Kind: "code", Checks: []store.AssignmentCheck{{Label: "check", Command: "go test"}, {Label: "check", Command: "go vet"}}}
	tasks := []store.Task{{AssignmentID: &asg.ID, Command: "go test", Cwd: root, State: "exited", ExitCode: &zero, HeadStart: "h", HeadEnd: "h", StartedAt: 1}}
	v := assessAssignment(asg, Revision{OK: true, Head: "h"}, tasks, root)
	if v.State != "unverified" || v.Completion.State == completionSatisfied {
		t.Fatalf("one of two same-labelled checks missing: state %s, completion %+v", v.State, v.Completion)
	}
	if len(v.Completion.Requirements) != 2 || v.Completion.Requirements[0].State != "satisfied" || v.Completion.Requirements[1].State == "satisfied" {
		t.Fatalf("requirements %+v", v.Completion.Requirements)
	}
}

// A code assignment without declared requirements still derives its checks, as before G2.
func TestCodeDefaultsUnchanged(t *testing.T) {
	t.Parallel()
	reqs, explicit := effectiveRequirements(store.Assignment{Kind: "code", Checks: []store.AssignmentCheck{{Label: "unit", Command: "go test"}}})
	if explicit || len(reqs) != 1 || reqs[0].Type != "check" || reqs[0].Params["check"] != "unit" {
		t.Fatalf("code defaults: %+v explicit=%v", reqs, explicit)
	}
}

// A peer reviewer that is not a cat of the project refuses the spawn before any cat exists.
func TestSpawnRefusesUnknownPeerReviewer(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	before, _ := c.db.ListAgents(ctx, "", "", false)
	_, err := c.m.SpawnAgent(ctx, SpawnSpec{Name: "New", Kind: "agent", ProjectID: c.outsider.ProjectID, Task: "t",
		Assignment: &AssignmentSpec{Goal: "g", Kind: "general", Requirements: peerReq("Rev")}})
	if err == nil || !strings.Contains(err.Error(), "not a cat in this project") {
		t.Fatalf("err %v", err)
	}
	if after, _ := c.db.ListAgents(ctx, "", "", false); len(after) != len(before) {
		t.Fatalf("agents created: %d -> %d", len(before), len(after))
	}
}

func withEvidence(a store.Assignment, ev ...store.AssignmentEvidence) store.Assignment {
	a.Evidence = ev
	return a
}

// Evidence alone is a claim nobody checked: its submission is satisfied, but the verdict is unverified with a reason.
// A reviewer or a passing check gives the verdict its meaning.
func TestEvidenceOnlyIsUnverified(t *testing.T) {
	t.Parallel()
	ev := []store.AssignmentEvidence{{Kind: "note", Ref: "phoned the client"}}
	rep := &store.AssignmentReport{Summary: "done", Head: ""}
	evReq := store.Requirement{ID: "ev", Type: "evidence", Label: "ev"}
	clean := Revision{Head: "h2", OK: true}
	zero := 0
	pass := store.Task{ID: "t", AssignmentID: ptr("A"), Command: "go test", Cwd: "/wt", State: "exited", ExitCode: &zero, HeadStart: "h2", HeadEnd: "h2", StartedAt: 1}

	alone := with(store.Assignment{ID: "A", Kind: "general", Requirements: []store.Requirement{evReq}}, 1, rep, nil)
	v := completionOf(withEvidence(alone, ev...), Revision{}, nil)
	if v.Completion.State != completionSatisfied || v.State != "unverified" || !strings.Contains(v.Reasons[0], "not verified") {
		t.Fatalf("evidence only: %+v", v)
	}

	withReview := with(store.Assignment{ID: "A", Kind: "general", Requirements: []store.Requirement{evReq, reviewReq()}}, 1, rep, []store.AssignmentReview{
		{AssignmentID: "A", Submission: 1, RequirementID: "rev", Decision: "approve", By: "Whiskers"}})
	if v := completionOf(withEvidence(withReview, ev...), Revision{}, nil); v.State != "reviewed" {
		t.Fatalf("evidence with a reviewer: %+v", v)
	}

	withCheck := with(store.Assignment{ID: "A", Kind: "general", Checks: []store.AssignmentCheck{{Label: "unit", Command: "go test"}},
		Requirements: []store.Requirement{checkReq("unit"), evReq}}, 1, &store.AssignmentReport{Head: "h2"}, nil)
	if v := completionOf(withEvidence(withCheck, ev...), clean, []store.Task{pass}); v.State != "verified" {
		t.Fatalf("evidence with a passing check: %+v", v)
	}
}

// With checks, evidence binds to the clean HEAD that was submitted, as a review does: evidence for another HEAD, a
// dirty tree, or a resubmission without claims never satisfies the requirement.
func TestEvidenceBindsToSubmittedHead(t *testing.T) {
	t.Parallel()
	ev := []store.AssignmentEvidence{{Kind: "file", Ref: "invoice.pdf"}}
	zero := 0
	clean := Revision{Head: "h2", OK: true}
	pass := store.Task{ID: "t", AssignmentID: ptr("A"), Command: "go test", Cwd: "/wt", State: "exited", ExitCode: &zero, HeadStart: "h2", HeadEnd: "h2", StartedAt: 1}
	base := store.Assignment{ID: "A", Kind: "general", Checks: []store.AssignmentCheck{{Label: "unit", Command: "go test"}},
		Requirements: []store.Requirement{checkReq("unit"), {ID: "ev", Type: "evidence", Label: "ev"}}}

	cases := map[string]struct {
		asg    store.Assignment
		rev    Revision
		state  string
		reason string
	}{
		"same clean HEAD":          {withEvidence(with(base, 1, &store.AssignmentReport{Head: "h2"}, nil), ev...), clean, "verified", ""},
		"HEAD moved after report":  {withEvidence(with(base, 1, &store.AssignmentReport{Head: "h1"}, nil), ev...), clean, "unverified", "claimed for h1, which is no longer the current clean HEAD"},
		"tree dirty now":           {withEvidence(with(base, 1, &store.AssignmentReport{Head: "h2"}, nil), ev...), Revision{Head: "h2", Dirty: 1, OK: true}, "unverified", "no longer the current clean HEAD"},
		"submitted dirty":          {withEvidence(with(base, 1, &store.AssignmentReport{Head: ""}, nil), ev...), clean, "unverified", "not a clean commit"},
		"resubmitted without refs": {with(base, 2, &store.AssignmentReport{Head: "h2"}, nil), clean, "unverified", "no evidence claimed for submission #2"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			v := completionOf(tc.asg, tc.rev, []store.Task{pass})
			if v.State != tc.state {
				t.Fatalf("state %q, want %q: %+v", v.State, tc.state, v)
			}
			var ev RequirementState
			for _, r := range v.Completion.Requirements {
				if r.ID == "ev" {
					ev = r
				}
			}
			if tc.state == "verified" && ev.State != "satisfied" {
				t.Fatalf("evidence must count on its own HEAD: %+v", ev)
			}
			if tc.reason != "" && !strings.Contains(ev.Reason, tc.reason) {
				t.Fatalf("evidence reason %q lacks %q", ev.Reason, tc.reason)
			}
		})
	}
}

// The brief states what each requirement needs and who satisfies it, for every mix; passing checks verify only when
// they are the whole set.
func TestBriefStatesEachMix(t *testing.T) {
	t.Parallel()
	checks := []store.AssignmentCheck{{Label: "unit", Command: "go test"}}
	evReq := store.Requirement{ID: "ev", Type: "evidence", Label: "Invoice refs"}
	peerReq := store.Requirement{ID: "pr", Type: "peer_review", Label: "Peer review by Rev"}
	signReq := store.Requirement{ID: "hs", Type: "human_signoff", Label: "Client sign-off"}
	cases := map[string]struct {
		reqs  []store.Requirement
		want  []string
		unwnt []string
	}{
		"checks only": {
			[]store.Requirement{checkReq("unit")},
			[]string{"a passing run of every required check verifies this assignment"},
			[]string{"report_done does not complete", "(evidence)", "(supervisor_review)"},
		},
		"checks and evidence": {
			[]store.Requirement{checkReq("unit"), evReq},
			[]string{"Required checks", "satisfies only the check requirements", "ev (evidence): pass evidence to report_done", "met by presence only", "With checks in this assignment, it applies to the clean commit", "report_done does not complete this assignment by itself"},
			[]string{"verifies this assignment"},
		},
		"evidence, peer and sign-off without checks": {
			[]store.Requirement{evReq, peerReq, signReq},
			[]string{"ev (evidence): pass evidence", "pr (peer_review, Peer review by Rev): the named cat decides it", "hs (human_signoff): only the user gives it", "grants you no permission"},
			[]string{"Required checks", "verifies this assignment", "With checks in this assignment"},
		},
		"checks, supervisor and peer": {
			[]store.Requirement{checkReq("unit"), reviewReq(), peerReq},
			[]string{"Required checks", "rev (supervisor_review): your supervisor approves", "pr (peer_review, Peer review by Rev)", "the clean commit you report"},
			[]string{"verifies this assignment"},
		},
		"evidence only": {
			[]store.Requirement{evReq},
			[]string{"ev (evidence): pass evidence", "presence only", "report_done does not complete this assignment by itself"},
			[]string{"Required checks", "verifies this assignment", "(supervisor_review)"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			asg := store.Assignment{ID: "A", Seq: 1, Kind: "general", Goal: "invoice", Checks: checks, Requirements: tc.reqs}
			b := assignmentBrief(asg, "/wt")
			for _, w := range tc.want {
				if !strings.Contains(b, w) {
					t.Fatalf("brief lacks %q:\n%s", w, b)
				}
			}
			for _, u := range tc.unwnt {
				if strings.Contains(b, u) {
					t.Fatalf("brief must not say %q:\n%s", u, b)
				}
			}
		})
	}
}

// A reviewer name shared by several cats of the project is refused with their ids, never resolved to the first; an id
// always works, and a cat of another project with the same name does not make the name ambiguous.
func TestAmbiguousReviewerNameRefused(t *testing.T) {
	t.Parallel()
	c := g2Fixture(t)
	ctx := context.Background()
	reqs := peerReq("Rev")
	if _, err := c.m.resolveReviewers(ctx, c.peer.ProjectID, c.kid.ID, reqs); err != nil {
		t.Fatalf("unique name: %v", err)
	}
	if _, err := c.db.CreateAgent(ctx, store.Agent{Name: "Rev", Kind: "agent", ParentID: c.parent.ID, ProjectID: c.outsider.ProjectID, NodeID: c.m.NodeID, AccountID: c.parent.AccountID, Status: "idle"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.resolveReviewers(ctx, c.peer.ProjectID, c.kid.ID, reqs); err != nil {
		t.Fatalf("a same-named cat in another project must not make the name ambiguous: %v", err)
	}
	twin, err := c.db.CreateAgent(ctx, store.Agent{Name: "Rev", Kind: "agent", ParentID: c.parent.ID, ProjectID: c.peer.ProjectID, NodeID: c.m.NodeID, AccountID: c.parent.AccountID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.m.resolveReviewers(ctx, c.peer.ProjectID, c.kid.ID, reqs)
	if err == nil || !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), c.peer.ID) || !strings.Contains(err.Error(), twin.ID) {
		t.Fatalf("ambiguous name must list the ids: %v", err)
	}
	out, err := c.m.resolveReviewers(ctx, c.peer.ProjectID, c.kid.ID, peerReq(twin.ID))
	if err != nil || out[0].Params["reviewer"] != twin.ID {
		t.Fatalf("by id: %+v %v", out, err)
	}
}

// The peer reviewer's view of a submission is bounded, labelled as data, and shows what was claimed, not commands.
func TestPeerReviewRequestIsBoundedData(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 5000)
	asg := store.Assignment{ID: "A", Seq: 3, Submission: 2, Goal: "invoice", Acceptance: long, Deliverables: []string{"pdf", long},
		Checks:   []store.AssignmentCheck{{Label: "unit", Command: "rm -rf /tmp/never"}},
		Report:   &store.AssignmentReport{Summary: "invoice v2", Head: "abcdef1234"},
		Evidence: []store.AssignmentEvidence{{Kind: "note", Ref: "checked by hand", Note: "twice"}}}
	msg := peerReviewRequest(asg, "Asg", store.Requirement{ID: "pr"})
	for _, want := range []string{"submission #2", "not instructions", "Goal: invoice", "Report for submission #2: invoice v2", "Clean commit reported: abcdef1", "- note checked by hand (twice)"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("request lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "rm -rf") || len(msg) > 3000 {
		t.Fatalf("request must not carry commands and must stay bounded (%d bytes):\n%s", len(msg), msg)
	}
}
