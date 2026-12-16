package core

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

var ownedIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// DeleteProject removes a project completely: the cats working in it are stopped and archived, cats that only have
// it in their access set lose it, every row it owns is deleted, and its folders on this node are removed.
// Upstream remotes are never touched.
func (m *Manager) DeleteProject(ctx context.Context, id string) error {
	if !ownedIDRe.MatchString(id) {
		return store.ErrNotFound
	}
	p, err := m.DB.GetProject(ctx, id)
	if err != nil {
		return err
	}
	working, access, err := m.DB.ProjectCats(ctx, id)
	if err != nil {
		return err
	}
	worktrees, err := m.DB.ProjectWorktrees(ctx, id)
	if err != nil {
		return err
	}
	for _, cid := range working {
		m.stopAllTasks(ctx, cid)
		if err := m.ArchiveAgent(ctx, cid); err != nil {
			return err
		}
	}
	if err := m.DB.DeleteProject(ctx, id); err != nil {
		return err
	}
	for _, cid := range access {
		if a, err := m.DB.GetAgent(ctx, cid); err == nil {
			m.Bus.Publish("agent.updated", cid, a.ProjectID, a)
		}
	}
	m.removeProjectFolders(ctx, p, working, worktrees)
	m.Bus.Publish("project.deleted", "", id, map[string]string{"id": id})
	return nil
}

func (m *Manager) stopAllTasks(ctx context.Context, agentID string) {
	ts, _ := m.DB.ListTasks(ctx, agentID)
	for _, t := range ts {
		if t.State == "running" {
			_ = m.StopTask(t.ID)
		}
	}
}

// removeProjectFolders deletes the worktrees and branches, the replica and the folders a project owns on this node.
// Failures are logged: the project rows are already gone, so a leftover folder can be removed by hand.
func (m *Manager) removeProjectFolders(ctx context.Context, p store.Project, working []string, worktrees []store.Worktree) {
	data := m.Cfg.DataDir
	repos := filepath.Join(data, "repos")
	work := filepath.Join(data, "work")
	scratch := filepath.Join(data, "scratch")
	repo := filepath.Join(repos, p.ID+".git")
	repoPaths := []string{repo}
	for _, r := range p.Replicas {
		if r.NodeID == m.NodeID && r.RepoPath != "" && r.RepoPath != repo {
			repoPaths = append(repoPaths, r.RepoPath)
		}
	}
	for _, w := range worktrees {
		for _, rp := range repoPaths {
			if _, err := os.Stat(rp); err != nil {
				continue
			}
			if err := gitx.RemoveWorktree(ctx, rp, w.Path); err != nil {
				slog.Warn("project delete: worktree remove", "project", p.ID, "path", w.Path, "err", err)
			}
			if w.Branch != "" {
				gitx.Run(ctx, rp, "branch", "-D", w.Branch)
			}
		}
		if err := removeOwned(work, w.Path); err != nil {
			slog.Warn("project delete: worktree dir", "project", p.ID, "err", err)
		}
	}
	for _, cid := range working {
		if ownedIDRe.MatchString(cid) {
			if err := removeOwned(scratch, filepath.Join(scratch, cid)); err != nil {
				slog.Warn("project delete: scratch dir", "agent", cid, "err", err)
			}
		}
	}
	targets := []struct{ root, path string }{
		{work, filepath.Join(work, p.ID)},
		{scratch, filepath.Join(scratch, "terminal-"+p.ID)},
	}
	for _, rp := range repoPaths {
		targets = append(targets, struct{ root, path string }{repos, rp})
	}
	for _, dir := range targets {
		if err := removeOwned(dir.root, dir.path); err != nil {
			slog.Warn("project delete: folder", "project", p.ID, "err", err)
		}
	}
}

// removeOwned deletes dir, but only when it lies strictly inside root. Empty, relative, root-equal and escaping
// paths are refused.
func removeOwned(root, dir string) error {
	if root == "" || dir == "" || !filepath.IsAbs(root) {
		return badf("refusing to remove %q: no owned root", dir)
	}
	root, dir = filepath.Clean(root), filepath.Clean(dir)
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return badf("refusing to remove %s: not inside %s", dir, root)
	}
	return os.RemoveAll(dir)
}
