package core

import (
	"bufio"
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

// The Copilot model list is account specific and changes often, so it is not hard-coded: the node asks the
// Copilot CLI itself (ACP: initialize + session/new returns the models the account may use) and caches it.

const copilotModelsKey = "copilot_models"

var (
	copilotMu       sync.Mutex
	copilotModels   []ModelInfo
	copilotModelsAt time.Time
)

func (m *Manager) loadCopilotModels() {
	raw, err := m.DB.GetSetting(context.Background(), copilotModelsKey)
	if err != nil {
		return
	}
	var list []ModelInfo
	if json.Unmarshal([]byte(raw), &list) == nil {
		copilotMu.Lock()
		copilotModels = list
		copilotMu.Unlock()
	}
}

// cachedCopilotModels returns the model choices for the provider catalog (Default first).
func cachedCopilotModels() []ModelInfo {
	copilotMu.Lock()
	defer copilotMu.Unlock()
	out := []ModelInfo{{"", "Default"}}
	return append(out, copilotModels...)
}

// maybeRefreshCopilotModels refreshes the list at most every 30 minutes (every 2 when it is still empty).
func (m *Manager) maybeRefreshCopilotModels(accountIDs []string) {
	copilotMu.Lock()
	age := time.Since(copilotModelsAt)
	empty := len(copilotModels) == 0
	copilotMu.Unlock()
	if len(accountIDs) == 0 || (age < 30*time.Minute && !empty) || (empty && age < 2*time.Minute) {
		return
	}
	copilotMu.Lock()
	copilotModelsAt = time.Now()
	copilotMu.Unlock()
	seen := map[string]bool{}
	var all []ModelInfo
	for _, id := range accountIDs {
		list, err := m.fetchCopilotModels(m.ctx, id)
		if err != nil {
			slog.Warn("copilot model list unavailable", "account", id, "err", err)
			continue
		}
		for _, mi := range list {
			if !seen[mi.ID] {
				seen[mi.ID] = true
				all = append(all, mi)
			}
		}
	}
	if len(all) == 0 {
		return
	}
	copilotMu.Lock()
	copilotModels = all
	copilotMu.Unlock()
	b, _ := json.Marshal(all)
	m.DB.SetSetting(context.Background(), copilotModelsKey, string(b))
	slog.Info("copilot model list refreshed", "models", len(all))
}

func (m *Manager) fetchCopilotModels(ctx context.Context, accountID string) ([]ModelInfo, error) {
	env, err := m.AccountEnv(ctx, accountID, true)
	if err != nil {
		return nil, err
	}
	bin := LookCLI("copilot")
	if bin == "" {
		return nil, fmt.Errorf("copilot CLI not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--acp")
	cmd.Dir = os.TempDir()
	cmd.Env = env
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }()
	send := func(v any) {
		b, _ := json.Marshal(v)
		in.Write(append(b, '\n'))
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}})
	send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": os.TempDir(), "mcpServers": []any{}}})
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		var r struct {
			ID     int `json:"id"`
			Result struct {
				Models struct {
					Available []struct {
						ID   string `json:"modelId"`
						Name string `json:"name"`
						Meta *struct {
							Usage string `json:"copilotUsage"`
						} `json:"_meta"`
					} `json:"availableModels"`
				} `json:"models"`
			} `json:"result"`
			Error *struct{ Message string } `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.ID != 2 {
			continue
		}
		if r.Error != nil {
			return nil, fmt.Errorf("%s", r.Error.Message)
		}
		var list []ModelInfo
		for _, a := range r.Result.Models.Available {
			name := a.Name
			if name == "" {
				name = a.ID
			}
			if a.Meta != nil && a.Meta.Usage != "" {
				name += " · " + strings.TrimSpace(a.Meta.Usage)
			}
			list = append(list, ModelInfo{a.ID, name})
		}
		return list, nil
	}
	return nil, fmt.Errorf("copilot --acp ended without a model list")
}
