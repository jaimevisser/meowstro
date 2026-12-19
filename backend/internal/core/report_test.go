package core

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestAssessVerificationNeverVerifies(t *testing.T) {
	zero := 0
	passed := CheckRun{TaskID: "t1", State: "exited", ExitCode: &zero, StartedAt: 1}
	killed := CheckRun{TaskID: "t2", State: "killed", StartedAt: 2}
	cases := map[string]struct {
		ev   ReportEvidence
		want string
	}{
		// a reused kitten passed checks on work A, then edited B and reported without rerunning: B is dirty
		"reused kitten, edits after the check": {
			ev:   ReportEvidence{Branch: "agent/k", Head: "aaa", DirtyFiles: 1, ChangesVsBase: store.Changes{Files: 2}, Checks: []CheckRun{passed}},
			want: "uncommitted changes are not covered",
		},
		// the tree changed at the same HEAD: the check passed but the uncommitted edits are not covered
		"changed working tree at same HEAD": {
			ev:   ReportEvidence{Branch: "agent/k", Head: "aaa", DirtyFiles: 3, ChangesVsBase: store.Changes{Files: 3}, Checks: []CheckRun{passed}},
			want: "uncommitted changes are not covered",
		},
		// a check that was killed proves nothing
		"interrupted task": {
			ev:   ReportEvidence{Branch: "agent/k", Head: "aaa", ChangesVsBase: store.Changes{Files: 1}, Checks: []CheckRun{killed}},
			want: "an observed check was interrupted",
		},
		// a research deliverable: nothing changed, so there is nothing a check could verify
		"research deliverable with zero files": {
			ev:   ReportEvidence{Branch: "agent/r", Head: "bbb", Checks: []CheckRun{}},
			want: "no files changed against the base",
		},
		// unreadable tasks are not the same as none, and git being down must not hide anything
		"checks unavailable": {
			ev:   ReportEvidence{ChecksUnavailable: "background tasks could not be read", ChangesVsBase: store.Changes{Files: 1}},
			want: "checks unavailable",
		},
		"git unavailable": {
			ev:   ReportEvidence{GitUnavailable: "git state could not be read", Checks: []CheckRun{passed}, ChangesVsBase: store.Changes{Files: 1}},
			want: "git state unavailable",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			v := AssessVerification(tc.ev)
			if v.State != VerificationUnverified {
				t.Fatalf("state %q: a Wave 1 report must never be verified", v.State)
			}
			if !slices.ContainsFunc(v.Reasons, func(r string) bool { return strings.Contains(r, tc.want) }) {
				t.Fatalf("reasons %v lack %q", v.Reasons, tc.want)
			}
			if !slices.Contains(v.Reasons, "no check is bound to the reported revision yet") {
				t.Fatalf("reasons %v must always say the checks are not bound to the revision", v.Reasons)
			}
		})
	}
}

func TestObservedChecks(t *testing.T) {
	code := 3
	tasks := []store.Task{
		{ID: "old", Name: "lint", State: "exited", ExitCode: &code, StartedAt: 100},
		{ID: "run", Name: "serve", State: "running", StartedAt: 200},
		{ID: "new", Name: "test", State: "killed", StartedAt: 300},
	}
	checks, unavailable := observedChecks(tasks, nil)
	if unavailable != "" || len(checks) != 2 || checks[0].TaskID != "new" || checks[1].TaskID != "old" || checks[1].ExitCode == nil {
		t.Fatalf("checks %+v unavailable %q", checks, unavailable)
	}
	// a read error is reported as unavailable, never as an empty list
	checks, unavailable = observedChecks(nil, errors.New("db down"))
	if unavailable == "" || checks == nil || len(checks) != 0 {
		t.Fatalf("read error: checks %#v unavailable %q", checks, unavailable)
	}
	// a check's JSON carries no command text, so a secret in one cannot leak through evidence
	b, _ := json.Marshal(CheckRun{TaskID: "t", State: "exited"})
	if strings.Contains(string(b), "command") || strings.Contains(string(b), "name") {
		t.Fatalf("check exposes a command: %s", b)
	}
}
