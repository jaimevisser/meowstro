package provider

import "testing"

func TestParseCopilotUsage(t *testing.T) {
	// trimmed from `copilot --usage-output-file` (CLI 1.0.128): totalNanoAiu is cumulative for the session
	complete := []byte(`{"totalPremiumRequestCost":2,"totalNanoAiu":2465650000,"aiCreditsStatus":"complete",
	  "modelMetrics":{"claude-sonnet-5.5":{"totalNanoAiu":2465650000,"usage":{"inputTokens":52857}}},"lastCallInputTokens":26457}`)
	if n, ok, found := ParseCopilotUsage(complete); n != 2465650000 || !ok || !found {
		t.Fatalf("complete: %d %v %v", n, ok, found)
	}
	partial := []byte(`{"totalNanoAiu":100,"aiCreditsStatus":"partial"}`)
	if n, ok, found := ParseCopilotUsage(partial); n != 100 || ok || !found {
		t.Fatalf("partial: %d %v %v", n, ok, found)
	}
	for _, bad := range []string{``, `nope`, `{}`, `{"aiCreditsStatus":"complete"}`} {
		if _, _, found := ParseCopilotUsage([]byte(bad)); found {
			t.Fatalf("%q must report nothing", bad)
		}
	}
}
