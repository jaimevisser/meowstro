package eval

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSummarizeCostPerAccepted(t *testing.T) {
	runs := []RunResult{
		{Accepted: true, CostUSD: 1, Interventions: 1},
		{Accepted: false, CostUSD: 2, FalseCompletion: true},
		{Skipped: "cost cap reached", CostUSD: 0},
	}
	s := Summarize(runs)
	if s.Runs != 2 || s.Accepted != 1 || s.Interventions != 1 || s.FalseCompletions != 1 {
		t.Fatalf("counts: %+v", s)
	}
	if s.CostPerAcceptedUSD == nil || *s.CostPerAcceptedUSD != 3 {
		t.Fatalf("cost per accepted: %v", s.CostPerAcceptedUSD)
	}
	if none := Summarize([]RunResult{{CostUSD: 1}}); none.CostPerAcceptedUSD != nil {
		t.Fatalf("expected nil cost per accepted without accepted runs")
	}
}

func TestEvaluateRestrictedTools(t *testing.T) {
	sc := Scenario{ExcludeTools: []string{"Bash"}}
	cs := evaluate(sc, judgement{tools: []string{"Read", "bash"}})
	if cs[0].Name != "restricted_tools" || cs[0].Pass {
		t.Fatalf("expected a violation for case-insensitive Bash, got %+v", cs)
	}
	if cs := evaluate(sc, judgement{tools: []string{"Read"}}); !cs[0].Pass {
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
