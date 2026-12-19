package core

import (
	"slices"
	"strings"
	"testing"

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
