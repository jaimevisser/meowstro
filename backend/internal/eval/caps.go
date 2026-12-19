package eval

import (
	"fmt"
	"math"
	"strconv"
)

// Metering names the usage unit a live provider reports and therefore the cap that applies to it.
const (
	MeteringUSD  = "usd"  // Claude: total_cost_usd per turn
	MeteringNano = "nano" // Copilot: cumulative AI credits per provider session
)

// Caps is the validated spend policy for one live invocation.
type Caps struct {
	Metering string
	USD      float64
	NanoAiu  int64
}

// CapsFor validates the spend caps (raw env values) for a provider. A provider without a metered usage unit is
// refused: its spend could not be capped, so the run would be unbounded.
func CapsFor(protocol, usdEnv, nanoEnv string) (Caps, error) {
	switch protocol {
	case "claude-headless":
		if nanoEnv != "" {
			return Caps{}, fmt.Errorf("%s is metered in USD: set EVAL_MAX_COST_USD, not EVAL_MAX_NANO_AIU", protocol)
		}
		usd, err := parsePositiveUSD(usdEnv)
		if err != nil {
			return Caps{}, err
		}
		return Caps{Metering: MeteringUSD, USD: usd}, nil
	case "copilot-cli":
		if usdEnv != "" {
			return Caps{}, fmt.Errorf("%s is metered in AI credits: set EVAL_MAX_NANO_AIU, not EVAL_MAX_COST_USD", protocol)
		}
		nano, err := strconv.ParseInt(nanoEnv, 10, 64)
		if err != nil || nano <= 0 {
			return Caps{}, fmt.Errorf("EVAL_MAX_NANO_AIU must be a positive integer, got %q", nanoEnv)
		}
		return Caps{Metering: MeteringNano, NanoAiu: nano}, nil
	case "":
		return Caps{}, fmt.Errorf("EVAL_PROTOCOL is required")
	case "fake", "local-llm":
		return Caps{}, fmt.Errorf("%s is not a live agent harness", protocol)
	}
	return Caps{}, fmt.Errorf("%s reports no metered usage: live eval refuses it (no spend cap can be enforced)", protocol)
}

func parsePositiveUSD(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, fmt.Errorf("EVAL_MAX_COST_USD must be a positive finite number, got %q", s)
	}
	return v, nil
}
