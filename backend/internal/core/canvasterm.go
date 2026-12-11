package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EnsureCanvasTerminal returns the id of the live interactive shell behind a canvas terminal card,
// starting one if there is none (new card, or the node restarted). The shell runs in the worktree of the
// card's agent, otherwise in the project's work folder.
func (m *Manager) EnsureCanvasTerminal(ctx context.Context, itemID string) (string, error) {
	it, err := m.DB.GetCanvasItem(ctx, itemID)
	if err != nil {
		return "", err
	}
	if it.Type != "terminal" {
		return "", badf("not a terminal item")
	}
	data := map[string]any{}
	_ = json.Unmarshal(it.Data, &data)
	if id, _ := data["pty_id"].(string); id != "" && m.PTY(id) != nil {
		return id, nil
	}
	cwd := filepath.Join(m.Cfg.DataDir, "work", it.ProjectID)
	var env []string
	if aid, _ := data["agent_id"].(string); aid != "" {
		if a, err := m.DB.GetAgent(ctx, aid); err == nil {
			cwd = m.agentCwd(a)
			env, _ = m.AccountEnv(ctx, a.AccountID, false)
		}
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		cwd = filepath.Join(m.Cfg.DataDir, "scratch", "terminal-"+it.ProjectID)
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			return "", err
		}
	}
	if env == nil {
		env = plainShellEnv()
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	id, err := m.StartShell(env, cwd, shell)
	if err != nil {
		return "", err
	}
	data["pty_id"] = id
	nd, _ := json.Marshal(data)
	m.DB.UpdateCanvasItem(ctx, it.ID, nil, nil, nil, nil, nil, nd)
	m.Bus.Publish("canvas.changed", "", it.ProjectID, map[string]string{"item_id": it.ID})
	return id, nil
}

// plainShellEnv is the user's environment without node settings or provider credentials.
func plainShellEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MEOWSTRO_") || k == "CLAUDE_CODE_OAUTH_TOKEN" || k == "COPILOT_GITHUB_TOKEN" || k == "GH_TOKEN" || k == "GITHUB_TOKEN" || k == "PATH" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "PATH="+CLIPath())
}
