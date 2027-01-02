package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// LoginMethod is one way to sign in to a provider.
type LoginMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Default     bool   `json:"default"`
}

// ProviderInfo is a provider catalog entry for the Add account wizard.
type ProviderInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Dev         bool   `json:"dev"`
	Installed   bool   `json:"installed"`
	CLIPath     string `json:"cli_path"`
	InstallHint string `json:"install_hint"`
	// InstallCommand is the exact command POST /providers/{id}/install runs ("" = none on this node: not macOS with
	// Homebrew, or no known package).
	InstallCommand string           `json:"install_command"`
	Methods        []LoginMethod    `json:"methods"`
	Models         []ModelInfo      `json:"models"`
	Efforts        []ModelInfo      `json:"efforts"`  // reasoning effort levels, empty when unsupported
	Contexts       []ModelInfo      `json:"contexts"` // context window sizes, empty when unsupported
	Defaults       ProviderDefaults `json:"defaults"`
}

// ModelInfo is a selectable model; an empty ID means the provider default.
type ModelInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Providers lists the providers the wizard offers, with whether their CLI is installed on this node.
func (m *Manager) Providers() []ProviderInfo {
	cl := LookCLI("claude")
	gh := LookCLI("gh")
	cp := LookCLI("copilot")
	list := m.providerCatalog(cl, gh, cp)
	for i := range list {
		if !list[i].Installed {
			list[i].InstallCommand = m.installCommand(list[i].ID)
		}
		list[i].Defaults = m.DefaultsFor(context.Background(), list[i].ID)
	}
	return list
}

func (m *Manager) providerCatalog(cl, gh, cp string) []ProviderInfo {
	return []ProviderInfo{
		{ID: "claude", Name: "Claude", Description: "Anthropic Claude Code (Pro, Max, Team or Enterprise)", Installed: cl != "", CLIPath: cl,
			InstallHint: provider.InstallHint("claude"),
			Methods: []LoginMethod{
				{ID: "token", Name: "Long-lived token", Description: "One-year token (claude setup-token) that syncs to every paired node, so each is ready without signing in again. Subscription plans only.", Default: true},
				{ID: "login", Name: "Sign in with browser", Description: "Signs in this node only. This node becomes the account's usage meter."},
			},
			Models:   []ModelInfo{{"", "Default"}, {"opus", "Opus"}, {"sonnet", "Sonnet"}, {"haiku", "Haiku"}},
			Efforts:  []ModelInfo{{"", "Default"}, {"low", "Low"}, {"medium", "Medium"}, {"high", "High"}, {"max", "Max"}},
			Contexts: []ModelInfo{{"", "Standard"}, {"1m", "1M tokens"}}},
		{ID: "copilot", Name: "GitHub Copilot", Description: "GitHub Copilot CLI", Installed: cp != "" && gh != "", CLIPath: cp,
			InstallHint: provider.InstallHint("copilot"),
			Methods: []LoginMethod{
				{ID: "device", Name: "GitHub device code", Description: "Enter a one-time code on github.com.", Default: true},
				{ID: "copilot", Name: "Copilot CLI login", Description: "Uses copilot login --device-code."},
			},
			Models:  cachedCopilotModels(),
			Efforts: []ModelInfo{{"", "Default"}, {"low", "Low"}, {"medium", "Medium"}, {"high", "High"}}},
		{ID: "agy", Name: "Google Antigravity", Description: "Google Antigravity CLI (agy), works with a free personal Google account", Installed: LookCLI("agy") != "", CLIPath: LookCLI("agy"),
			InstallHint: provider.InstallHint("agy"),
			Methods: []LoginMethod{
				{ID: "login", Name: "Sign in with Google", Description: "Runs agy login --no-browser; open the link and paste the code.", Default: true},
			},
			Models:  cachedAgyModels(),
			Efforts: []ModelInfo{{"", "Default"}, {"low", "Low"}, {"medium", "Medium"}, {"high", "High"}, {"xhigh", "Extra high"}, {"max", "Max"}, {"none", "None"}}},
		{ID: "grok", Name: "Grok Build", Description: "xAI Grok Build CLI (grok)", Installed: LookCLI("grok") != "", CLIPath: LookCLI("grok"),
			InstallHint: provider.InstallHint("grok"),
			Methods: []LoginMethod{
				{ID: "build", Name: "Sign in with Grok Build", Description: "Runs grok login --device-auth and picks \"Sign in with Grok Build\"; open the link and approve.", Default: true},
				{ID: "grok", Name: "Sign in with Grok", Description: "Same, but picks \"Sign in with Grok\" (a grok.com account)."},
			},
			Models:  cachedGrokModels(),
			Efforts: []ModelInfo{{"", "Default"}, {"low", "Low"}, {"medium", "Medium"}, {"high", "High"}}},
		{ID: "fake", Name: "Demo provider", Description: "Scripted fake agent for demos and tests", Dev: true, Installed: true,
			Methods: []LoginMethod{{ID: "none", Name: "No login", Default: true}}, Models: []ModelInfo{{"", "Default"}}},
	}
}

// LoginAction is what the client must do next.
type LoginAction struct {
	Type   string `json:"type"`
	URL    string `json:"url,omitempty"`
	Paste  bool   `json:"paste,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	Code   string `json:"code,omitempty"`
	Hint   string `json:"hint,omitempty"`
}

// Login is one wizard run.
type Login struct {
	ID        string       `json:"id"`
	Provider  string       `json:"provider"`
	Method    string       `json:"method"`
	Label     string       `json:"label"`
	AccountID string       `json:"account_id"`
	State     string       `json:"state"`
	Step      string       `json:"step"`
	Action    *LoginAction `json:"action"`
	Message   string       `json:"message"`
	Error     string       `json:"error"`
	WS        string       `json:"ws"`

	mu      sync.Mutex
	m       *Manager
	pty     *PTY
	ptyID   string
	created bool // account created by this login
	out     strings.Builder
	cancel  context.CancelFunc
	tmp     string
}

func (l *Login) view() *Login {
	l.mu.Lock()
	defer l.mu.Unlock()
	return &Login{ID: l.ID, Provider: l.Provider, Method: l.Method, Label: l.Label, AccountID: l.AccountID, State: l.State, Step: l.Step,
		Action: l.Action, Message: l.Message, Error: l.Error, WS: l.WS}
}

func (l *Login) set(f func()) {
	l.mu.Lock()
	if l.State == "done" || l.State == "failed" || l.State == "cancelled" {
		l.mu.Unlock()
		return
	}
	f()
	l.mu.Unlock()
	l.m.Bus.Publish("login.updated", "", "", l.view())
}

func (l *Login) finished() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.State == "done" || l.State == "failed" || l.State == "cancelled"
}

// StartLogin begins a login wizard run. accountID re-logs-in an existing account.
func (m *Manager) StartLogin(ctx context.Context, provider, label, method, accountID string) (*Login, error) {
	var info *ProviderInfo
	for _, p := range m.Providers() {
		if p.ID == provider {
			p := p
			info = &p
		}
	}
	kind := ""
	if accountID != "" {
		acc, err := m.DB.GetAccount(ctx, accountID)
		if err != nil {
			return nil, err
		}
		provider = acc.Provider
		label = acc.Label
		kind = acc.CredentialKind
		info = nil
		for _, p := range m.Providers() {
			if p.ID == provider {
				p := p
				info = &p
			}
		}
	}
	if info == nil {
		return nil, badf("unknown provider %q", provider)
	}
	if method == "" && accountID != "" && provider == "claude" && kind != "token" {
		method = "login" // signing in again keeps a browser-login account on its browser login
	}
	if method == "" {
		for _, mt := range info.Methods {
			if mt.Default {
				method = mt.ID
			}
		}
	}
	if label == "" {
		label = info.Name
	}
	l := &Login{ID: store.NewID(), Provider: provider, Method: method, Label: label, AccountID: accountID, State: "starting", Step: "Starting…", m: m}
	if !info.Installed {
		l.State = "failed"
		l.Error = info.Name + " CLI is not installed on this node"
		l.Action = &LoginAction{Type: "install", Hint: info.InstallHint}
		m.registerLogin(l)
		return l.view(), nil
	}
	if accountID == "" {
		acc, err := m.NewAccount(ctx, store.Account{Provider: provider, Label: label}, "")
		if err != nil {
			return nil, err
		}
		l.AccountID, l.created = acc.ID, true
	}
	m.registerLogin(l)
	lctx, cancel := context.WithTimeout(m.ctx, 15*time.Minute)
	l.cancel = cancel
	go func() {
		defer cancel()
		var err error
		switch {
		case provider == "fake":
			err = nil
		case provider == "claude" && method == "token":
			err = m.loginClaudeToken(lctx, l)
		case provider == "claude":
			err = m.loginClaude(lctx, l)
		case provider == "copilot" && method == "copilot":
			err = m.loginCopilot(lctx, l)
		case provider == "copilot":
			err = m.loginGH(lctx, l)
		case provider == "agy":
			err = m.loginAgy(lctx, l)
		case provider == "grok":
			err = m.loginGrok(lctx, l)
		default:
			err = fmt.Errorf("unsupported login method %s/%s", provider, method)
		}
		if err != nil {
			m.failLogin(l, err)
			return
		}
		m.finishLogin(l)
	}()
	return l.view(), nil
}

func (m *Manager) registerLogin(l *Login) {
	m.mu.Lock()
	if m.logins == nil {
		m.logins = map[string]*Login{}
	}
	m.logins[l.ID] = l
	m.mu.Unlock()
	m.Bus.Publish("login.updated", "", "", l.view())
}

// GetLogin returns the current state of a login run.
func (m *Manager) GetLogin(id string) (*Login, error) {
	m.mu.Lock()
	l := m.logins[id]
	m.mu.Unlock()
	if l == nil {
		return nil, fmt.Errorf("%w: login %s", store.ErrNotFound, id)
	}
	return l.view(), nil
}

// InputLogin sends text (a pasted code) to the login CLI.
func (m *Manager) InputLogin(id, text string) error {
	m.mu.Lock()
	l := m.logins[id]
	m.mu.Unlock()
	if l == nil {
		return fmt.Errorf("%w: login %s", store.ErrNotFound, id)
	}
	l.mu.Lock()
	p := l.pty
	l.mu.Unlock()
	if p == nil {
		return badf("login is not waiting for input")
	}
	_, err := p.Write([]byte(strings.TrimSpace(text) + "\r"))
	if err == nil {
		l.set(func() { l.State, l.Step, l.Action = "verifying", "Checking the code…", nil })
	}
	return err
}

// CancelLogin aborts a run and removes the account if the run created it.
func (m *Manager) CancelLogin(ctx context.Context, id string) error {
	m.mu.Lock()
	l := m.logins[id]
	m.mu.Unlock()
	if l == nil {
		return nil
	}
	if l.finished() {
		return nil
	}
	l.set(func() { l.State, l.Action, l.Step = "cancelled", nil, "Cancelled" })
	m.cleanupLogin(ctx, l, true)
	return nil
}

func (m *Manager) failLogin(l *Login, err error) {
	if l.finished() {
		return
	}
	l.set(func() { l.State, l.Error, l.Action, l.Step = "failed", err.Error(), nil, "Failed" })
	m.cleanupLogin(context.Background(), l, true)
}

func (m *Manager) finishLogin(l *Login) {
	if l.finished() {
		return
	}
	if home, err := m.AccountHome(m.ctx, l.AccountID); err == nil {
		_ = m.DB.SetAccountNode(m.ctx, l.AccountID, m.NodeID, home, "ready")
	}
	if l.Provider == "claude" && l.Method == "login" {
		_ = m.SetMeterNode(m.ctx, l.AccountID) // the browser login reads the usage meter for every node
	}
	m.Bus.Publish("account.updated", "", "", events.AccountUpdated{AccountID: l.AccountID})
	l.set(func() { l.State, l.Action, l.Step, l.Message = "done", nil, "Signed in", "Signed in as "+l.Label })
	m.cleanupLogin(m.ctx, l, false)
	go m.refreshAfterLogin(l.AccountID)
}

func (m *Manager) cleanupLogin(ctx context.Context, l *Login, failed bool) {
	l.mu.Lock()
	p, tmp, created, cancel := l.pty, l.tmp, l.created, l.cancel
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if p != nil {
		p.Kill()
	}
	if tmp != "" {
		os.RemoveAll(tmp)
	}
	if failed && created {
		home, _ := m.AccountHome(ctx, l.AccountID)
		if err := m.DB.DeleteAccount(ctx, l.AccountID); err == nil {
			if home != "" {
				_ = removeOwned(m.Cfg.AccountsRoot(), filepath.Dir(home)) // accounts/<name>, never the root itself
			}
			m.Bus.Publish("account.updated", "", "", events.AccountUpdated{AccountID: l.AccountID})
		}
	}
}

// runLoginPTY starts a CLI login in a very wide PTY (so URLs never wrap) and feeds its output to onText.
func (m *Manager) runLoginPTY(ctx context.Context, l *Login, env []string, onText func(all string), name string, args ...string) (<-chan int, error) {
	bin := LookCLI(name)
	if bin == "" {
		return nil, fmt.Errorf("%s is not installed", name)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = os.TempDir()
	cmd.Env = append(env, "TERM=xterm-256color", "BROWSER=true", "NO_COLOR=1")
	exit := make(chan int, 1)
	p, err := StartPTYSize(cmd, 40, 2000, func(b []byte) {
		l.mu.Lock()
		l.out.Write(b)
		all := l.out.String()
		l.mu.Unlock()
		onText(all)
	}, func(code int, killed bool) {
		if killed {
			code = -1
		}
		exit <- code
	})
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.pty = p
	id := store.NewID()
	l.ptyID, l.WS = id, "/ws/pty/"+id
	l.mu.Unlock()
	m.mu.Lock()
	m.ptys[id] = p
	m.mu.Unlock()
	return exit, nil
}

func (m *Manager) loginClaude(ctx context.Context, l *Login) error {
	env, err := m.AccountEnv(ctx, l.AccountID, false)
	if err != nil {
		return err
	}
	exit, err := m.runLoginPTY(ctx, l, env, func(all string) {
		if u := ExtractURL(all, claudeAuthURL); u != "" {
			l.mu.Lock()
			cur := l.Action
			l.mu.Unlock()
			if cur == nil || cur.URL != u {
				l.set(func() {
					l.State, l.Step = "action", "Sign in with your browser"
					l.Action = &LoginAction{Type: "open_url", URL: u, Paste: true, Prompt: "If the browser shows a code, paste it here"}
				})
			}
		}
	}, "claude", "auth", "login")
	if err != nil {
		return err
	}
	bin := LookCLI("claude")
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("login timed out")
		case code := <-exit:
			if code == 0 || claudeLoggedIn(ctx, bin, env) {
				return nil
			}
			return fmt.Errorf("claude login exited with code %d", code)
		case <-tick.C:
			if claudeLoggedIn(ctx, bin, env) {
				l.set(func() { l.State, l.Step, l.Action = "verifying", "Finishing sign-in…", nil })
				return nil
			}
		}
	}
}

func claudeLoggedIn(ctx context.Context, bin string, env []string) bool {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, bin, "auth", "status")
	cmd.Env = env
	return cmd.Run() == nil
}

func (m *Manager) loginClaudeToken(ctx context.Context, l *Login) error {
	env, err := m.AccountEnv(ctx, l.AccountID, false)
	if err != nil {
		return err
	}
	exit, err := m.runLoginPTY(ctx, l, env, func(all string) {
		if u := ExtractURL(all, claudeAuthURL); u != "" && ExtractClaudeToken(all) == "" {
			l.mu.Lock()
			cur := l.Action
			l.mu.Unlock()
			if cur == nil || cur.URL != u {
				l.set(func() {
					l.State, l.Step = "action", "Approve access in your browser"
					l.Action = &LoginAction{Type: "open_url", URL: u, Paste: true, Prompt: "If the browser shows a code, paste it here"}
				})
			}
		}
	}, "claude", "setup-token")
	if err != nil {
		return err
	}
	deadline := time.After(15 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("login timed out")
		case <-deadline:
			return fmt.Errorf("login timed out")
		case code := <-exit:
			l.mu.Lock()
			all := l.out.String()
			l.mu.Unlock()
			tok := ExtractClaudeToken(all)
			if tok == "" {
				return fmt.Errorf("claude setup-token finished (code %d) without printing a token", code)
			}
			if err := m.storeToken(ctx, l, "CLAUDE_CODE_OAUTH_TOKEN", tok); err != nil {
				return err
			}
			// a browser-login account that gets a token keeps its browser login here as the usage meter
			if acc, err := m.DB.GetAccount(ctx, l.AccountID); err == nil && acc.MeterNodeID == "" {
				if b, _ := claudeBrowserToken(env); b != "" {
					return m.SetMeterNode(ctx, l.AccountID)
				}
			}
			return nil
		}
	}
}

func (m *Manager) storeToken(ctx context.Context, l *Login, envName, tok string) error {
	ct, err := m.seal([]byte(tok))
	if err != nil {
		return err
	}
	if err := m.DB.PutSecret(ctx, l.AccountID, m.NodeID, envName, ct); err != nil {
		return err
	}
	_, err = m.DB.Exec(`UPDATE provider_account SET credential_kind='token' WHERE id=?`, l.AccountID)
	return err
}

// loginGH runs the GitHub device flow with an isolated gh config and seals the resulting token for Copilot.
func (m *Manager) loginGH(ctx context.Context, l *Login) error {
	tmp, err := os.MkdirTemp("", "meowstro-gh-")
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.tmp = tmp
	l.mu.Unlock()
	env := []string{"PATH=" + CLIPath(), "HOME=" + tmp, "GH_CONFIG_DIR=" + tmp, "GH_PROMPT_DISABLED=1"}
	exit, err := m.runLoginPTY(ctx, l, env, func(all string) {
		code := ExtractDeviceCode(all)
		u := ExtractURL(all, func(u string) bool { return strings.Contains(u, "github.com") })
		if code != "" && u != "" {
			l.mu.Lock()
			cur := l.Action
			l.mu.Unlock()
			if cur == nil || cur.Code != code {
				l.set(func() {
					l.State, l.Step = "action", "Enter the code on GitHub"
					l.Action = &LoginAction{Type: "device_code", URL: u, Code: code}
				})
			}
		}
	}, "gh", "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web", "--insecure-storage", "--skip-ssh-key")
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return fmt.Errorf("login timed out")
	case code := <-exit:
		if code != 0 {
			return fmt.Errorf("GitHub login failed (exit code %d)", code)
		}
	}
	l.set(func() { l.State, l.Step, l.Action = "verifying", "Fetching token…", nil })
	cmd := exec.CommandContext(ctx, LookCLI("gh"), "auth", "token", "--hostname", "github.com")
	cmd.Env = env
	out, err := cmd.Output()
	tok := strings.TrimSpace(string(out))
	if err != nil || tok == "" {
		return fmt.Errorf("could not read GitHub token")
	}
	if login := githubLogin(ctx, tok); login != "" && !strings.Contains(l.Label, login) && l.created {
		l.mu.Lock()
		l.Label = l.Label + " · " + login
		l.mu.Unlock()
		_, _ = m.DB.Exec(`UPDATE provider_account SET label=? WHERE id=?`, l.Label, l.AccountID)
	}
	return m.storeToken(ctx, l, "COPILOT_GITHUB_TOKEN", tok)
}

func githubLogin(ctx context.Context, tok string) string {
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(c, "GET", "https://api.github.com/user", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var u struct{ Login string }
	_ = json.NewDecoder(resp.Body).Decode(&u)
	return u.Login
}

// loginCopilot uses the Copilot CLI's own device-code login with an isolated COPILOT_HOME (per-account, stored on disk).
func (m *Manager) loginCopilot(ctx context.Context, l *Login) error {
	env, err := m.AccountEnv(ctx, l.AccountID, false)
	if err != nil {
		return err
	}
	exit, err := m.runLoginPTY(ctx, l, env, func(all string) {
		code := ExtractDeviceCode(all)
		u := ExtractURL(all, func(u string) bool { return strings.Contains(u, "github.com") })
		if code != "" && u != "" {
			l.mu.Lock()
			cur := l.Action
			l.mu.Unlock()
			if cur == nil || cur.Code != code {
				l.set(func() {
					l.State, l.Step = "action", "Enter the code on GitHub"
					l.Action = &LoginAction{Type: "device_code", URL: u, Code: code}
				})
			}
		}
	}, "copilot", "login", "--device-code")
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return fmt.Errorf("login timed out")
	case code := <-exit:
		if code != 0 {
			return fmt.Errorf("copilot login failed (exit code %d)", code)
		}
	}
	return nil
}

// loginAgy runs `agy login --no-browser` in the account home (HOME is the account home, see AccountEnv) and
// finishes once `agy login --status` exits 0. UNVERIFIED against a real binary: the URL is taken from the first
// https link in the output.
func (m *Manager) loginAgy(ctx context.Context, l *Login) error {
	env, err := m.AccountEnv(ctx, l.AccountID, false)
	if err != nil {
		return err
	}
	exit, err := m.runLoginPTY(ctx, l, env, func(all string) {
		if u := ExtractURL(all, func(string) bool { return true }); u != "" {
			l.mu.Lock()
			cur := l.Action
			l.mu.Unlock()
			if cur == nil || cur.URL != u {
				l.set(func() {
					l.State, l.Step = "action", "Sign in with Google"
					l.Action = &LoginAction{Type: "open_url", URL: u, Paste: true, Prompt: "Paste the code Google shows after you approve"}
				})
			}
		}
	}, "agy", "login", "--no-browser")
	if err != nil {
		return err
	}
	bin := LookCLI("agy")
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("login timed out")
		case code := <-exit:
			if code == 0 || agyLoggedIn(ctx, bin, env) {
				return nil
			}
			return fmt.Errorf("agy login exited with code %d", code)
		case <-tick.C:
			if agyLoggedIn(ctx, bin, env) {
				l.set(func() { l.State, l.Step, l.Action = "verifying", "Finishing sign-in…", nil })
				return nil
			}
		}
	}
}

func agyLoggedIn(ctx context.Context, bin string, env []string) bool {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, bin, "login", "--status")
	cmd.Env = env
	return cmd.Run() == nil
}

// loginGrok runs `grok login --device-auth` in the account home (GROK_HOME, see AccountEnv). On a PTY (grok 2.0.31,
// observed signed out) it first shows a menu, "Choose a sign-in method: Sign in with Grok Build / Sign in with Grok",
// then prints "Open this URL in a browser to sign in" and polls until the browser sign-in is done: there is no code to
// paste. The menu choice is sent by this wizard (Enter, or Down+Enter for the second entry); the end of the sign-in
// is `grok whoami --format json` saying isAuthenticated. The final approval in a browser was NOT run (no account).
func (m *Manager) loginGrok(ctx context.Context, l *Login) error {
	env, err := m.AccountEnv(ctx, l.AccountID, false)
	if err != nil {
		return err
	}
	choice := "\r"
	if l.Method == "grok" {
		choice = "\x1b[B\r"
	}
	var picked bool
	exit, err := m.runLoginPTY(ctx, l, env, func(all string) {
		l.mu.Lock()
		p := l.pty
		l.mu.Unlock()
		if !picked && p != nil && strings.Contains(StripANSI(all), "Choose a sign-in method") {
			picked = true
			p.Write([]byte(choice))
		}
		if u := ExtractURL(all, func(u string) bool { return strings.Contains(u, "/login") || strings.Contains(u, "auth") }); u != "" {
			l.mu.Lock()
			cur := l.Action
			l.mu.Unlock()
			if cur == nil || cur.URL != u {
				l.set(func() {
					l.State, l.Step = "action", "Sign in with your browser"
					l.Action = &LoginAction{Type: "open_url", URL: u, Hint: "Approve the sign-in in the browser; this finishes by itself."}
				})
			}
		}
	}, "grok", "login", "--device-auth")
	if err != nil {
		return err
	}
	bin := LookCLI("grok")
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("login timed out")
		case code := <-exit:
			if code == 0 || grokLoggedIn(ctx, bin, env) {
				return nil
			}
			return fmt.Errorf("grok login exited with code %d", code)
		case <-tick.C:
			if grokLoggedIn(ctx, bin, env) {
				l.set(func() { l.State, l.Step, l.Action = "verifying", "Finishing sign-in…", nil })
				return nil
			}
		}
	}
}

// grokLoggedIn is `grok whoami --format json`: exit 0 either way, "isAuthenticated" says which (verified signed out).
func grokLoggedIn(ctx context.Context, bin string, env []string) bool {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, bin, "whoami", "--format", "json")
	cmd.Dir = os.TempDir()
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return grokAuthenticated(out)
}

func grokAuthenticated(out []byte) bool {
	var w struct {
		IsAuthenticated bool `json:"isAuthenticated"`
	}
	return json.Unmarshal(out, &w) == nil && w.IsAuthenticated
}
