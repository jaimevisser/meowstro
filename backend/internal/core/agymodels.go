package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The Antigravity model list comes from `agy models` (UNVERIFIED output format: one slug per line, possibly with a
// description after whitespace, a "-" bullet or a table header) and is cached like the Copilot list.

const agyModelsKey = "agy_models"

var (
	agyMu       sync.Mutex
	agyModels   []ModelInfo
	agyModelsAt time.Time
)

var agySlug = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// ParseAgyModels extracts model slugs from the output of `agy models`.
func ParseAgyModels(out string) []ModelInfo {
	var list []ModelInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•"))
		line = strings.TrimSpace(strings.ReplaceAll(line, "(default)", ""))
		f := strings.Fields(line)
		if len(f) == 0 || !agySlug.MatchString(f[0]) || !strings.ContainsAny(f[0], "-.0123456789") || seen[f[0]] {
			continue // prose and table headers have no digit or dash
		}
		seen[f[0]] = true
		list = append(list, ModelInfo{f[0], f[0]})
	}
	return list
}

func (m *Manager) loadAgyModels() {
	raw, err := m.DB.GetSetting(context.Background(), agyModelsKey)
	if err != nil {
		return
	}
	var list []ModelInfo
	if json.Unmarshal([]byte(raw), &list) == nil {
		agyMu.Lock()
		agyModels = list
		agyMu.Unlock()
	}
}

func cachedAgyModels() []ModelInfo {
	agyMu.Lock()
	defer agyMu.Unlock()
	return append([]ModelInfo{{"", "Default"}}, agyModels...)
}

// maybeRefreshAgyModels refreshes the list at most every 30 minutes (every 2 when it is still empty).
func (m *Manager) maybeRefreshAgyModels(accountIDs []string) {
	agyMu.Lock()
	age, empty := time.Since(agyModelsAt), len(agyModels) == 0
	agyMu.Unlock()
	if len(accountIDs) == 0 || (age < 30*time.Minute && !empty) || (empty && age < 2*time.Minute) {
		return
	}
	agyMu.Lock()
	agyModelsAt = time.Now()
	agyMu.Unlock()
	for _, id := range accountIDs {
		list, err := m.fetchAgyModels(m.ctx, id)
		if err != nil || len(list) == 0 {
			slog.Warn("agy model list unavailable", "account", id, "err", err)
			continue
		}
		agyMu.Lock()
		agyModels = list
		agyMu.Unlock()
		b, _ := json.Marshal(list)
		m.DB.SetSetting(context.Background(), agyModelsKey, string(b))
		slog.Info("agy model list refreshed", "models", len(list))
		return
	}
}

func (m *Manager) fetchAgyModels(ctx context.Context, accountID string) ([]ModelInfo, error) {
	env, err := m.AccountEnv(ctx, accountID, true)
	if err != nil {
		return nil, err
	}
	bin := LookCLI("agy")
	if bin == "" {
		return nil, fmt.Errorf("agy CLI not found")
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
	return ParseAgyModels(string(out)), nil
}
