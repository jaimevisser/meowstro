package core

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestAssessAssignmentTransitions(t *testing.T) {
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
		"failed exit":             {code, clean, []store.Task{run("A", "exited", &one, "h2", "h2", 0, 0, 200)}, "unverified", "failed", ""},
		// HEAD moved after the run: the pass is about old code
		"stale: HEAD moved after the check": {code, Revision{Head: "h3", OK: true}, []store.Task{pass}, "unverified", "stale", ""},
		// a run that was dirty when it started is not a clean proof
		"run started on a dirty tree": {code, clean, []store.Task{run("A", "exited", &zero, "h2", "h2", 1, 0, 100)}, "unverified", "stale", ""},
		// historical tasks (no assignment) are informational only
		"historical task never verifies":   {code, clean, []store.Task{{ID: "old", Command: "go test ./...", Cwd: root, State: "exited", ExitCode: &zero, HeadStart: "h2", HeadEnd: "h2"}}, "unverified", "missing", ""},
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
	db, err := store.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	m, err := New(Config{DataDir: dir, NodeName: "test", Version: "test"}, db, events.New(db))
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
	if err := m.RecordReport(ctx, kid, "finished A"); err != nil {
		t.Fatal(err)
	}
	gotA, _ := db.GetAssignment(ctx, a.ID)
	gotB, _ := db.GetAssignment(ctx, b.ID)
	if gotA.Report == nil || gotA.Report.Summary != "finished A" || gotB.Report != nil {
		t.Fatalf("report should land on A only: A=%+v B=%+v", gotA.Report, gotB.Report)
	}
	m.noteTurnAssignment(ctx, kid.ID)
	if err := m.RecordReport(ctx, kid, "finished B"); err != nil {
		t.Fatal(err)
	}
	if gotB, _ = db.GetAssignment(ctx, b.ID); gotB.Report == nil || gotB.Report.Summary != "finished B" {
		t.Fatalf("next turn's report should land on B: %+v", gotB.Report)
	}
}

// Between turns, runs and reports bind to the active assignment; during a turn, to the one it started with.
func TestTurnBindingFollowsTheTurn(t *testing.T) {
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
	err = m.deliverWithAssignment(ctx, kid, spec, func() error { return nil })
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
