package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core/deploy"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Node-local settings of the restart coordinator (no API route yet, like the janitor settings).
const (
	// DeployProjectKey names the project deployed by request_deploy (id or name). Absent: the project named
	// "meowstro" that has a repo on this node.
	DeployProjectKey = "deploy.project"
	// DeployWorktreeKey is the checkout the installer runs in. Absent: <data>/scratch/install-main, the detached
	// checkout the manual routine used (created from the project's repo when missing).
	DeployWorktreeKey = "deploy.worktree"
)

// newDeploy wires the restart coordinator (internal/core/deploy).
func (m *Manager) newDeploy() *deploy.Service {
	return deploy.New(deploy.Deps{
		DB: m.DB, Clock: m.clk, Hooks: m.Cfg.DeployHooks,
		Version: func() string { return m.Cfg.Version },
		DataDir: m.Cfg.DataDir,
		LogDir:  filepath.Join(m.Cfg.StateRoot(), "logs"),
		Target:  m.deployTarget,
		Git:     gitx.Run,
		Idle:    m.deployIdle,
		InstallEnv: func() []string {
			return installerEnv(os.Getenv, CLIPath(), filepath.Join(m.Cfg.DataDir, "hooks-bin"), m.Cfg.StateDir, m.Cfg.MCPBase)
		},
		CatName: func(ctx context.Context, id string) string {
			if a, err := m.DB.GetAgent(ctx, id); err == nil {
				return a.Name
			}
			return id
		},
		Ask: func(ctx context.Context, agentID, title, body string, options []string) (string, error) {
			f, err := m.PostFeed(ctx, FeedSpec{AgentID: agentID, Kind: "question", Title: title, Body: body, Options: options, KeepStatus: true})
			return f.ID, err
		},
		Alarm: func(ctx context.Context, agentID, title, body string) {
			_, _ = m.PostFeed(ctx, FeedSpec{AgentID: agentID, Kind: "question", Title: title, Body: body, Options: []string{"Seen"}, KeepStatus: true})
		},
		Purr: func(ctx context.Context, agentID, title, body string) {
			_, _ = m.PostFeed(ctx, FeedSpec{AgentID: agentID, Kind: "purr", Title: title, Body: body})
		},
		Poke: m.Poke,
		Note: func(ctx context.Context, agentID, text string) {
			if a, err := m.DB.GetAgent(ctx, agentID); err == nil && a.NodeID == m.NodeID {
				m.SystemNote(ctx, a, text)
			}
		},
	})
}

// deployTarget resolves the deploy settings to the project's repo on this node, its default branch and the checkout.
func (m *Manager) deployTarget(ctx context.Context) (deploy.Target, error) {
	want, _ := m.DB.GetSetting(ctx, DeployProjectKey)
	want = strings.TrimSpace(want)
	ps, err := m.DB.ListProjects(ctx)
	if err != nil {
		return deploy.Target{}, err
	}
	var p store.Project
	found := false
	for _, x := range ps {
		if (want != "" && (x.ID == want || strings.EqualFold(x.Name, want))) || (want == "" && strings.EqualFold(x.Name, "meowstro")) {
			p, found = x, true
			break
		}
	}
	if !found {
		if want == "" {
			return deploy.Target{}, fmt.Errorf("no project named meowstro; set the node setting %s", DeployProjectKey)
		}
		return deploy.Target{}, fmt.Errorf("deploy project %q not found (setting %s)", want, DeployProjectKey)
	}
	t := deploy.Target{Project: p.Name, Branch: p.DefaultBranch}
	for _, r := range p.Replicas {
		if r.NodeID == m.NodeID && r.RepoPath != "" {
			t.Repo = r.RepoPath
		}
	}
	if t.Repo == "" {
		return t, fmt.Errorf("project %s has no repo on this node", p.Name)
	}
	wt, _ := m.DB.GetSetting(ctx, DeployWorktreeKey)
	if wt = strings.TrimSpace(wt); wt == "" {
		wt = filepath.Join(m.Cfg.DataDir, "scratch", "install-main")
	}
	if !filepath.IsAbs(wt) {
		return t, fmt.Errorf("setting %s must be an absolute path, got %q", DeployWorktreeKey, wt)
	}
	t.Worktree = filepath.Clean(wt)
	return t, nil
}

// deployIdle: no cat is mid-turn (turn running, prompts queued, or a task exit about to queue a wake: loopBusy) and
// the heavy queue has nothing running or queued. Cats that only wait (for an answer, or on the deploy itself: the
// deploy Hairball leaves their status alone, and its notes before the install do not start a turn) do not count.
func (m *Manager) deployIdle(ctx context.Context) (bool, string) {
	m.mu.Lock()
	ids := make([]string, 0, len(m.runners))
	for id := range m.runners {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var busy []string
	for _, id := range ids {
		if m.loopBusy(id) {
			name := id
			if a, err := m.DB.GetAgent(ctx, id); err == nil {
				name = a.Name
			}
			busy = append(busy, name)
		}
	}
	sort.Strings(busy)
	var why []string
	if len(busy) > 0 {
		why = append(why, "mid-turn: "+strings.Join(busy, ", "))
	}
	if _, run, queued := m.hq.positions(); run+queued > 0 {
		why = append(why, fmt.Sprintf("heavy queue: %d running, %d queued", run, queued))
	}
	return len(why) == 0, strings.Join(why, "; ")
}

// installerEnv is the installer's entire environment: HOME, USER, LOGNAME, LANG, the CLI PATH without the cats'
// hooks-bin wrapper dir, and where the running node's token and API are (the script shuts the node down through it).
// Nothing of a cat's env (XDG_CONFIG_HOME, CLAUDE_*, MEOWSTRO_CAT_TOKEN) gets in.
func installerEnv(getenv func(string) string, path, hooksBin, stateDir, nodeURL string) []string {
	var dirs []string
	for _, d := range filepath.SplitList(path) {
		if d == "" || filepath.Clean(d) == filepath.Clean(hooksBin) || filepath.Base(d) == "hooks-bin" {
			continue
		}
		dirs = append(dirs, d)
	}
	lang := getenv("LANG")
	if lang == "" {
		lang = "en_US.UTF-8"
	}
	user := getenv("USER")
	logname := getenv("LOGNAME")
	if logname == "" {
		logname = user
	}
	env := []string{"HOME=" + getenv("HOME"), "USER=" + user, "LOGNAME=" + logname, "LANG=" + lang,
		"PATH=" + strings.Join(dirs, string(filepath.ListSeparator))}
	if stateDir != "" {
		env = append(env, "MEOWSTRO_STATE="+stateDir)
	}
	if strings.HasPrefix(nodeURL, "http://") || strings.HasPrefix(nodeURL, "https://") {
		env = append(env, "MEOWSTRO_URL="+nodeURL)
	}
	return env
}
