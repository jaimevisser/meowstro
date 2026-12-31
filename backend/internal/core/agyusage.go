package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Antigravity (agy) usage meter from `agy usage --json`. The output format is documented in docs/providers.md
// (Google Antigravity section): one JSON object whose command.data.groups[].buckets[] carry remaining_fraction
// (0..1) and reset_time (RFC 3339) per window.

// agyWindow is one usage window of an account, as stored in account_usage.
type agyWindow struct {
	Window   string
	Used     float64 // percent of the window already used, 0..100
	ResetsAt int64   // unix ms, 0 when unknown
}

type agyUsageReport struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Command  struct {
		Data struct {
			Groups []struct {
				Buckets []struct {
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// agyWindowName maps agy's window names to the names the usage widget uses; unknown names are kept as they are.
func agyWindowName(raw string) string {
	switch raw {
	case "weekly":
		return "week"
	case "monthly":
		return "month"
	case "5h":
		return "5h"
	}
	return raw
}

// ParseAgyUsage turns the output of `agy usage --json` into usage windows. Buckets without a window, a
// remaining_fraction outside 0..1 or a reset_time that is not RFC 3339 are skipped. When several groups report the
// same window the one with the highest used percent wins. An unsuccessful status (for example a signed-out account)
// is an error that carries the reason.
func ParseAgyUsage(out []byte) ([]agyWindow, error) {
	var rep agyUsageReport
	if err := json.Unmarshal(out, &rep); err != nil {
		return nil, fmt.Errorf("agy usage output is not JSON: %v", err)
	}
	if rep.Status != "SUCCESS" {
		reason := strings.TrimSpace(rep.Response)
		if len(reason) > 300 {
			reason = reason[:300]
		}
		low := strings.ToLower(reason)
		if strings.Contains(low, "log in") || strings.Contains(low, "login") || strings.Contains(low, "sign in") ||
			strings.Contains(low, "unauthenticated") || strings.Contains(low, "unauthorized") {
			return nil, fmt.Errorf("agy is not signed in for this account; log in again")
		}
		if reason == "" {
			reason = "no reason given"
		}
		return nil, fmt.Errorf("agy usage status %q: %s", rep.Status, reason)
	}
	best := map[string]agyWindow{}
	var order []string
	for _, g := range rep.Command.Data.Groups {
		for _, b := range g.Buckets {
			if b.Window == "" || b.RemainingFraction == nil || b.ResetTime == "" {
				continue
			}
			rf := *b.RemainingFraction
			if math.IsNaN(rf) || rf < 0 || rf > 1 {
				continue
			}
			resets, err := time.Parse(time.RFC3339, b.ResetTime)
			if err != nil {
				continue
			}
			w := agyWindow{Window: agyWindowName(b.Window), Used: math.Round((1-rf)*100*100) / 100, ResetsAt: resets.UnixMilli()}
			cur, seen := best[w.Window]
			if !seen {
				order = append(order, w.Window)
			}
			if !seen || w.Used > cur.Used {
				best[w.Window] = w
			}
		}
	}
	if len(order) == 0 {
		return nil, fmt.Errorf("agy usage reported no usable meter buckets")
	}
	result := make([]agyWindow, 0, len(order))
	for _, k := range order {
		result = append(result, best[k])
	}
	return result, nil
}

// RefreshAgyUsage runs `agy usage --json` with the account's home and stores the windows.
func (m *Manager) RefreshAgyUsage(ctx context.Context, accountID string) error {
	env, err := m.AccountEnv(ctx, accountID, true)
	if err != nil {
		return err
	}
	bin := LookCLI("agy")
	if bin == "" {
		return fmt.Errorf("agy CLI not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
	cmd.Dir = os.TempDir()
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		msg := err.Error()
		if ee, ok := err.(*exec.ExitError); ok {
			if se := strings.TrimSpace(string(ee.Stderr)); se != "" {
				if len(se) > 300 {
					se = se[:300]
				}
				msg += ": " + se
			}
		}
		return fmt.Errorf("agy usage failed: %s", msg)
	}
	return m.storeAgyUsage(ctx, accountID, out)
}

// storeAgyUsage parses the command output and saves the windows (a 0..100 quota, so percent = used).
func (m *Manager) storeAgyUsage(ctx context.Context, accountID string, out []byte) error {
	windows, err := ParseAgyUsage(out)
	if err != nil {
		return err
	}
	for _, w := range windows {
		if err := m.DB.PutUsage(ctx, accountID, w.Window, w.Used, 100, w.ResetsAt); err != nil {
			return err
		}
	}
	m.liveUsage.Store(accountID, true)
	m.Bus.Publish("usage.updated", "", "", events.UsageUpdated{AccountID: accountID})
	return nil
}
