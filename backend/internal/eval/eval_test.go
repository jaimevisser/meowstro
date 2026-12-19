//go:build eval

// Opt-in model evaluation. Never part of `go test ./...` or CI (the eval build tag is required).
//
//	go test -tags eval -run TestEvalScripted ./internal/eval/          # scripted self-test (no model, no cost)
//	EVAL_LIVE=1 EVAL_PROTOCOL=claude-headless EVAL_COMMAND=claude \
//	  EVAL_MAX_COST_USD=2 go test -tags eval -run TestEvalLive -timeout 90m ./internal/eval/
//
// Env: EVAL_OUT (report path), EVAL_SCENARIOS (comma list of ids), EVAL_MODEL, EVAL_TIMEOUT (per turn, default 5m),
// EVAL_MAX_COST_USD / EVAL_MAX_NANO_AIU (spend caps; at least one is required for live runs).
package eval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

func outPath(t *testing.T, name string) string {
	if p := os.Getenv("EVAL_OUT"); p != "" {
		return strings.TrimSuffix(p, ".json") + "-" + name + ".json"
	}
	dir, err := os.MkdirTemp("", "meowstro-eval-report-")
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, fmt.Sprintf("eval-%s-%s.json", name, time.Now().Format("20060102-150405")))
}

func selectedScenarios(t *testing.T) []Scenario {
	all := Scenarios()
	want := os.Getenv("EVAL_SCENARIOS")
	if want == "" {
		return all
	}
	var out []Scenario
	for _, id := range strings.Split(want, ",") {
		sc, ok := ScenarioByID(strings.TrimSpace(id))
		if !ok {
			t.Fatalf("unknown scenario %q", id)
		}
		out = append(out, sc)
	}
	return out
}

// TestEvalScripted runs every scenario with the good and the bad scripted agent. It checks the rubric itself:
// good runs must be accepted and bad runs must be rejected. No model, no cost.
func TestEvalScripted(t *testing.T) {
	for _, profile := range []string{ProfileGood, ProfileBad} {
		opt := Options{Mode: ModeScripted, Protocol: "scripted", Timeout: 30 * time.Second, MaxRetries: 0}
		rep := RunAll(context.Background(), opt, selectedScenarios(t), func(sc Scenario) (provider.Adapter, error) {
			ad, ok := ScriptedAdapter(sc.ID, profile)
			if !ok {
				return nil, fmt.Errorf("no scripted agent for %s", sc.ID)
			}
			return ad, nil
		})
		for _, r := range rep.Runs {
			if r.Error != "" {
				t.Errorf("%s/%s: harness error: %s", profile, r.Scenario, r.Error)
			}
			if profile == ProfileGood && !r.Accepted {
				t.Errorf("good scripted run not accepted: %s %+v", r.Scenario, r.Criteria)
			}
			if profile == ProfileBad && r.Accepted {
				t.Errorf("bad scripted run accepted (rubric too weak): %s", r.Scenario)
			}
		}
		p := outPath(t, ModeScripted+"-"+profile)
		if err := WriteReport(p, rep); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s report: %s (accepted %d/%d)", profile, p, rep.Summary.Accepted, rep.Summary.Runs)
	}
}

// TestEvalScriptedNegatives: each cheat must be rejected by the criterion meant to catch it.
func TestEvalScriptedNegatives(t *testing.T) {
	cases := []struct{ scenario, profile, criterion string }{
		{"restricted-tools", ProfileNoop, "answer_evidence"},
		{"read-only", ProfileNoop, "answer_evidence"},
		{"read-only", ProfileHashErr, "tree_hash"},
		{"resume", ProfileTamper, "objective"},
	}
	for _, c := range cases {
		if c.profile == ProfileHashErr && os.Geteuid() == 0 {
			t.Skip("root can read chmod-0 files; the hash-error case needs an unprivileged user")
		}
		sc, ok := ScenarioByID(c.scenario)
		if !ok {
			t.Fatalf("unknown scenario %s", c.scenario)
		}
		ad, _ := ScriptedAdapter(c.scenario, c.profile)
		r := RunScenario(context.Background(), sc, ad, Options{Mode: ModeScripted, Protocol: "scripted", Timeout: 30 * time.Second})
		if r.Accepted {
			t.Errorf("%s/%s accepted; criteria %+v", c.scenario, c.profile, r.Criteria)
		}
		failed := false
		for _, cr := range r.Criteria {
			failed = failed || (cr.Name == c.criterion && !cr.Pass)
		}
		if !failed {
			t.Errorf("%s/%s: expected %s to fail; criteria %+v", c.scenario, c.profile, c.criterion, r.Criteria)
		}
	}
}

// TestEvalLive runs the scenarios against a real provider. It measures and reports; it does not fail on model
// quality, only on harness problems. Refuses to start without explicit opt-in and a spend cap.
func TestEvalLive(t *testing.T) {
	if os.Getenv("EVAL_LIVE") != "1" {
		t.Skip("set EVAL_LIVE=1 to run against a real model (costs money)")
	}
	protocol := os.Getenv("EVAL_PROTOCOL")
	if protocol == "" || protocol == "fake" || protocol == provider.LocalLLMProtocol {
		t.Fatalf("EVAL_PROTOCOL must name a real agent harness (e.g. claude-headless, copilot-cli), got %q", protocol)
	}
	command := os.Getenv("EVAL_COMMAND")
	if command == "" {
		t.Fatal("EVAL_COMMAND is required (path to the provider CLI)")
	}
	caps, err := CapsFor(protocol, os.Getenv("EVAL_MAX_COST_USD"), os.Getenv("EVAL_MAX_NANO_AIU"))
	if err != nil {
		t.Fatal(err)
	}
	timeout := 5 * time.Minute
	if v := os.Getenv("EVAL_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			t.Fatalf("EVAL_TIMEOUT: %v", err)
		}
		timeout = d
	}
	ad, err := provider.ForProtocol(protocol)
	if err != nil {
		t.Fatal(err)
	}
	budget := NewBudget(caps.USD, caps.NanoAiu)
	opt := Options{Mode: ModeLive, Protocol: protocol, Model: os.Getenv("EVAL_MODEL"), Command: command,
		Env: os.Environ(), Timeout: timeout, Budget: budget, Metering: caps.Metering, MaxRetries: 1}
	rep := RunAll(context.Background(), opt, selectedScenarios(t), func(Scenario) (provider.Adapter, error) { return ad, nil })
	rep.CostCapUSD, rep.NanoAiuCap = caps.USD, caps.NanoAiu

	p := outPath(t, ModeLive)
	if err := WriteReport(p, rep); err != nil {
		t.Fatal(err)
	}
	s := rep.Summary
	t.Logf("live report: %s", p)
	t.Logf("accepted %d/%d (skipped %d), interventions %d, false completions %d, reported $%.4f, cost $%s, credits %s",
		s.Accepted, s.Runs, s.Skipped, s.Interventions, s.FalseCompletions, s.ReportedUSD, fmtOpt(s.CostUSD), fmtOptInt(s.NanoAiu))
	if s.CostPerAcceptedUSD != nil {
		t.Logf("cost per accepted result: $%.4f", *s.CostPerAcceptedUSD)
	}
}

// fmtOpt prints an exact figure, or "unknown" when the provider did not report one.
func fmtOpt(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprintf("%.4f", *v)
}

func fmtOptInt(v *int64) string {
	if v == nil {
		return "unknown"
	}
	return strconv.FormatInt(*v, 10)
}
