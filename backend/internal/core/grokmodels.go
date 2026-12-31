package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// The Grok model list comes from `grok models`. Signed out it prints "You are not authenticated." and a single
// "* default (default)" entry (verified); the signed-in format is UNVERIFIED, so the parser takes one slug per line
// (optionally after a "*" or "-" bullet, with a description or "(default)" after whitespace) like the agy list. The
// list is cached like the Copilot and agy ones.

const grokModelsKey = "grok_models"

var (
	grokMu       sync.Mutex
	grokModels   []ModelInfo
	grokModelsAt time.Time
)

// ParseGrokModels extracts model ids from the output of `grok models`. "default" is the account's own default and is
// already the first entry of the picker, so it is skipped.
func ParseGrokModels(out string) []ModelInfo {
	var list []ModelInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•"))
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == "default" || !agySlug.MatchString(f[0]) || !strings.ContainsAny(f[0], "-.0123456789") || seen[f[0]] {
			continue // prose ("You are not authenticated.") and headers have no digit or dash
		}
		seen[f[0]] = true
		list = append(list, ModelInfo{f[0], f[0]})
	}
	return list
}

func (m *Manager) loadGrokModels() {
	raw, err := m.DB.GetSetting(context.Background(), grokModelsKey)
	if err != nil {
		return
	}
	var list []ModelInfo
	if json.Unmarshal([]byte(raw), &list) == nil {
		grokMu.Lock()
		grokModels = list
		grokMu.Unlock()
	}
}

func cachedGrokModels() []ModelInfo {
	grokMu.Lock()
	defer grokMu.Unlock()
	return append([]ModelInfo{{"", "Default"}}, grokModels...)
}

// maybeRefreshGrokModels refreshes the list at most every 30 minutes (every 2 when it is still empty).
func (m *Manager) maybeRefreshGrokModels(accountIDs []string) {
	grokMu.Lock()
	age, empty := time.Since(grokModelsAt), len(grokModels) == 0
	grokMu.Unlock()
	if len(accountIDs) == 0 || (age < 30*time.Minute && !empty) || (empty && age < 2*time.Minute) {
		return
	}
	grokMu.Lock()
	grokModelsAt = time.Now()
	grokMu.Unlock()
	for _, id := range accountIDs {
		list, err := m.fetchGrokModels(m.ctx, id)
		if err != nil || len(list) == 0 {
			slog.Warn("grok model list unavailable", "account", id, "err", err)
			continue
		}
		grokMu.Lock()
		grokModels = list
		grokMu.Unlock()
		b, _ := json.Marshal(list)
		m.DB.SetSetting(context.Background(), grokModelsKey, string(b))
		slog.Info("grok model list refreshed", "models", len(list))
		return
	}
}

func (m *Manager) fetchGrokModels(ctx context.Context, accountID string) ([]ModelInfo, error) {
	env, err := m.AccountEnv(ctx, accountID, true)
	if err != nil {
		return nil, err
	}
	bin := LookCLI("grok")
	if bin == "" {
		return nil, fmt.Errorf("grok CLI not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "models")
	cmd.Dir = os.TempDir()
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return ParseGrokModels(string(out)), nil
}
