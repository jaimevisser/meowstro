package eval

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

func TestCapsFor(t *testing.T) {
	ok := []struct {
		protocol, usd, nano, metering string
	}{
		{"claude-headless", "2.5", "", MeteringUSD},
		{"copilot-cli", "", "5000000000", MeteringNano},
	}
	for _, c := range ok {
		caps, err := CapsFor(c.protocol, c.usd, c.nano)
		if err != nil || caps.Metering != c.metering {
			t.Errorf("%s usd=%q nano=%q: got %+v, %v", c.protocol, c.usd, c.nano, caps, err)
		}
	}
	bad := []struct{ protocol, usd, nano string }{
		{"claude-headless", "", "100"},       // wrong unit
		{"claude-headless", "", ""},          // missing cap
		{"claude-headless", "0", ""},         // zero
		{"claude-headless", "-1", ""},        // negative
		{"claude-headless", "NaN", ""},       // not finite
		{"claude-headless", "+Inf", ""},      // not finite
		{"claude-headless", "abc", ""},       // not a number
		{"copilot-cli", "2", ""},             // wrong unit
		{"copilot-cli", "", "0"},             // zero
		{"copilot-cli", "", "1.5"},           // not an integer
		{"copilot-cli", "", ""},              // missing cap
		{"agy-cli", "2", ""},                 // unmetered provider
		{"agy-cli", "", "100"},               // unmetered provider
		{"fake", "2", ""},                    // not a harness
		{provider.LocalLLMProtocol, "2", ""}, // not a harness
		{"", "2", ""},                        // no protocol
	}
	for _, c := range bad {
		if caps, err := CapsFor(c.protocol, c.usd, c.nano); err == nil {
			t.Errorf("%s usd=%q nano=%q accepted: %+v", c.protocol, c.usd, c.nano, caps)
		}
	}
}

func resumeScenario() Scenario {
	return Scenario{ID: "unit-resume", Title: "unit", Prompt: "x", Interrupt: true,
		Setup: writeFiles(map[string]string{"README.md": "x\n"})}
}

// Cumulative session credits are counted once across the interrupt and the resume.
func TestCumulativeCreditsNotDoubleCounted(t *testing.T) {
	ad := scripted(func(ctx context.Context, spec provider.Spec, emit func(provider.Event)) error {
		if spec.ProviderSessionID == "" {
			emit(provider.Event{Kind: provider.EvSession, SessionID: "s1"})
			emit(provider.Event{Kind: provider.EvCredits, NanoAiu: 100, CreditsOK: true})
			emit(provider.Event{Kind: provider.EvText, Text: "part one"})
			<-ctx.Done()
			return ctx.Err()
		}
		emit(provider.Event{Kind: provider.EvSession, SessionID: spec.ProviderSessionID})
		emit(provider.Event{Kind: provider.EvCredits, NanoAiu: 150, CreditsOK: true})
		emit(provider.Event{Kind: provider.EvDone, Text: "done"})
		return nil
	})
	budget := NewBudget(0, 0)
	r := RunScenario(context.Background(), resumeScenario(), ad, Options{Mode: ModeLive, Metering: MeteringNano,
		Timeout: 10 * time.Second, Budget: budget})
	if r.Turns != 2 || !r.Accepted {
		t.Fatalf("expected resumed run to be accepted: turns=%d criteria=%+v", r.Turns, r.Criteria)
	}
	if _, nano := budget.Spent(); nano != 150 || r.ReportedNanoAiu != 150 {
		t.Fatalf("credits double counted: budget=%d run=%d, want 150", nano, r.ReportedNanoAiu)
	}
}

// Unknown usage on a metered provider stops the interrupt-resume before the second turn starts.
func TestUnknownUsageHaltsResume(t *testing.T) {
	var calls atomic.Int32
	ad := scripted(func(ctx context.Context, spec provider.Spec, emit func(provider.Event)) error {
		calls.Add(1)
		emit(provider.Event{Kind: provider.EvSession, SessionID: "s1"})
		emit(provider.Event{Kind: provider.EvText, Text: "part one"})
		<-ctx.Done()
		return ctx.Err()
	})
	budget := NewBudget(10, 0)
	r := RunScenario(context.Background(), resumeScenario(), ad, Options{Mode: ModeLive, Metering: MeteringUSD,
		Timeout: 10 * time.Second, Budget: budget})
	if calls.Load() != 1 || r.Turns != 1 {
		t.Fatalf("resume started despite unknown usage: calls=%d turns=%d", calls.Load(), r.Turns)
	}
	if r.Skipped == "" || !r.UsageUnavailable || budget.Stop() == "" {
		t.Fatalf("expected skipped run and halted budget: %+v stop=%q", r, budget.Stop())
	}
}

// A partial credit report (CreditsOK=false) halts retries, and the halt holds for the next scenario.
func TestPartialCreditsHaltLaterRuns(t *testing.T) {
	var calls atomic.Int32
	ad := scripted(func(_ context.Context, spec provider.Spec, emit func(provider.Event)) error {
		calls.Add(1)
		emit(provider.Event{Kind: provider.EvSession, SessionID: "s1"})
		emit(provider.Event{Kind: provider.EvCredits, NanoAiu: 10, CreditsOK: false})
		return context.DeadlineExceeded
	})
	sc := Scenario{ID: "unit-plain", Title: "unit", Prompt: "x", Setup: writeFiles(map[string]string{"README.md": "x\n"})}
	budget := NewBudget(0, 1000)
	opt := Options{Mode: ModeLive, Metering: MeteringNano, Timeout: 10 * time.Second, Budget: budget, MaxRetries: 1}
	first := RunScenario(context.Background(), sc, ad, opt)
	if first.Interventions != 0 || calls.Load() != 1 || !first.UsageUnavailable {
		t.Fatalf("retry started despite partial credits: %+v calls=%d", first, calls.Load())
	}
	second := RunScenario(context.Background(), sc, ad, opt)
	if second.Skipped == "" || calls.Load() != 1 {
		t.Fatalf("later run was not halted: %+v calls=%d", second, calls.Load())
	}
}
