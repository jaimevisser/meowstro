package core

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
)

// installTable is the only thing the install endpoint ever runs: provider id -> argv (brew on macOS, npm on Linux).
// The client never supplies a command. agy has no known package, so it only has a hint.
var installTable = map[string][]string{
	"grok":    {"brew", "install", "--cask", "grok-build"}, // NOT `brew install grok`: that is an unrelated regex tool
	"claude":  {"brew", "install", "--cask", "claude-code"},
	"copilot": {"brew", "install", "copilot-cli", "gh"},
}

// installTableLinux is the Linux table: npm global installs (the node's npm prefix is user-owned, so no sudo).
// grok and agy have no known Linux package, so they only get a hint.
var installTableLinux = map[string][]string{
	"claude":  {"npm", "install", "-g", "@anthropic-ai/claude-code"},
	"copilot": {"npm", "install", "-g", "@github/copilot"},
}

// installArgv is the fixed command for a provider on this OS, or nil.
func installArgv(id string) []string {
	if runtime.GOOS == "linux" {
		return installTableLinux[id]
	}
	return installTable[id]
}

const installTimeout = 20 * time.Minute

// InstallRunner runs an install command and returns its combined output (tests inject one; nil runs it for real).
type InstallRunner func(ctx context.Context, argv []string) ([]byte, error)

// InstallResult is the outcome of POST /providers/{id}/install.
type InstallResult struct {
	OK       bool         `json:"ok"`
	Output   string       `json:"output"`
	Error    string       `json:"error"`
	Provider ProviderInfo `json:"provider"`
}

type installState struct {
	mu      sync.Mutex
	running map[string]bool
}

// installCommand is the exact command line shown to the user and run on install ("" = none on this node).
func (m *Manager) installCommand(id string) string {
	argv := installArgv(id)
	if argv == nil {
		return ""
	}
	if m.Cfg.InstallRunner == nil && LookCLI(argv[0]) == "" {
		return ""
	}
	return strings.Join(argv, " ")
}

// InstallProvider installs a provider's CLI with the fixed command for it. One install per provider at a time;
// ctx cancels it (the HTTP request going away stops brew).
func (m *Manager) InstallProvider(ctx context.Context, id string) (InstallResult, error) {
	argv := installArgv(id)
	if argv == nil || m.installCommand(id) == "" {
		return InstallResult{}, fmt.Errorf("%w: no install command for %q on this node", ErrBadRequest, id)
	}
	m.installs.mu.Lock()
	if m.installs.running == nil {
		m.installs.running = map[string]bool{}
	}
	if m.installs.running[id] {
		m.installs.mu.Unlock()
		return InstallResult{}, fmt.Errorf("%w: an install of %q is already running", ErrConflict, id)
	}
	m.installs.running[id] = true
	m.installs.mu.Unlock()
	defer func() {
		m.installs.mu.Lock()
		delete(m.installs.running, id)
		m.installs.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	var out []byte
	var err error
	if m.Cfg.InstallRunner != nil {
		out, err = m.Cfg.InstallRunner(ctx, argv)
	} else {
		out, err = cliCommand(ctx, argv[0], argv[1:]...).CombinedOutput()
	}
	res := InstallResult{OK: err == nil, Output: tailString(string(out), 8000)}
	if err != nil {
		res.Error = err.Error()
		if ctx.Err() != nil {
			res.Error = "install cancelled or timed out: " + ctx.Err().Error()
		}
	}
	for _, p := range m.Providers() {
		if p.ID == id {
			res.Provider = p
		}
	}
	return res, nil
}

func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
