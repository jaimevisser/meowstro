package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

func TestAssessAssignmentTransitions(t *testing.T) {
	t.Parallel()
	const root = "/wt"
	zero, one := 0, 1
	code := store.Assignment{ID: "A", Kind: "code", Checks: []store.AssignmentCheck{{Label: "test", Command: "go test ./..."}}}
	// run is a task bound to assignment asg, started at the given revisions
	run := func(asg, state string, exit *int, head, headEnd string, dirty, dirtyEnd int, started int64) store.Task {
		id := asg
		return store.Task{ID: "t" + state, AssignmentID: &id, Command: "go test ./...", Cwd: root, State: state, ExitCode: exit,
			HeadStart: head, HeadEnd: headEnd, DirtyStart: dirty, DirtyEnd: dirtyEnd, StartedAt: started}
	}
	clean := Revision{Head: "h2", OK: true}
	pass := run("A", "exited", &zero, "h2", "h2", 0, 0, 100)
	cases := map[string]struct {
		asg    store.Assignment
		rev    Revision
		tasks  []store.Task
		state  string
		check  string // expected state of the first check, "" to skip
		reason string
	}{
		"clean pass at HEAD verifies": {code, clean, []store.Task{pass}, "verified", "passed", ""},
		// a reused kitten passed checks on work A, then B was assigned: A's runs are not B's proof
		"reused kitten: new assignment B": {store.Assignment{ID: "B", Kind: "code", Checks: code.Checks}, clean, []store.Task{pass}, "unverified", "missing", "missing"},
		// the tree changed at the same HEAD after the pass
		"changed working tree at same HEAD": {code, Revision{Head: "h2", Dirty: 2, OK: true}, []store.Task{pass}, "unverified", "passed", "uncommitted"},
		// a pass, then a later failure: the latest attempt wins
		"pass then later failure": {code, clean, []store.Task{pass, run("A", "failed", &one, "h2", "h2", 0, 0, 200)}, "unverified", "failed", ""},
		"interrupted run":         {code, clean, []store.Task{run("A", "killed", nil, "h2", "", 0, 0, 200)}, "unverified", "interrupted", ""},
		"still running":           {code, clean, []store.Task{run("A", "running", nil, "h2", "", 0, 0, 200)}, "unverified", "running", ""},
		"failed exit":             {code, clean, []store.Task{run("A", "exited", &one, "h2", "h2", 0, 0, 200)}, "unverified", "failed", "failed (matching run exited 1)"},
		// HEAD moved after the run: the pass is about old code
		"stale: HEAD moved after the check": {code, Revision{Head: "h3", OK: true}, []store.Task{pass}, "unverified", "stale", ""},
		// a run that was dirty when it started is not a clean proof
		"run started on a dirty tree": {code, clean, []store.Task{run("A", "exited", &zero, "h2", "h2", 1, 0, 100)}, "unverified", "stale", ""},
		// historical tasks (no assignment) are informational only
		"historical task never verifies":   {code, clean, []store.Task{{ID: "old", Command: "go test ./...", Cwd: root, State: "exited", ExitCode: &zero, HeadStart: "h2", HeadEnd: "h2"}}, "unverified", "missing", "missing (declared check has no matching run"},
		"no checks declared":               {store.Assignment{ID: "A", Kind: "code"}, clean, nil, "unverified", "", "no checks declared"},
		"git state unknown never verifies": {code, Revision{}, []store.Task{pass}, "unverified", "stale", "git state unavailable"},
		// review and research: never verified, only acknowledged
		"research with zero files, not acknowledged": {store.Assignment{ID: "R", Kind: "research"}, clean, nil, "unverified", "", "acknowledgement"},
		"research acknowledged is reviewed":          {store.Assignment{ID: "R", Kind: "research", Ack: &store.AssignmentAck{By: "Whiskers"}}, clean, nil, "reviewed", "", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			v := assessAssignment(tc.asg, tc.rev, tc.tasks, root)
			if v.State != tc.state {
				t.Fatalf("state %q, want %q (reasons %v)", v.State, tc.state, v.Reasons)
			}
			if tc.check != "" && (len(v.Checks) == 0 || v.Checks[0].State != tc.check) {
				t.Fatalf("check %+v, want %q", v.Checks, tc.check)
			}
			if tc.reason != "" && !slices.ContainsFunc(v.Reasons, func(r string) bool { return strings.Contains(r, tc.reason) }) {
				t.Fatalf("reasons %v lack %q", v.Reasons, tc.reason)
			}
		})
	}
}

// newAssignmentFixture is a Purrvisor (parent) with one kitten on a fake provider, no turns running.
func newAssignmentFixture(t *testing.T) (*Manager, *store.DB, store.Agent, store.Agent) {
	t.Helper()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	m, err := New(Config{DataDir: dir, NodeName: "test", Version: "test", DockerProbe: noDocker}, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	acc, err := db.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := db.CreateAgent(ctx, store.Agent{Name: "Pur", Kind: "purrvisor", NodeID: m.NodeID, AccountID: acc.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	kid, err := db.CreateAgent(ctx, store.Agent{Name: "Kid", Kind: "agent", ParentID: parent.ID, NodeID: m.NodeID, AccountID: acc.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	return m, db, kid, parent
}

// A report lands on the assignment active when its turn started, even if a newer one was opened mid-turn.
func TestReportLandsOnTurnStartAssignment(t *testing.T) {
	t.Parallel()
	m, db, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	a, err := db.CreateAssignment(ctx, store.Assignment{AgentID: kid.ID, Goal: "A", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	m.noteTurnAssignment(ctx, kid.ID)
	b, err := db.CreateAssignment(ctx, store.Assignment{AgentID: kid.ID, Goal: "B", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordReport(ctx, kid, "finished A"); err != nil {
		t.Fatal(err)
	}
	gotA, _ := db.GetAssignment(ctx, a.ID)
	gotB, _ := db.GetAssignment(ctx, b.ID)
	if gotA.Report == nil || gotA.Report.Summary != "finished A" || gotB.Report != nil {
		t.Fatalf("report should land on A only: A=%+v B=%+v", gotA.Report, gotB.Report)
	}
	m.noteTurnAssignment(ctx, kid.ID)
	if _, err := m.RecordReport(ctx, kid, "finished B"); err != nil {
		t.Fatal(err)
	}
	if gotB, _ = db.GetAssignment(ctx, b.ID); gotB.Report == nil || gotB.Report.Summary != "finished B" {
		t.Fatalf("next turn's report should land on B: %+v", gotB.Report)
	}
}

// Between turns, runs and reports bind to the active assignment; during a turn, to the one it started with.
func TestTurnBindingFollowsTheTurn(t *testing.T) {
	t.Parallel()
	m, _, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	a, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "A"})
	if err != nil {
		t.Fatal(err)
	}
	m.noteTurnAssignment(ctx, kid.ID)
	b, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "B"})
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := m.turnAssignmentID(ctx, kid.ID); id != a.ID {
		t.Fatalf("mid-turn binds to %s, want the turn's assignment A", id)
	}
	m.turnAsg.Delete(kid.ID) // the turn ended (runTurn does this)
	if id, _ := m.turnAssignmentID(ctx, kid.ID); id != b.ID {
		t.Fatalf("idle binds to %s, want the active assignment B", id)
	}
}

// A message that fails before delivery leaves the cat's assignment as it was; a delivered one opens its own.
func TestUndeliveredMessageKeepsAssignment(t *testing.T) {
	t.Parallel()
	m, db, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	a, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "A"})
	if err != nil {
		t.Fatal(err)
	}
	spec := &AssignmentSpec{Goal: "B"}
	if _, err := m.SendCatMessage(ctx, CatSpec{From: parent, To: kid, Kind: "prompt", Text: "   ", Assignment: spec}); err == nil {
		t.Fatal("an empty message should fail")
	}
	if cur, _ := db.ActiveAssignment(ctx, kid.ID); cur.ID != a.ID {
		t.Fatalf("failed delivery left %s active, want A", cur.ID)
	}
	if list, _ := db.ListAssignments(ctx, kid.ID); len(list) != 1 {
		t.Fatalf("failed delivery left %d assignments, want 1", len(list))
	}
	err = m.deliverWithAssignment(ctx, kid, spec, func(store.Assignment) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cur, _ := db.ActiveAssignment(ctx, kid.ID)
	if cur.Goal != "B" {
		t.Fatalf("delivered assignment %q active, want B", cur.Goal)
	}
	if old, _ := db.GetAssignment(ctx, a.ID); old.State != "closed" {
		t.Fatalf("A is %s, want closed", old.State)
	}
}

// A report's verification is that of the assignment it landed on. Once a newer one is active it is marked superseded
// and shows its own checks, never the newer assignment's verdict.
func TestReportVerificationStaysOnItsAssignment(t *testing.T) {
	t.Parallel()
	m, _, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	a, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "A", Checks: []store.AssignmentCheck{{Command: "go test ./..."}}})
	if err != nil {
		t.Fatal(err)
	}
	m.noteTurnAssignment(ctx, kid.ID)
	if _, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "B"}); err != nil {
		t.Fatal(err)
	}
	id, err := m.RecordReport(ctx, kid, "finished A")
	if err != nil || id != a.ID {
		t.Fatalf("report landed on %q (%v), want A %q", id, err, a.ID)
	}
	v, err := m.ReportVerification(ctx, kid.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Superseded || v.AssignmentID != a.ID || v.AssignmentSeq != 1 || v.State != "unverified" {
		t.Fatalf("report verification %+v, want superseded assignment #1 unverified", v)
	}
	if len(v.Checks) != 1 || v.Checks[0].Label != "check 1" {
		t.Fatalf("checks %+v, want the positional label check 1", v.Checks)
	}
	if v.Reported == nil || v.Reported.Summary != "finished A" {
		t.Fatalf("reported %+v, want A's own report", v.Reported)
	}
	active, _ := m.AssignmentVerification(ctx, kid.ID)
	if active.Superseded || active.AssignmentSeq != 2 {
		t.Fatalf("active verification %+v, want assignment #2 not superseded", active)
	}
}

func TestCheckLabelIsPositional(t *testing.T) {
	t.Parallel()
	s, err := normalizeAssignment(AssignmentSpec{Goal: "g", Checks: []store.AssignmentCheck{{Command: "go test ./..."}, {Label: "vet", Command: "go vet ./..."}}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Checks[0].Label != "check 1" || s.Checks[1].Label != "vet" {
		t.Fatalf("labels %q, %q", s.Checks[0].Label, s.Checks[1].Label)
	}
	if _, err := normalizeAssignment(AssignmentSpec{Goal: "g", Checks: []store.AssignmentCheck{{Label: "x", Command: " "}}}); err == nil || !strings.Contains(err.Error(), "check 1 has no command") {
		t.Fatalf("blank command: %v", err)
	}
}

// Plain work is sent as its text alone; structured work carries the exact checks and the root they run in, and a
// goal is never repeated.
func TestDeliveredTextBrief(t *testing.T) {
	t.Parallel()
	plain := store.Assignment{Seq: 1, Goal: "fix the bug", Kind: "code"}
	if got := deliveredText(plain, "/wt", "fix the bug"); got != "fix the bug" {
		t.Fatalf("plain task delivered %q", got)
	}
	structured := store.Assignment{Seq: 2, Goal: "add retries", Kind: "code", Scope: "backend/internal/http",
		Checks: []store.AssignmentCheck{{Label: "check 1", Command: "go test ./internal/http"}}}
	got := deliveredText(structured, "/wt", "add retries")
	for _, want := range []string{"Assignment #2 (code): add retries", "Scope: backend/internal/http",
		"Required checks (run each in /wt, exactly as written", "- check 1: go test ./internal/http"} {
		if !strings.Contains(got, want) {
			t.Fatalf("brief lacks %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "add retries") != 1 {
		t.Fatalf("goal repeated:\n%s", got)
	}
	for _, want := range []string{"Commit your work before starting the checks", "clean tree whose HEAD", "ask your supervisor with ask_user", "piping it through tee, tail or grep"} {
		if !strings.Contains(got, want) {
			t.Fatalf("checked brief lacks %q:\n%s", want, got)
		}
	}
	review := deliveredText(store.Assignment{Seq: 3, Goal: "review B", Kind: "review"}, "/wt", "review B")
	if !strings.Contains(review, "never verified automatically") || !strings.Contains(review, "supervisor's acknowledgement") || strings.Contains(review, "Commit your work") {
		t.Fatalf("review brief:\n%s", review)
	}
	// an explicit goal that differs from the message is kept; an identical one is not repeated
	goalOnly := store.Assignment{Seq: 4, Goal: "tidy the docs", Kind: "code"}
	if got := deliveredText(goalOnly, "/wt", "please start with api.md"); got != "Assignment #4 (code): tidy the docs\n\nMessage:\nplease start with api.md" {
		t.Fatalf("goal-only brief:\n%s", got)
	}
	if got := deliveredText(goalOnly, "/wt", "tidy the docs"); got != "tidy the docs" {
		t.Fatalf("identical goal delivered %q", got)
	}
	if got := deliveredText(structured, "/wt", "also check logs"); !strings.Contains(got, "Message:\nalso check logs") {
		t.Fatalf("message not appended:\n%s", got)
	}
}

// Structured prompts never merge with each other or with plain ones; plain prompts queued together do.
func TestTakeBatchKeepsBriefsApart(t *testing.T) {
	t.Parallel()
	q := []queuedPrompt{{text: "p1"}, {text: "p2"}, {text: "brief A", asgID: "A"}, {text: "brief B", asgID: "B"}, {text: "p3"}}
	batch, rest := takeBatch(q)
	if len(batch) != 2 || batch[0].text != "p1" || batch[1].text != "p2" || len(rest) != 3 {
		t.Fatalf("plain batch %+v rest %d", batch, len(rest))
	}
	batch, rest = takeBatch(rest)
	if len(batch) != 1 || batch[0].asgID != "A" || len(rest) != 2 {
		t.Fatalf("brief A batch %+v", batch)
	}
	batch, rest = takeBatch(rest)
	if len(batch) != 1 || batch[0].asgID != "B" || len(rest) != 1 {
		t.Fatalf("brief B batch %+v", batch)
	}
}

// list_agents does not look at git or tasks for work whose verdict does not depend on them.
func TestVerificationSummaryShortCircuits(t *testing.T) {
	t.Parallel()
	m, db, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	if _, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "no checks"}); err != nil {
		t.Fatal(err)
	}
	if state, reason, err := m.VerificationSummary(ctx, kid); err != nil || state != "unverified" || reason != "no checks declared" {
		t.Fatalf("checkless summary %q %q %v", state, reason, err)
	}
	r, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "review it", Kind: "review"})
	if err != nil {
		t.Fatal(err)
	}
	if state, _, _ := m.VerificationSummary(ctx, kid); state != "unverified" {
		t.Fatalf("unacknowledged review summary %q", state)
	}
	if _, err := db.GetAssignment(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AckAssignment(ctx, kid.ID, r.ID, "user", ""); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := m.VerificationSummary(ctx, kid); state != "reviewed" {
		t.Fatalf("acknowledged review summary %q", state)
	}
}

// An invalid assignment is refused before the agent is created: no orphan kitten.
func TestSpawnRefusesBadAssignmentBeforeCreating(t *testing.T) {
	t.Parallel()
	m, db, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	before, _ := db.ListAgents(ctx, "", "", false)
	_, err := m.SpawnAgent(ctx, SpawnSpec{Kind: "agent", Name: "Orphan", Task: "do it", AccountID: kid.AccountID, NodeID: m.NodeID,
		Assignment: &AssignmentSpec{Goal: "g", Checks: []store.AssignmentCheck{{Command: " "}}}})
	if err == nil || !strings.Contains(err.Error(), "check 1 has no command") {
		t.Fatalf("spawn error %v, want the assignment refusal", err)
	}
	if after, _ := db.ListAgents(ctx, "", "", false); len(after) != len(before) {
		t.Fatalf("a refused spawn left %d agents, had %d", len(after), len(before))
	}
}

// Recording a report and ending a run bound to an assignment both publish assignment.updated for it.
func TestAssignmentChangesArePublished(t *testing.T) {
	t.Parallel()
	m, _, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	a, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "A"})
	if err != nil {
		t.Fatal(err)
	}
	ch, cancel := m.Bus.Subscribe()
	defer cancel()
	m.noteTurnAssignment(ctx, kid.ID)
	if _, err := m.RecordReport(ctx, kid, "done"); err != nil {
		t.Fatal(err)
	}
	asgID := a.ID
	m.publishAssignment(ctx, kid.ID, kid.ProjectID, &asgID) // a bound run ending
	seen := 0
	for seen < 2 {
		select {
		case e := <-ch:
			if e.Type != "assignment.updated" {
				continue
			}
			p, _ := json.Marshal(e.Payload)
			if !strings.Contains(string(p), `"id":"`+a.ID+`"`) || !strings.Contains(string(p), `"state":"active"`) {
				t.Fatalf("payload %s, want id and state of A", p)
			}
			seen++
		case <-time.After(2 * time.Second):
			t.Fatalf("saw %d assignment.updated events, want 2", seen)
		}
	}
}

// The verification of a superseded assignment is its own: its report, its checks, marked superseded. Another cat's
// assignment is not found.
func TestAssignmentVerificationOfSupersededAndForeign(t *testing.T) {
	t.Parallel()
	m, _, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	a, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "A", Checks: []store.AssignmentCheck{{Command: "go test ./..."}}})
	if err != nil {
		t.Fatal(err)
	}
	m.noteTurnAssignment(ctx, kid.ID)
	if _, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "B"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordReport(ctx, kid, "finished A"); err != nil {
		t.Fatal(err)
	}
	v, err := m.AssignmentVerificationOf(ctx, kid.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Superseded || v.AssignmentID != a.ID || v.Reported == nil || v.Reported.Summary != "finished A" || v.State != "unverified" {
		t.Fatalf("superseded A verification %+v", v)
	}
	if _, err := m.AssignmentVerificationOf(ctx, parent.ID, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another cat's assignment: %v, want not found", err)
	}
}

func TestAdviseReuse(t *testing.T) {
	t.Parallel()
	const window = 200_000
	cases := map[string]struct {
		in     reuseInput
		advice string
		reason string
	}{
		"unknown size":                     {reuseInput{Status: "idle"}, "unknown", ""},
		"small context is fresh":           {reuseInput{Tokens: 10_000, Window: window, Status: "idle"}, "fresh", ""},
		"middle is reuse":                  {reuseInput{Tokens: 60_000, Window: window, Status: "idle"}, "reuse", ""},
		"100k tokens compacts":             {reuseInput{Tokens: 100_000, Window: 1_000_000, Status: "idle"}, "compact", ""},
		"half the window compacts":         {reuseInput{Tokens: 90_000, Window: 150_000, Status: "done"}, "compact", ""},
		"no window, 99k is reuse":          {reuseInput{Tokens: 99_000, Status: "idle"}, "reuse", ""},
		"75% of the window is new":         {reuseInput{Tokens: 160_000, Window: window, Status: "idle"}, "new", ""},
		"250k tokens is new":               {reuseInput{Tokens: 250_000, Window: 1_000_000, Status: "idle"}, "new", ""},
		"copilot cannot compact":           {reuseInput{Tokens: 120_000, Window: window, Status: "idle", Provider: "copilot"}, "new", "cannot /compact"},
		"claude compacts":                  {reuseInput{Tokens: 120_000, Window: window, Status: "idle", Provider: "claude"}, "compact", ""},
		"working cat is busy":              {reuseInput{Tokens: 120_000, Window: window, Status: "working"}, "busy", "idle or done"},
		"uncommitted work is busy":         {reuseInput{Tokens: 180_000, Window: window, Status: "done", Dirty: 2}, "busy", "uncommitted"},
		"unmerged work does not block":     {reuseInput{Tokens: 180_000, Window: window, Status: "idle", Unmerged: 3}, "new", "3 files unmerged"},
		"git unreadable: no reset advice":  {reuseInput{Tokens: 180_000, Window: window, Status: "idle", GitUnknown: true}, "unknown", "git state unreadable"},
		"git unreadable but small is fine": {reuseInput{Tokens: 10_000, Window: window, Status: "idle", GitUnknown: true}, "fresh", ""},
		"busy only gates compact/new":      {reuseInput{Tokens: 10_000, Window: window, Status: "working", Dirty: 1}, "fresh", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := adviseReuse(tc.in)
			if got.Advice != tc.advice || !strings.Contains(got.Reason, tc.reason) || got.Reason == "" {
				t.Fatalf("got %+v, want %s (reason containing %q)", got, tc.advice, tc.reason)
			}
		})
	}
}

func TestEscalationFor(t *testing.T) {
	t.Parallel()
	const root = "/wt"
	zero, one := 0, 1
	checks := []store.AssignmentCheck{{Label: "test", Command: "go test"}}
	asg := func(kind string, sendBacks int) store.Assignment {
		return store.Assignment{ID: "A", Kind: kind, Checks: checks, SendBacks: sendBacks}
	}
	id := "A"
	other := "B"
	run := func(state string, exit *int, at int64) store.Task {
		return store.Task{AssignmentID: &id, Command: "go test", Cwd: root, State: state, ExitCode: exit, StartedAt: at}
	}
	fail := func(at int64) store.Task { return run("exited", &one, at) }
	kill := func(at int64) store.Task { return run("killed", nil, at) }
	pass := func(at int64) store.Task { return run("exited", &zero, at) }
	cases := map[string]struct {
		asg   store.Assignment
		tasks []store.Task
		want  bool
	}{
		"two failures":                {asg("code", 0), []store.Task{fail(1), fail(2)}, false},
		"three failures":              {asg("code", 0), []store.Task{fail(1), fail(2), fail(3)}, true},
		"failed and interrupted mix":  {asg("code", 0), []store.Task{fail(1), kill(2), fail(3)}, true},
		"pass resets the streak":      {asg("code", 0), []store.Task{fail(1), fail(2), pass(3), fail(4)}, false},
		"out of order input":          {asg("code", 0), []store.Task{fail(3), pass(1), fail(2), fail(4)}, true},
		"running run is skipped":      {asg("code", 0), []store.Task{fail(1), fail(2), run("running", nil, 3), fail(4)}, true},
		"another assignment ignored":  {asg("code", 0), []store.Task{fail(1), fail(2), {AssignmentID: &other, Command: "go test", Cwd: root, State: "exited", ExitCode: &one, StartedAt: 3}}, false},
		"other command ignored":       {asg("code", 0), []store.Task{fail(1), fail(2), {AssignmentID: &id, Command: "ls", Cwd: root, State: "exited", ExitCode: &one, StartedAt: 3}}, false},
		"two send-backs":              {asg("code", 2), nil, false},
		"three send-backs":            {asg("code", 3), nil, true},
		"review never escalates":      {asg("review", 5), []store.Task{fail(1), fail(2), fail(3)}, false},
		"research never escalates":    {asg("research", 5), nil, false},
		"verified assignment is fine": {asg("code", 0), []store.Task{pass(1)}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, reason := escalationFor(tc.asg, tc.tasks, root)
			if got != tc.want || (got && reason == "") {
				t.Fatalf("escalate %v (%q), want %v", got, reason, tc.want)
			}
		})
	}
}

// Plain assignments (no declared checks) never escalate on repeated reports: nothing was ever going to pass.
func TestPlainReportsDoNotEscalate(t *testing.T) {
	t.Parallel()
	m, db, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	if _, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "just do it"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2*EscalateAfter; i++ {
		if _, err := m.RecordReport(ctx, kid, "done"); err != nil {
			t.Fatal(err)
		}
	}
	asg, _ := db.ActiveAssignment(ctx, kid.ID)
	if l, _ := db.ListCatMessages(ctx, parent.ID, kid.ID, "flag", "", 10); asg.SendBacks != 0 || len(l) != 0 {
		t.Fatalf("plain reports: counter %d, %d flags", asg.SendBacks, len(l))
	}
}

// Send-backs count consecutive unverified code reports, reset on a verified one, and escalate to the Purrvisor once.
func TestReportsEscalateOnce(t *testing.T) {
	t.Parallel()
	m, db, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	if _, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "fix", Checks: []store.AssignmentCheck{{Command: "go test"}}}); err != nil {
		t.Fatal(err)
	}
	flags := func() int {
		l, _ := db.ListCatMessages(ctx, parent.ID, kid.ID, "flag", "", 10)
		return len(l)
	}
	for i := 1; i <= 5; i++ {
		if _, err := m.RecordReport(ctx, kid, "done"); err != nil {
			t.Fatal(err)
		}
		asg, _ := db.ActiveAssignment(ctx, kid.ID)
		if asg.SendBacks != i {
			t.Fatalf("report %d: send-backs %d", i, asg.SendBacks)
		}
		if want := map[bool]int{false: 0, true: 1}[i >= EscalateAfter]; flags() != want {
			t.Fatalf("report %d: %d flag messages, want %d", i, flags(), want)
		}
	}
}

func TestMissingCheckIsNotFailed(t *testing.T) {
	t.Parallel()
	zero := 0
	asg := store.Assignment{ID: "A", Kind: "code", Checks: []store.AssignmentCheck{{Label: "Brief regression", Command: "go test -run Secret ./..."}}}
	// a green task on a clean commit, but not the declared command
	other := store.Task{ID: "t", AssignmentID: ptr("A"), Command: "go test ./...", Cwd: "/w", State: "exited", ExitCode: &zero, HeadStart: "h", HeadEnd: "h"}
	v := assessAssignment(asg, Revision{Head: "h", OK: true}, []store.Task{other}, "/w")
	r := strings.Join(v.Reasons, ";")
	if v.Checks[0].State != "missing" || !strings.Contains(r, "check Brief regression: missing") || strings.Contains(r, "failed") || strings.Contains(r, "Secret") {
		t.Fatalf("missing: %+v %v", v.Checks, v.Reasons)
	}
	other.Command = asg.Checks[0].Command
	one := 1
	other.ExitCode = &one
	v = assessAssignment(asg, Revision{Head: "h", OK: true}, []store.Task{other}, "/w")
	r = strings.Join(v.Reasons, ";")
	if v.Checks[0].State != "failed" || strings.Contains(r, "missing") || strings.Contains(r, "Secret") {
		t.Fatalf("failed: %+v %v", v.Checks, v.Reasons)
	}
}

func ptr(s string) *string { return &s }

// A task started in the cat's own worktree, by default or by naming that directory (".", absolute, trailing
// slash), binds to the declared check; it is never "missing". A subdirectory is a different cwd and does not.
func TestTaskInWorktreeBindsToDeclaredCheck(t *testing.T) {
	t.Parallel()
	m, db, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	proj, err := db.CreateProject(ctx, store.Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetAccountNode(ctx, kid.AccountID, m.NodeID, t.TempDir(), "ok"); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	if err := os.MkdirAll(filepath.Join(wt, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateWorktree(ctx, store.Worktree{ProjectID: proj.ID, AgentID: kid.ID, NodeID: m.NodeID, Path: wt, Branch: "b", BaseRef: "main"}); err != nil {
		t.Fatal(err)
	}
	for name, cwd := range map[string]string{"default": "", "dot": ".", "absolute": wt, "trailing slash": wt + "/", "subdir": "sub"} {
		t.Run(name, func(t *testing.T) {
			if _, err := m.OpenAssignment(ctx, kid, AssignmentSpec{Goal: "g", Checks: []store.AssignmentCheck{{Label: "ok", Command: "true"}}}); err != nil {
				t.Fatal(err)
			}
			// no exit wake: a wake turn still running when the next subtest opens its assignment would pin
			// the turn's (older) assignment, and StartTask rightly binds to the running turn's assignment
			noWake := false
			evs, unsub := m.Bus.Subscribe()
			defer unsub()
			tk, err := m.StartTask(ctx, kid.ID, TaskSpec{Command: "true", Cwd: cwd, WakeOn: WakeOn{Exit: &noWake}})
			if err != nil {
				t.Fatal(err)
			}
			waitTaskEvent(t, evs, tk.ID) // the run is over (a declared check is heavy: it may queue first)
			v, err := m.AssignmentVerification(ctx, kid.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := v.Checks[0].State != "missing", name != "subdir"; got != want {
				tasks, _ := db.ListTasks(ctx, kid.ID)
				var runs []string
				for _, tk := range tasks {
					asg := "<nil>"
					if tk.AssignmentID != nil {
						asg = *tk.AssignmentID
					}
					runs = append(runs, fmt.Sprintf("%s asg=%s cwd=%q state=%s", tk.ID, asg, tk.Cwd, tk.State))
				}
				t.Fatalf("cwd %q: check %+v\nassignment %s, runs:\n%s", cwd, v.Checks[0], v.AssignmentID, strings.Join(runs, "\n"))
			}
		})
	}
}

// waitTaskEvent waits for the task.updated event that ends the task (any state but running and queued).
func waitTaskEvent(t *testing.T, evs <-chan store.Event, taskID string) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case ev := <-evs:
			var u events.TaskUpdate
			if ev.Type != "task.updated" || json.Unmarshal(ev.Payload, &u) != nil || u.TaskID != taskID {
				continue
			}
			if u.State != "running" && u.State != "queued" {
				return
			}
		case <-deadline:
			t.Fatalf("task %s did not end", taskID)
		}
	}
}

// A /compact runs alone: it is never merged with the plain prompts around it.
func TestTakeBatchRunsCompactAlone(t *testing.T) {
	t.Parallel()
	q := []queuedPrompt{{text: "p1"}, {text: "/compact"}, {text: "p2"}, {text: "p3"}}
	for i, want := range []int{1, 1, 2} {
		var batch []queuedPrompt
		batch, q = takeBatch(q)
		if len(batch) != want {
			t.Fatalf("batch %d: %d prompts, want %d", i, len(batch), want)
		}
	}
}
