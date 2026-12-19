package eval

// account adds one executed turn to the run. Unknown usage on a metered run is recorded as unknown, never as zero.
func (r *RunResult) account(t turnResult, metering string) {
	r.Turns++
	r.ReportedUSD += t.costUSD
	r.ReportedNanoAiu = max(r.ReportedNanoAiu, t.nanoAiu)
	r.Tokens = addTokens(r.Tokens, t.tokens)
	if metering != "" && !t.usageKnown {
		r.usageUnknown = true
		r.UsageUnavailable = true
	}
}

// settleSpend sets the exact cost fields. They stay null unless the run is metered in the unit and every executed
// turn reported usage.
func (r *RunResult) settleSpend(metering string) {
	r.UsageComplete = metering != "" && r.Turns > 0 && !r.usageUnknown
	r.CostUSD, r.NanoAiu = nil, nil
	if !r.UsageComplete {
		return
	}
	switch metering {
	case MeteringUSD:
		usd := r.ReportedUSD
		r.CostUSD = &usd
	case MeteringNano:
		nano := r.ReportedNanoAiu
		r.NanoAiu = &nano
	}
}
