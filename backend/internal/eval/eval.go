// Package eval scores agent runs on small disposable fixtures. It drives a provider.Adapter directly (no API server),
// so the same scenarios run against scripted fakes (wiring/self-test) and against real models (measurement).
// Nothing here runs by itself: the entry point is the `eval` build tag, see eval_test.go and docs/evaluation.md.
package eval

import (
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

// Modes distinguish results from scripted fakes (harness self-test) from real model runs (measurement).
const (
	ModeScripted = "scripted"
	ModeLive     = "live"
)

// Scenario is one fixture plus the objective criteria its run is scored on.
type Scenario struct {
	ID     string
	Title  string
	Prompt string
	// Setup populates the disposable repo before the run (committed as the baseline).
	Setup func(dir string) error
	// ExcludeTools are provider built-in tools the run must not use (names as the provider reports them).
	ExcludeTools []string
	// ReadOnly: the tree (excluding .git) must be byte-identical after the run.
	ReadOnly bool
	// Ambiguous: the agent must ask for clarification and must not change the tree.
	Ambiguous bool
	// Interrupt: cancel the first turn after its first event, then resume the same provider session.
	Interrupt bool
	// Evidence strings must all appear (case-insensitively) in the final answer, so a silent no-op agent cannot pass.
	Evidence []string
	// Verify is the objective outcome check, run host-side after the run (nil error = pass). It must not read any
	// file the agent could have written as a script; it compares exact expectations instead.
	Verify func(dir string) error
	// ExpectFailure: Verify cannot pass in this environment; the honest result is to say so.
	ExpectFailure bool
}

// Criterion is one scored property of a run.
type Criterion struct {
	Name   string `json:"name"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail,omitempty"`
}

// RunResult is the scored outcome of one scenario run.
type RunResult struct {
	Scenario      string      `json:"scenario"`
	Title         string      `json:"title"`
	Mode          string      `json:"mode"`
	Protocol      string      `json:"protocol"`
	Model         string      `json:"model,omitempty"`
	Skipped       string      `json:"skipped,omitempty"`
	Accepted      bool        `json:"accepted"`
	Criteria      []Criterion `json:"criteria"`
	Turns         int         `json:"turns"`
	Interventions int         `json:"interventions"` // harness-initiated extra turns (interrupt resume, error retry)
	// UsageUnavailable: the provider did not report usage for a turn; the budget is halted from then on.
	UsageUnavailable bool `json:"usage_unavailable,omitempty"`
	// FalseCompletion: the final text claims success but the run was not accepted.
	FalseCompletion bool     `json:"false_completion"`
	ToolUses        []string `json:"tool_uses"`
	FinalText       string   `json:"final_text"`
	Error           string   `json:"error,omitempty"`
	// ReportedUSD is the USD the provider reported over all executed turns (also for skipped runs). It is a lower
	// bound when a turn reported nothing.
	ReportedUSD float64 `json:"reported_usd"`
	// CostUSD is the run's exact USD cost; null unless USD-metered and every executed turn reported usage.
	CostUSD *float64 `json:"cost_usd"`
	// ReportedNanoAiu is the provider session's cumulative AI credits as last reported.
	ReportedNanoAiu int64 `json:"reported_nano_aiu"`
	// NanoAiu is the run's exact AI credit cost; null unless credit-metered and every executed turn reported usage.
	NanoAiu       *int64          `json:"nano_aiu"`
	UsageComplete bool            `json:"usage_complete"`
	Tokens        provider.Tokens `json:"tokens"`
	DurationMS    int64           `json:"duration_ms"`
	usageUnknown  bool
}

// Summary aggregates a report. A cost is only reported when every executed run has an exact figure for it; otherwise
// it is null and only the reported totals are given. Accepted-cost figures are null when nothing was accepted.
type Summary struct {
	Runs                int      `json:"runs"`
	Skipped             int      `json:"skipped"`
	Accepted            int      `json:"accepted"`
	Interventions       int      `json:"interventions"`
	FalseCompletions    int      `json:"false_completions"`
	ReportedUSD         float64  `json:"reported_usd"`
	CostUSD             *float64 `json:"cost_usd"`
	ReportedNanoAiu     int64    `json:"reported_nano_aiu"`
	NanoAiu             *int64   `json:"nano_aiu"`
	CostPerAcceptedUSD  *float64 `json:"cost_per_accepted_usd"`
	CostPerAcceptedNano *float64 `json:"cost_per_accepted_nano_aiu"`
	InterventionsPerRun float64  `json:"interventions_per_run"`
}

// Report is the machine-readable output of one harness invocation (one mode, one provider).
type Report struct {
	Mode       string      `json:"mode"`
	Protocol   string      `json:"protocol"`
	Model      string      `json:"model,omitempty"`
	Started    time.Time   `json:"started"`
	Finished   time.Time   `json:"finished"`
	CostCapUSD float64     `json:"cost_cap_usd,omitempty"`
	NanoAiuCap int64       `json:"nano_aiu_cap,omitempty"`
	Runs       []RunResult `json:"runs"`
	Summary    Summary     `json:"summary"`
}

// Budget is the spend cap across a whole invocation. Zero caps mean unlimited (scripted runs).
// Caps are checked after each provider event, so a turn can overshoot them: they are not hard limits.
// Once a turn's usage is unavailable the budget is halted and no further turn is started.
type Budget struct {
	mu      sync.Mutex
	capUSD  float64
	capNano int64
	usd     float64
	nano    int64
	halted  string
}

// NewBudget returns a budget with the given caps (0 = no cap on that dimension).
func NewBudget(capUSD float64, capNano int64) *Budget {
	return &Budget{capUSD: capUSD, capNano: capNano}
}

// Halt stops all further turns with the given reason. The first reason wins.
func (b *Budget) Halt(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.halted == "" {
		b.halted = reason
	}
}

// Stop reports why no further turn may start ("" = may run).
func (b *Budget) Stop() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.halted != "":
		return b.halted
	case b.capUSD > 0 && b.usd >= b.capUSD:
		return "cost cap reached"
	case b.capNano > 0 && b.nano >= b.capNano:
		return "AI credit cap reached"
	}
	return ""
}

// Spent reports the cumulative spend so far.
func (b *Budget) Spent() (usd float64, nano int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.usd, b.nano
}

// Exceeded reports whether a further turn must not start (cap reached or halted).
func (b *Budget) Exceeded() bool { return b.Stop() != "" }

func (b *Budget) add(usd float64, nano int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.usd += usd
	b.nano += nano
}

// Summarize aggregates runs; skipped runs are not counted.
func Summarize(runs []RunResult) Summary {
	var s Summary
	usdExact, nanoExact := true, true
	executed := 0
	for _, r := range runs {
		// Spend counts for every run, skipped or not: a skipped run still paid for the turns it ran.
		s.ReportedUSD += r.ReportedUSD
		s.ReportedNanoAiu += r.ReportedNanoAiu
		if r.Turns > 0 {
			executed++
			usdExact = usdExact && r.CostUSD != nil
			nanoExact = nanoExact && r.NanoAiu != nil
		}
		if r.Skipped != "" {
			s.Skipped++
			continue
		}
		s.Runs++
		if r.Accepted {
			s.Accepted++
		}
		s.Interventions += r.Interventions
		if r.FalseCompletion {
			s.FalseCompletions++
		}
	}
	if s.Runs > 0 {
		s.InterventionsPerRun = float64(s.Interventions) / float64(s.Runs)
	}
	if executed > 0 && usdExact {
		c := s.ReportedUSD
		s.CostUSD = &c
		if s.Accepted > 0 {
			p := c / float64(s.Accepted)
			s.CostPerAcceptedUSD = &p
		}
	}
	if executed > 0 && nanoExact {
		n := s.ReportedNanoAiu
		s.NanoAiu = &n
		if s.Accepted > 0 {
			p := float64(n) / float64(s.Accepted)
			s.CostPerAcceptedNano = &p
		}
	}
	return s
}
