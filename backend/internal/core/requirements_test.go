package core

import (
	"context"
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
	checks := []store.AssignmentCheck{{Label: "unit", Command: "go test"}}
	for name, tc := range map[string]struct {
		reqs []store.Requirement
		want string
	}{
		"unknown type":       {[]store.Requirement{{ID: "a", Type: "telepathy"}}, "unknown type"},
		"later-slice type":   {[]store.Requirement{{ID: "a", Type: "peer_review"}}, "unknown type"},
		"missing id":         {[]store.Requirement{{Type: "supervisor_review"}}, "no id"},
		"duplicate id":       {[]store.Requirement{reviewReq(), reviewReq()}, "duplicate requirement id"},
		"undeclared check":   {[]store.Requirement{checkReq("lint")}, "not declared"},
		"check without ref":  {[]store.Requirement{{ID: "a", Type: "check"}}, "params.check"},
		"duplicate check id": {[]store.Requirement{checkReq("unit"), checkReq("unit")}, "duplicate requirement id"},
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
	as, err := spawnAssignment(SpawnSpec{Task: "fix the bug"})
	if err != nil || as == nil || as.Goal != "fix the bug" || as.Kind != "code" || len(as.Checks) != 0 || len(as.Requirements) != 0 {
		t.Fatalf("plain spawn: %+v %v", as, err)
	}
}

func completionOf(asg store.Assignment, rev Revision, tasks []store.Task) Verification {
	return assessAssignment(asg, rev, tasks, "/wt")
}

func TestCompletionDerivation(t *testing.T) {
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
	asg := store.Assignment{ID: "A", Seq: 2, Kind: "general", Goal: "invoice", Constraints: "no PII", Deliverables: []string{"pdf"},
		Checks: []store.AssignmentCheck{{Label: "unit", Command: "go test"}}, Requirements: []store.Requirement{checkReq("unit"), reviewReq()}}
	b := assignmentBrief(asg, "/wt")
	for _, want := range []string{"Constraints: no PII", "- pdf", "c-unit [check] unit", "rev [supervisor_review] Sign-off", "report_done alone satisfies none", "Commit your work before starting the checks", "return it with notes"} {
		if !strings.Contains(b, want) {
			t.Fatalf("brief lacks %q:\n%s", want, b)
		}
	}
}

// Decisions name the assignment and submission; a stale pair, a closed assignment and self review are refused, and a
// return holds completion until the cat submits again.
func TestReviewAssignmentLifecycle(t *testing.T) {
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

// Only required checks are ordered in the brief and only they count toward escalation.
func TestExplicitSubsetOfChecks(t *testing.T) {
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

// A return on any requirement closes the whole submission, a repeat is reported unchanged by the transaction itself,
// and the next submission reopens every requirement.
func TestReturnClosesWholeSubmission(t *testing.T) {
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
