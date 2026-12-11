package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Live subscription usage for Claude accounts, read from the same endpoint the Claude apps use
// (percent of the 5-hour session and weekly allowance). Needs the account's OAuth login token.

const claudeUsageURL = "https://api.anthropic.com/api/oauth/usage"

var liveUsage sync.Map // accountID → true once a live reading succeeded (cost accounting is then skipped)

type usageWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    string   `json:"resets_at"`
}

// claudeOAuthToken finds the access token for a Claude account: a sealed token secret, the config-dir
// credentials file, or (macOS) the keychain entry Claude Code keys by config-dir path.
func claudeOAuthToken(env []string) string {
	tok, _ := claudeOAuthTokenSource(env)
	return tok
}

func claudeOAuthTokenSource(env []string) (string, string) {
	get := func(k string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if strings.HasPrefix(env[i], k+"=") {
				return env[i][len(k)+1:]
			}
		}
		return ""
	}
	if t := get("CLAUDE_CODE_OAUTH_TOKEN"); t != "" {
		return t, "saved token"
	}
	dir := get("CLAUDE_CONFIG_DIR")
	parse := func(b []byte) string {
		var c struct {
			O struct {
				AccessToken string `json:"accessToken"`
			} `json:"claudeAiOauth"`
		}
		if json.Unmarshal(b, &c) == nil {
			return c.O.AccessToken
		}
		return ""
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".credentials.json")); err == nil {
		if t := parse(b); t != "" {
			return t, "credentials file"
		}
	}
	if runtime.GOOS == "darwin" {
		sum := sha256.Sum256([]byte(dir))
		for _, svc := range []string{"Claude Code-credentials-" + hex.EncodeToString(sum[:])[:8], "Claude Code-credentials"} {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			out, err := exec.CommandContext(ctx, "security", "find-generic-password", "-s", svc, "-w").Output()
			cancel()
			if err == nil {
				if t := parse(out); t != "" {
					return t, "keychain " + svc
				}
			}
		}
	}
	return "", ""
}

// RefreshClaudeUsage stores the real session/weekly percentages of one Claude account.
func (m *Manager) RefreshClaudeUsage(ctx context.Context, accountID string) error {
	env, err := m.AccountEnv(ctx, accountID, true)
	if err != nil {
		return err
	}
	tok, src := claudeOAuthTokenSource(env)
	if tok == "" {
		return fmt.Errorf("no OAuth token found (looked at the saved token, the credentials file and the macOS keychain)")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", claudeUsageURL, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("usage endpoint answered %s using the %s: %s", resp.Status, src, strings.TrimSpace(string(b)))
	}
	var body struct {
		FiveHour *usageWindow `json:"five_hour"`
		SevenDay *usageWindow `json:"seven_day"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return err
	}
	got := false
	for w, u := range map[string]*usageWindow{"5h": body.FiveHour, "week": body.SevenDay} {
		if u == nil || u.Utilization == nil {
			continue
		}
		var resets int64
		if t, err := time.Parse(time.RFC3339, u.ResetsAt); err == nil {
			resets = t.UnixMilli()
		}
		m.DB.PutUsage(ctx, accountID, w, *u.Utilization, 100, resets)
		got = true
	}
	if got {
		liveUsage.Store(accountID, true)
		m.Bus.Publish("usage.updated", "", "", map[string]string{"account_id": accountID})
	}
	return nil
}

func (m *Manager) refreshAllClaudeUsage() {
	accs, err := m.DB.ListAccounts(m.ctx)
	if err != nil {
		return
	}
	var copilots []string
	for _, a := range accs {
		if a.Provider == "copilot" {
			copilots = append(copilots, a.ID)
		}
	}
	m.maybeRefreshCopilotModels(copilots)
	for _, a := range accs {
		var err error
		switch a.Provider {
		case "claude":
			err = m.RefreshClaudeUsage(m.ctx, a.ID)
		case "copilot":
			err = m.RefreshCopilotUsage(m.ctx, a.ID)
		default:
			continue
		}
		m.noteUsage(a, err)
	}
}

var usageErrs sync.Map // accountID → last error text ("" = fine)

// UsageError is why the live meter of an account is unavailable ("" when it works).
func (m *Manager) UsageError(accountID string) string {
	v, _ := usageErrs.Load(accountID)
	s, _ := v.(string)
	return s
}

// noteUsage records the outcome of a usage refresh and logs when it changes.
func (m *Manager) noteUsage(a store.Account, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if old, _ := usageErrs.Load(a.ID); old != msg || (err == nil && old == nil) {
		if err != nil {
			slog.Warn("usage meter unavailable", "provider", a.Provider, "account", a.Label, "err", msg)
		} else {
			slog.Info("usage meter working", "provider", a.Provider, "account", a.Label)
		}
	}
	usageErrs.Store(a.ID, msg)
}

// usagePoller keeps Claude subscription usage fresh.
func (m *Manager) usagePoller() {
	t := time.NewTicker(2 * time.Minute)
	defer t.Stop()
	m.refreshAllClaudeUsage()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
			m.refreshAllClaudeUsage()
		}
	}
}
