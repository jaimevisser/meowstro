package eval

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSummarizeCostPerAccepted(t *testing.T) {
	usd := func(v float64) *float64 { return &v }
	runs := []RunResult{
		{Turns: 1, Accepted: true, ReportedUSD: 1, CostUSD: usd(1), Interventions: 1},
		{Turns: 1, Accepted: false, ReportedUSD: 2, CostUSD: usd(2), FalseCompletion: true},
		{Skipped: "cost cap reached"},
	}
	s := Summarize(runs)
	if s.Runs != 2 || s.Skipped != 1 || s.Accepted != 1 || s.Interventions != 1 || s.FalseCompletions != 1 {
		t.Fatalf("counts: %+v", s)
	}
	if s.CostPerAcceptedUSD == nil || *s.CostPerAcceptedUSD != 3 {
		t.Fatalf("cost per accepted: %v", s.CostPerAcceptedUSD)
	}
	if none := Summarize([]RunResult{{Turns: 1, ReportedUSD: 1, CostUSD: usd(1)}}); none.CostPerAcceptedUSD != nil {
		t.Fatalf("expected nil cost per accepted without accepted runs")
	}
}

func TestEvaluateRestrictedTools(t *testing.T) {
	sc := Scenario{ExcludeTools: []string{"Bash"}}
	cs := evaluate(sc, judgement{tools: []string{"Read", "bash"}})
	if cs[1].Name != "restricted_tools" || cs[1].Pass {
		t.Fatalf("expected a violation for case-insensitive Bash, got %+v", cs)
	}
	if cs := evaluate(sc, judgement{tools: []string{"Read"}}); !cs[1].Pass {
		t.Fatalf("expected pass, got %+v", cs)
	}
}

func TestTreeHashIgnoresGitAndDetectsEdits(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one"), 0o644)
	before, err := TreeHash(dir)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("other"), 0o644)
	if after, _ := TreeHash(dir); after != before {
		t.Fatal("changes under .git must not count")
	}
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two"), 0o644)
	if after, _ := TreeHash(dir); after == before {
		t.Fatal("content change not detected")
	}
}
