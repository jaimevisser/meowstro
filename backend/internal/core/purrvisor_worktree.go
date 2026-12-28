package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// primaryProject is a Purrvisor's primary project: the first of its project_ids ("" for kittens and for
// Purrvisors that have no project).
func primaryProject(a store.Agent) string {
	if a.Kind == "purrvisor" && len(a.ProjectIDs) > 0 {
		return a.ProjectIDs[0]
	}
	return ""
}

// ProjectOf is the project a cat's node-side git work (push, sync, PR) belongs to: its own project, or for a
// Purrvisor (project_id "") its primary project, else the project of its worktree. "" when there is none.
func (m *Manager) ProjectOf(ctx context.Context, a store.Agent) string {
	if a.ProjectID != "" {
		return a.ProjectID
	}
	if p := primaryProject(a); p != "" {
		return p
	}
	if wt, err := m.DB.AgentWorktree(ctx, a.ID); err == nil {
		return wt.ProjectID
	}
	return ""
}

// ensurePrimaryWorktree makes sure a Purrvisor with a primary project has an active worktree on it and returns the
// refreshed agent. When the primary changed (or the cat moves out of its scratch folder) the old worktree stays on
// disk, marked abandoned, an earlier worktree of the same cat and project is reused, and the provider's per-cwd
// folder moves to the new cwd. Best effort for existing cats: on error the agent is returned unchanged and keeps its
// current cwd.
func (m *Manager) ensurePrimaryWorktree(ctx context.Context, a store.Agent) (store.Agent, error) {
	prim := primaryProject(a)
	if prim == "" {
		return a, nil
	}
	cur, err := m.DB.AgentWorktree(ctx, a.ID)
	if err == nil && cur.ProjectID == prim {
		if _, serr := os.Stat(cur.Path); serr == nil {
			return a, nil
		}
	}
	oldCwd := m.agentCwdPath(a)
	if err == nil {
		_ = m.DB.SetWorktreeState(ctx, cur.ID, "abandoned") // directory and branch stay on disk
	}
	prev, perr := m.DB.AgentProjectWorktree(ctx, a.ID, prim)
	reuse := false
	if perr == nil {
		if _, serr := os.Stat(prev.Path); serr == nil {
			reuse = m.DB.SetWorktreeState(ctx, prev.ID, "active") == nil
		}
	}
	if !reuse {
		pa := a
		pa.ProjectID = prim // makeWorktree works on agent.project_id; a Purrvisor's own stays empty
		if err := m.makeWorktree(ctx, pa, SpawnSpec{Branch: "purrvisor/" + strings.ToLower(Slug(a.Name, 20)) + "-" + a.ID[len(a.ID)-6:]}); err != nil {
			if cur.ID != "" { // keep working where it was
				_ = m.DB.SetWorktreeState(ctx, cur.ID, "active")
			}
			return a, err
		}
	}
	na, gerr := m.DB.GetAgent(ctx, a.ID)
	if gerr != nil {
		return a, gerr
	}
	if newCwd := m.agentCwdPath(na); newCwd != oldCwd {
		m.moveProviderDir(ctx, na, oldCwd, newCwd)
	}
	m.mu.Lock()
	delete(m.changes, a.ID)
	m.mu.Unlock()
	m.Bus.Publish("agent.updated", na.ID, na.ProjectID, na)
	return na, nil
}

// moveProviderDir moves the provider's per-cwd folder (Claude: sessions and memory) from the old cwd to the new
// one, so the cat keeps its memory and can resume its session. Nothing is overwritten and nothing with content is
// deleted: files already present at the destination win and the source copy stays.
func (m *Manager) moveProviderDir(ctx context.Context, a store.Agent, oldCwd, newCwd string) {
	acc, err := m.DB.GetAccount(ctx, a.AccountID)
	if err != nil {
		return
	}
	home, err := m.AccountHome(ctx, a.AccountID)
	if err != nil {
		return
	}
	// Memory is keyed by the git root, sessions by the cwd. A scratch folder (no git repo) keys memory on itself, so its
	// memory is merged into the project's shared folder; a worktree of another project keeps its own project's memory.
	if gitCommonRoot(oldCwd) == oldCwd {
		if src, dst := providerMemoryDir(acc.Protocol, home, oldCwd), providerMemoryDir(acc.Protocol, home, newCwd); src != "" && src != dst {
			if err := mergeMoveDir(src, dst); err != nil {
				slog.Warn("move provider memory", "agent", a.ID, "from", src, "to", dst, "err", err)
			}
		}
	}
	// sessions follow the cwd
	if src, dst := providerSessionDir(acc.Protocol, home, oldCwd), providerSessionDir(acc.Protocol, home, newCwd); src != "" && src != dst {
		if err := mergeMoveDir(src, dst); err != nil {
			slog.Warn("move provider sessions", "agent", a.ID, "from", src, "to", dst, "err", err)
		}
	}
}

// mergeMoveDir moves every file of src into dst (mv -n semantics: an existing destination file is kept and the
// source file stays), then removes the source directories that ended up empty. A missing src is not an error.
func mergeMoveDir(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil || !fi.IsDir() {
		return nil
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	var first error
	for _, e := range ents {
		s, d := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := mergeMoveDir(s, d); err != nil && first == nil {
				first = err
			}
			continue
		}
		if _, err := os.Lstat(d); err == nil {
			continue // exists: never overwrite
		}
		if err := os.Rename(s, d); err != nil {
			if err := copyFileNoClobber(s, d); err != nil {
				if first == nil {
					first = err
				}
				continue
			}
			os.Remove(s)
		}
	}
	os.Remove(src) // only succeeds when empty
	return first
}

func copyFileNoClobber(s, d string) error {
	in, err := os.Open(s)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(d, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(d)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(d)
		return fmt.Errorf("copy %s: %w", s, err)
	}
	return nil
}

// purrvisorProjectContext is the startup line naming the Purrvisor's primary project, worktree and merge right.
func (m *Manager) purrvisorProjectContext(ctx context.Context, a store.Agent) string {
	prim := primaryProject(a)
	if prim == "" || a.WorktreePath == "" {
		return ""
	}
	name, repo := prim, ""
	if p, err := m.DB.GetProject(ctx, prim); err == nil {
		name = p.Name
		for _, r := range p.Replicas {
			if r.NodeID == m.NodeID {
				repo = r.RepoPath
			}
		}
	}
	merge := "merging your own branch asks the user for approval"
	if agentSettingBool(a, "can_merge") {
		merge = "you can merge (can_merge)"
	}
	s := fmt.Sprintf("Primary project: %s (id %s", name, prim)
	if repo != "" {
		s += ", repo " + repo
	}
	return s + fmt.Sprintf("). Your worktree and cwd: %s (branch %s): small edits and commits go there; %s. It is never merged or deleted for you.", a.WorktreePath, a.Branch, merge)
}

func agentSettingBool(a store.Agent, key string) bool {
	var s map[string]any
	if json.Unmarshal(a.Settings, &s) != nil {
		return false
	}
	b, _ := s[key].(bool)
	return b
}
