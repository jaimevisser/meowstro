package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestAssessVerificationNeverVerifies(t *testing.T) {
	zero := 0
	passed := CheckRun{Name: "test", Command: "go test ./...", State: "exited", ExitCode: &zero, AfterHeadCommit: true}
	before := passed
	before.AfterHeadCommit = false
	killed := CheckRun{Name: "test", Command: "go test ./...", State: "killed", AfterHeadCommit: true}
	cases := map[string]struct {
		ev   ReportEvidence
		want string
	}{
		// a reused kitten passed checks on work A, then edited B and reported without rerunning: B is dirty
		"reused kitten, edits after the check": {
			ev:   ReportEvidence{Branch: "agent/k", Head: "aaa", DirtyFiles: 1, ChangesVsBase: store.Changes{Files: 2}, Checks: []CheckRun{before}},
			want: "uncommitted changes are not covered",
		},
		// the tree changed at the same HEAD: the check passed but predates the uncommitted edits
		"changed working tree at same HEAD": {
			ev:   ReportEvidence{Branch: "agent/k", Head: "aaa", DirtyFiles: 3, ChangesVsBase: store.Changes{Files: 3}, Checks: []CheckRun{passed}},
			want: "uncommitted changes are not covered",
		},
		// a check that was killed proves nothing, even when it started after HEAD
		"interrupted task": {
			ev:   ReportEvidence{Branch: "agent/k", Head: "aaa", ChangesVsBase: store.Changes{Files: 1}, Checks: []CheckRun{killed}},
			want: "an observed check was interrupted",
		},
		// a research deliverable: nothing changed, so there is nothing a check could verify
		"research deliverable with zero files": {
			ev:   ReportEvidence{Branch: "agent/r", Head: "bbb", Checks: []CheckRun{}},
			want: "no files changed against the base",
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
