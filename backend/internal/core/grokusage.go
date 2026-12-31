package core

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/events"
)

// Grok Build usage meter from `grok usage --json` (documented in the CLI's user guide, 17-sessions.md; the
// signed-out error was verified, the success object was NOT seen against a signed-in account). One JSON object:
// {"status":"ok","plan":"Pro","period":"weekly","usedPercent":42.5,"resetsAt":"2026-06-08T00:00:00Z",...}. Any other
// status carries no numbers (managedByTeam, apiKey, modelEndpoint, selfMetered, noBillingData): the meter is then
// reported as unavailable with that reason instead of inventing figures.

type grokUsageReport struct {
	Status      string   `json:"status"`
	Plan        *string  `json:"plan"`
	Period      *string  `json:"period"`
	UsedPercent *float64 `json:"usedPercent"`
	ResetsAt    *string  `json:"resetsAt"`
}

// ParseGrokUsage turns the output of `grok usage --json` into one usage window ("week" or "month").
func ParseGrokUsage(out []byte) (agyWindow, error) {
	var rep grokUsageReport
	trimmed := strings.TrimSpace(string(out))
	if err := json.Unmarshal([]byte(trimmed), &rep); err != nil {
		// a deployment that meters its own turns prints a sentence and exits 0
		if strings.Contains(trimmed, "managed by your team") {
			return agyWindow{}, fmt.Errorf("grok usage limits are managed by your team: no meter here")
		}
		if trimmed == "" {
			return agyWindow{}, fmt.Errorf("grok usage printed nothing")
		}
		return agyWindow{}, fmt.Errorf("grok usage output is not JSON: %v", err)
	}
	switch rep.Status {
	case "ok":
	case "apiKey":
		return agyWindow{}, fmt.Errorf("grok is signed in with an API key: the plan meter does not apply (usage is billed per token)")
	case "managedByTeam", "selfMetered":
		return agyWindow{}, fmt.Errorf("grok usage limits are managed by your team: no meter here")
	case "modelEndpoint":
		return agyWindow{}, fmt.Errorf("grok runs on a custom model endpoint: no plan meter")
	case "noBillingData":
		return agyWindow{}, fmt.Errorf("grok reports no usage data for this plan")
	default:
		return agyWindow{}, fmt.Errorf("grok usage status %q", rep.Status)
	}
	if rep.UsedPercent == nil || math.IsNaN(*rep.UsedPercent) || *rep.UsedPercent < 0 || *rep.UsedPercent > 100 {
		return agyWindow{}, fmt.Errorf("grok usage reported no usable percentage")
	}
	name := "week"
	if rep.Period != nil {
		switch *rep.Period {
		case "weekly":
		case "monthly":
			name = "month"
		default:
			name = *rep.Period
		}
	}
	w := agyWindow{Window: name, Used: math.Round(*rep.UsedPercent*100) / 100}
	if rep.ResetsAt != nil {
		if t, err := time.Parse(time.RFC3339, *rep.ResetsAt); err == nil {
			w.ResetsAt = t.UnixMilli()
		}
	}
	return w, nil
}

// RefreshGrokUsage runs `grok usage --json` with the account's home and stores the window.
func (m *Manager) RefreshGrokUsage(ctx context.Context, accountID string) error {
	env, err := m.AccountEnv(ctx, accountID, true)
	if err != nil {
		return err
	}
	bin := LookCLI("grok")
	if bin == "" {
		return fmt.Errorf("grok CLI not found")
	}
	w, err := grokUsageWindow(ctx, bin, env)
	if err != nil {
		return err
	}
	if err := m.DB.PutUsage(ctx, accountID, w.Window, w.Used, 100, w.ResetsAt); err != nil {
		return err
	}
	m.liveUsage.Store(accountID, true)
	m.Bus.Publish("usage.updated", "", "", events.UsageUpdated{AccountID: accountID})
	return nil
}

// grokUsageWindow runs the binary and parses its answer; a signed-out CLI exits 1 with the reason on stderr.
func grokUsageWindow(ctx context.Context, bin string, env []string) (agyWindow, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
	cmd.Dir = os.TempDir()
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil && len(strings.TrimSpace(string(out))) == 0 {
		msg := err.Error()
		if ee, ok := err.(*exec.ExitError); ok {
			if se := strings.TrimSpace(string(ee.Stderr)); se != "" {
				if strings.Contains(strings.ToLower(se), "not signed in") {
					return agyWindow{}, fmt.Errorf("grok is not signed in for this account; log in again")
				}
				if len(se) > 300 {
					se = se[:300]
				}
				msg += ": " + se
			}
		}
		return agyWindow{}, fmt.Errorf("grok usage failed: %s", msg)
	}
	return ParseGrokUsage(out)
}
