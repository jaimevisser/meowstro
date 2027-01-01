package core

import (
	"context"
	"encoding/json"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// EnsureCanvasTerminal returns the id of the live interactive shell behind a canvas terminal card,
// starting one if there is none (new card, or the node restarted). The shell runs in the worktree of the
// card's agent, otherwise in the project's work folder.
func (m *Manager) EnsureCanvasTerminal(ctx context.Context, itemID string) (string, error) {
	mu, _ := m.termLocks.LoadOrStore(itemID, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	it, err := m.DB.GetCanvasItem(ctx, itemID)
	if err != nil {
		return "", err
	}
	if it.Type != "terminal" {
		return "", badf("not a terminal item")
	}
	data := map[string]any{}
	_ = json.Unmarshal(it.Data, &data)
	staleID, _ := data["pty_id"].(string)
	if staleID != "" && m.PTY(staleID) != nil {
		slog.Debug("canvas terminal: attach to running shell", "item", it.ID, "pty", staleID)
		return staleID, nil
	}
	pd := m.projectDir(ctx, it.ProjectID)
	cwd := filepath.Join(m.Cfg.DataDir, "work", pd)
	var env []string
	mask := ShellMask{Project: it.ProjectID} // a card with no cat: the project's vault
	aid, _ := data["agent_id"].(string)
	if tid, _ := data["task_id"].(string); aid == "" && tid != "" {
		// a card that shows a task: its shell runs where that task ran
		if t, err := m.DB.GetTask(ctx, tid); err == nil {
			aid = t.AgentID
		}
	}
	if aid != "" {
		if a, err := m.DB.GetAgent(ctx, aid); err == nil {
			cwd = m.agentCwd(a)
			mask = ShellMask{Project: vault.Project(a)}
			env, _ = m.AccountEnv(ctx, a.AccountID, false)
			env = m.withProjectCredential(ctx, a, m.withAttribution(ctx, a, env))
		} else {
			slog.Warn("canvas terminal: agent not found, using project folder", "item", it.ID, "agent", aid, "err", err)
		}
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		cwd = filepath.Join(m.Cfg.DataDir, "scratch", pd, "terminal-"+DirName(it.ID[max(0, len(it.ID)-6):]))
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
	id, err := m.StartShell(mask, env, cwd, shell)
	if err != nil {
		slog.Error("canvas terminal: shell failed to start", "item", it.ID, "shell", shell, "cwd", cwd, "err", err)
		return "", err
	}
	slog.Info("canvas terminal: shell started", "item", it.ID, "pty", id, "shell", shell, "cwd", cwd, "agent", aid, "replaced_stale_pty", staleID)
	data["pty_id"] = id
	nd, _ := json.Marshal(data)
	m.DB.UpdateCanvasItem(ctx, it.ID, nil, nil, nil, nil, nil, nd)
	m.Bus.Publish("canvas.changed", "", it.ProjectID, events.CanvasChanged{ItemID: it.ID})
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

// AgentTerminal returns the shared canvas terminal of an agent: its own terminal card (created on first use)
// or the card named by itemID. The shell runs in the agent's worktree, so user and agent work side by side.
func (m *Manager) AgentTerminal(ctx context.Context, a store.Agent, itemID string) (string, *PTY, error) {
	if a.ProjectID == "" {
		return "", nil, badf("terminals live on a project's canvas: attach a project first")
	}
	if itemID == "" {
		items, _, _ := m.DB.Canvas(ctx, a.ProjectID)
		for _, it := range items {
			var d struct {
				AgentID string `json:"agent_id"`
				TaskID  string `json:"task_id"`
			}
			if it.Type == "terminal" && json.Unmarshal(it.Data, &d) == nil && d.AgentID == a.ID && d.TaskID == "" {
				itemID = it.ID
				break
			}
		}
		if itemID == "" {
			items, _, _ := m.DB.Canvas(ctx, a.ProjectID)
			n := len(items)
			data, _ := json.Marshal(map[string]string{"agent_id": a.ID, "title": a.Name + " · terminal"})
			it, err := m.DB.CreateCanvasItem(ctx, store.CanvasItem{ProjectID: a.ProjectID, Type: "terminal", X: float64(40 + (n%3)*460), Y: float64(40 + (n/3)*280), W: 420, H: 240, Data: data})
			if err != nil {
				return "", nil, err
			}
			itemID = it.ID
			m.Bus.Publish("canvas.changed", a.ID, a.ProjectID, events.CanvasChanged{ItemID: it.ID})
		}
	}
	it, err := m.DB.GetCanvasItem(ctx, itemID)
	if err != nil {
		return "", nil, err
	}
	if it.ProjectID != a.ProjectID {
		return "", nil, badf("that terminal belongs to another project")
	}
	id, err := m.EnsureCanvasTerminal(ctx, itemID)
	if err != nil {
		return "", nil, err
	}
	return itemID, m.PTY(id), nil
}
