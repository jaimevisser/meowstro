package eval

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

// RunAll runs scenarios in order against adapters chosen per scenario and returns one report. Once the budget is
// spent, remaining scenarios are recorded as skipped rather than run.
func RunAll(ctx context.Context, opt Options, scenarios []Scenario, adapterFor func(Scenario) (provider.Adapter, error)) Report {
	if opt.Budget == nil {
		opt.Budget = NewBudget(0, 0)
	}
	rep := Report{Mode: opt.Mode, Protocol: opt.Protocol, Model: opt.Model, Started: time.Now()}
	for _, sc := range scenarios {
		ad, err := adapterFor(sc)
		if err != nil {
			rep.Runs = append(rep.Runs, RunResult{Scenario: sc.ID, Title: sc.Title, Mode: opt.Mode, Protocol: opt.Protocol, Error: err.Error()})
			continue
		}
		rep.Runs = append(rep.Runs, RunScenario(ctx, sc, ad, opt))
	}
	rep.Finished = time.Now()
	rep.Summary = Summarize(rep.Runs)
	return rep
}

// WriteReport writes the report as indented JSON to path.
func WriteReport(path string, rep Report) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
