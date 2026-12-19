package eval

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

// usageTurn is a first turn that reports usage, emits text (the harness cuts it) and waits to be cancelled.
func usageTurn(usd float64, nano int64) scripted {
	return func(ctx context.Context, spec provider.Spec, emit func(provider.Event)) error {
		emit(provider.Event{Kind: provider.EvSession, SessionID: "s1"})
		if usd > 0 {
			emit(provider.Event{Kind: provider.EvUsage, CostUSD: usd})
		}
		if nano > 0 {
			emit(provider.Event{Kind: provider.EvCredits, NanoAiu: nano, CreditsOK: true})
		}
		emit(provider.Event{Kind: provider.EvText, Text: "part one"})
		<-ctx.Done()
		return ctx.Err()
	}
}

func TestUnsupportedMatrix(t *testing.T) {
	restricted, _ := ScenarioByID("restricted-tools")
	resume, _ := ScenarioByID("resume")
	clarify, _ := ScenarioByID("clarify")
	if r := Unsupported("copilot-cli", restricted); r == "" {
		t.Error("copilot-cli restricted-tools must be skipped")
	}
	if r := Unsupported("copilot-cli", resume); r == "" {
		t.Error("copilot-cli resume must be skipped")
	}
	if r := Unsupported("copilot-cli", clarify); r != "" {
		t.Errorf("copilot-cli clarify is supported, got %q", r)
	}
	if r := Unsupported("claude-headless", restricted); r != "" {
		t.Errorf("claude-headless restricted-tools is supported, got %q", r)
	}
	if r := Unsupported("claude-headless", resume); r != "" {
		t.Errorf("claude resume is decided at runtime, got %q", r)
	}
}

func TestUnsupportedScenarioIsSkippedWithoutRunning(t *testing.T) {
	var calls atomic.Int32
	ad := scripted(func(context.Context, provider.Spec, func(provider.Event)) error {
		calls.Add(1)
		return nil
	})
	sc, _ := ScenarioByID("restricted-tools")
	r := RunScenario(context.Background(), sc, ad, Options{Mode: ModeLive, Protocol: "copilot-cli", Metering: MeteringNano,
		Timeout: time.Second})
	if r.Skipped == "" || r.Accepted || calls.Load() != 0 || r.Turns != 0 {
		t.Fatalf("expected an unrun skip with a reason: %+v calls=%d", r, calls.Load())
	}
}

// A cap hit after the first turn skips the resume, but that turn's reported USD is kept and stays exact.
func TestSkippedResumeKeepsFirstTurnSpend(t *testing.T) {
	sc := resumeScenario()
	budget := NewBudget(0.2, 0)
	r := RunScenario(context.Background(), sc, usageTurn(0.25, 0), Options{Mode: ModeLive, Protocol: "claude-headless",
		Metering: MeteringUSD, Timeout: 10 * time.Second, Budget: budget})
	if r.Skipped == "" || r.Turns != 1 {
		t.Fatalf("expected resume skipped after one turn: %+v", r)
	}
	if r.ReportedUSD != 0.25 || r.CostUSD == nil || *r.CostUSD != 0.25 || !r.UsageComplete {
		t.Fatalf("first-turn spend lost: reported=%v cost=%v complete=%v", r.ReportedUSD, r.CostUSD, r.UsageComplete)
	}
	s := Summarize([]RunResult{r})
	if s.ReportedUSD != 0.25 || s.CostUSD == nil || *s.CostUSD != 0.25 || s.Skipped != 1 || s.Runs != 0 {
		t.Fatalf("summary dropped skipped spend: %+v", s)
	}
}

// A cut turn that reports no usage leaves its spend unknown: null, never $0.
func TestUnknownSpendIsNullNotZero(t *testing.T) {
	budget := NewBudget(10, 0)
	r := RunScenario(context.Background(), resumeScenario(), usageTurn(0, 0), Options{Mode: ModeLive,
		Protocol: "claude-headless", Metering: MeteringUSD, Timeout: 10 * time.Second, Budget: budget})
	if r.Skipped == "" || r.CostUSD != nil || r.UsageComplete || !r.UsageUnavailable {
		t.Fatalf("unknown usage must halt and stay null: %+v", r)
	}
	s := Summarize([]RunResult{r})
	if s.CostUSD != nil || s.CostPerAcceptedUSD != nil {
		t.Fatalf("summary reports unknown USD as a figure: %+v", s)
	}
}

// Copilot credits are never presented as USD: cost_usd stays null, the credit figure is exact.
func TestCopilotCreditsNeverLabelledUSD(t *testing.T) {
	sc, _ := ScenarioByID("clarify")
	ad := scripted(func(_ context.Context, _ provider.Spec, emit func(provider.Event)) error {
		emit(provider.Event{Kind: provider.EvSession, SessionID: "s1"})
		emit(provider.Event{Kind: provider.EvCredits, NanoAiu: 4200, CreditsOK: true})
		emit(provider.Event{Kind: provider.EvText, Text: "Which config file do you mean?"})
		emit(provider.Event{Kind: provider.EvDone})
		return nil
	})
	r := RunScenario(context.Background(), sc, ad, Options{Mode: ModeLive, Protocol: "copilot-cli",
		Metering: MeteringNano, Timeout: 10 * time.Second, Budget: NewBudget(0, 10000)})
	if r.CostUSD != nil || r.NanoAiu == nil || *r.NanoAiu != 4200 {
		t.Fatalf("credits mislabelled: cost=%v nano=%v", r.CostUSD, r.NanoAiu)
	}
	s := Summarize([]RunResult{r})
	if s.CostUSD != nil || s.NanoAiu == nil || *s.NanoAiu != 4200 || s.CostPerAcceptedUSD != nil {
		t.Fatalf("summary mislabels credits: %+v", s)
	}
}
