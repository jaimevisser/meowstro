package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"io"
	"net/http"
	"strings"
	"time"
)

// Live Copilot premium-request usage from the endpoint the Copilot clients use (same source as OpenUsage).
const copilotUsageURL = "https://api.github.com/copilot_internal/user"

func (m *Manager) RefreshCopilotUsage(ctx context.Context, accountID string) error {
	env, err := m.AccountEnv(ctx, accountID, true)
	if err != nil {
		return err
	}
	tok := ""
	for _, k := range []string{"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"} {
		for i := len(env) - 1; i >= 0 && tok == ""; i-- {
			if strings.HasPrefix(env[i], k+"=") {
				tok = env[i][len(k)+1:]
			}
		}
	}
	if tok == "" {
		return fmt.Errorf("no GitHub token stored for this account (COPILOT_GITHUB_TOKEN); log in again")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", copilotUsageURL, nil)
	req.Header.Set("Authorization", "token "+tok)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Editor-Version", "vscode/1.96.2")
	req.Header.Set("Editor-Plugin-Version", "copilot-chat/0.26.7")
	req.Header.Set("User-Agent", "GitHubCopilotChat/0.26.7")
	req.Header.Set("X-Github-Api-Version", "2025-04-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("copilot usage endpoint answered %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	var body struct {
		ResetDate string `json:"quota_reset_date"`
		Snapshots map[string]struct {
			Entitlement      float64  `json:"entitlement"`
			Remaining        float64  `json:"remaining"`
			PercentRemaining *float64 `json:"percent_remaining"`
			Unlimited        bool     `json:"unlimited"`
		} `json:"quota_snapshots"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return err
	}
	q, ok := body.Snapshots["premium_interactions"]
	if !ok || q.Unlimited {
		return fmt.Errorf("the plan reports no metered premium quota (unlimited or not provided)")
	}
	used := 0.0
	switch {
	case q.PercentRemaining != nil:
		used = 100 - *q.PercentRemaining
	case q.Entitlement > 0:
		used = (q.Entitlement - q.Remaining) / q.Entitlement * 100
	}
	var resets int64
	if t, err := time.Parse("2006-01-02", body.ResetDate); err == nil {
		resets = t.UnixMilli()
	} else if t, err := time.Parse(time.RFC3339, body.ResetDate); err == nil {
		resets = t.UnixMilli()
	}
	m.DB.PutUsage(ctx, accountID, "month", used, 100, resets)
	m.liveUsage.Store(accountID, true)
	m.Bus.Publish("usage.updated", "", "", events.UsageUpdated{AccountID: accountID})
	return nil
}
