package eval

// Unsupported returns why a provider cannot be measured on a scenario, or "" when it can. Skipped runs are recorded
// with this reason; they are neither passes nor failures. The matrix is documented in docs/evaluation.md.
//
// Runtime-only skips are not listed here: claude-headless resume is skipped when a cut turn reports no usage.
func Unsupported(protocol string, sc Scenario) string {
	if protocol == "copilot-cli" {
		if len(sc.ExcludeTools) > 0 {
			return "copilot-cli emits no tool_use events: a tool restriction cannot be observed, so a pass could be false"
		}
		if sc.Interrupt {
			return "copilot-cli buffers output until exit and emits EvSession only on the first turn: resume cannot be verified"
		}
	}
	return ""
}
