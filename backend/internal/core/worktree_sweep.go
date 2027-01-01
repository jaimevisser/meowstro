package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The worktree sweeper frees disk: it removes the worktree of a retired (archived) kitten whose work is in the
// project's default branch, and reports every other worktree under <data>/work with the reason it stays. It runs
// WorktreeSweepStartDelay after start and then every WorktreeSweepEvery; GET /storage/worktrees is a dry run.
//
// A worktree is removed only when ALL of these hold (checked in this order; the first that fails is the reason):
//
//   - its path is inside <data>/work (symlinks resolved)                         else outside_work
//   - its agent row exists                                                       else no_agent
//   - the agent is not a Purrvisor                                               else purrvisor
//   - the agent is archived (ended_at set)                                       else active_cat
//   - the directory exists (a gone one is pruned and its row marked removed)     else missing
//   - the agent has no running or queued task                                    else busy
//   - `git status --porcelain --untracked-files=all` is empty                    else dirty
//   - every ignored path is a build cache (frontend/build, .dart_tool, ...)      else ignored
//   - the checked-out HEAD and the branch are ancestors of the default branch    else unmerged
//   - the agent's last activity is older than the grace period                   else grace
//
// Removal is `git worktree remove` without --force (git refuses a dirty or locked worktree once more, and deletes
// the ignored build caches with the folder), then
// `git worktree prune`; the branch stays (cheap, and a merged branch is history). Nothing outside <data>/work is ever
// deleted, and directories under <data>/work/<project>/ without a worktree row are reported as orphan, never deleted.
const (
	WorktreeGraceKey = "storage.worktree_grace_hours" // node setting, hours; 0 = the sweeper removes nothing

	defaultWorktreeGraceHours = 24
	WorktreeSweepEvery        = time.Hour
	WorktreeSweepStartDelay   = 2 * time.Minute
)

// Reasons a worktree is kept ("eligible": would be removed by the next sweep).
const (
	WorktreeEligible    = "eligible"
	WorktreeOutsideWork = "outside_work"
	WorktreeNoAgent     = "no_agent"
	WorktreePurrvisor   = "purrvisor"
	WorktreeActiveCat   = "active_cat"
	WorktreeMissing     = "missing"
	WorktreeBusy        = "busy"
	WorktreeDirty       = "dirty"
	WorktreeIgnored     = "ignored" // ignored files that are not build caches (a .env, a local DB): git would delete them
	WorktreeUnmerged    = "unmerged"
	WorktreeGrace       = "grace"
	WorktreeOrphan      = "orphan"
	WorktreeError       = "error"
)

// WorktreeStatus is one worktree (or orphan folder) under <data>/work and why it stays.
type WorktreeStatus struct {
	Path         string `json:"path"`
	WorktreeID   string `json:"worktree_id,omitempty"` // "" for an orphan folder
	ProjectID    string `json:"project_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	AgentName    string `json:"agent_name,omitempty"`
	AgentKind    string `json:"agent_kind,omitempty"`
	Branch       string `json:"branch,omitempty"`
	State        string `json:"state,omitempty"` // worktree row state (active | abandoned ...)
	Reason       string `json:"reason"`          // see the Worktree* reason constants
	Detail       string `json:"detail,omitempty"`
	Bytes        int64  `json:"bytes"`                   // size on disk (files, symlinks not followed)
	LastActivity int64  `json:"last_activity,omitempty"` // unix ms: the agent's last message/task/end, or HEAD's commit
}

// RemovedWorktree is a worktree a sweep removed.
type RemovedWorktree struct {
	Path      string `json:"path"`
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Branch    string `json:"branch"`
	Bytes     int64  `json:"bytes"`
}

// WorktreeSweep is the outcome of one sweep that was allowed to remove.
type WorktreeSweep struct {
	At         int64             `json:"at"`
	Removed    []RemovedWorktree `json:"removed"`
	BytesFreed int64             `json:"bytes_freed"`
}

// WorktreeReport lists the worktrees that stay, with the last sweep's removals.
type WorktreeReport struct {
	GraceHours int              `json:"grace_hours"` // 0 = the sweeper removes nothing
	CheckedAt  int64            `json:"checked_at"`
	Worktrees  []WorktreeStatus `json:"worktrees"`
	LastSweep  *WorktreeSweep   `json:"last_sweep,omitempty"` // since this node started
}

type worktreeSweeper struct {
	mu   sync.Mutex // one sweep or report at a time
	last *WorktreeSweep
}

func (m *Manager) worktreeGrace(ctx context.Context) int {
	return m.intSetting(ctx, WorktreeGraceKey, defaultWorktreeGraceHours)
}

// runWorktreeSweeper is the periodic loop (started with the manager).
func (m *Manager) runWorktreeSweeper() {
	select {
	case <-m.ctx.Done():
		return
	case <-m.clk.After(WorktreeSweepStartDelay):
	}
	t := m.clk.NewTicker(WorktreeSweepEvery)
	defer t.Stop()
	for {
		m.SweepWorktrees(m.ctx)
		select {
		case <-m.ctx.Done():
			return
		case <-t.C():
		}
	}
}

// SweepWorktrees removes the eligible worktrees and returns what it removed.
func (m *Manager) SweepWorktrees(ctx context.Context) WorktreeSweep {
	m.wts.mu.Lock()
	defer m.wts.mu.Unlock()
	_, sw := m.checkWorktrees(ctx, true)
	m.wts.last = &sw
	return sw
}

// WorktreeReport is a dry run: every worktree and orphan folder under <data>/work with why it stays (or "eligible").
func (m *Manager) WorktreeReport(ctx context.Context) WorktreeReport {
	m.wts.mu.Lock()
	defer m.wts.mu.Unlock()
	list, _ := m.checkWorktrees(ctx, false)
	return WorktreeReport{GraceHours: m.worktreeGrace(ctx), CheckedAt: m.clk.Now().UnixMilli(), Worktrees: list, LastSweep: m.wts.last}
}

// checkWorktrees classifies the node's worktrees; with remove it removes the eligible ones.
func (m *Manager) checkWorktrees(ctx context.Context, remove bool) ([]WorktreeStatus, WorktreeSweep) {
	sw := WorktreeSweep{At: m.clk.Now().UnixMilli(), Removed: []RemovedWorktree{}}
	list := []WorktreeStatus{}
	if ctx.Err() != nil {
		return list, sw
	}
	work := filepath.Join(m.Cfg.DataDir, "work")
	rows, err := m.DB.NodeWorktrees(ctx, m.NodeID)
	if err != nil {
		slog.Warn("worktree sweep: list", "err", err)
		return list, sw
	}
	grace := m.worktreeGrace(ctx)
	known := map[string]bool{}
	prune := map[string]bool{} // repos whose worktree admin entries need a prune
	for _, w := range rows {
		if ctx.Err() != nil {
			return list, sw
		}
		if w.State == "removed" || w.Path == "" {
			continue
		}
		known[filepath.Clean(w.Path)] = true
		st, repo := m.classifyWorktree(ctx, work, w, grace)
		if st.Reason == WorktreeMissing {
			if repo != "" {
				prune[repo] = true
			}
			if remove {
				// the folder is gone already: forget it (an active cat's row stays for its owner to notice)
				if err := m.DB.SetWorktreeState(ctx, w.ID, "removed"); err == nil {
					slog.Info("worktree sweep: forgot missing worktree", "path", w.Path, "agent", w.AgentID)
					continue
				}
			}
		}
		if st.Reason == WorktreeEligible && remove && grace > 0 {
			if err := m.removeSweptWorktree(ctx, work, repo, w.Worktree); err != nil {
				st.Reason, st.Detail = WorktreeError, "remove: "+err.Error()
				slog.Warn("worktree sweep: remove", "path", w.Path, "err", err)
			} else {
				slog.Info("worktree sweep: removed", "path", w.Path, "bytes", st.Bytes, "agent", st.AgentID, "cat", st.AgentName, "branch", w.Branch)
				sw.Removed = append(sw.Removed, RemovedWorktree{Path: w.Path, AgentID: st.AgentID, AgentName: st.AgentName, Branch: w.Branch, Bytes: st.Bytes})
				sw.BytesFreed += st.Bytes
				continue
			}
		}
		list = append(list, st)
	}
	if remove {
		for repo := range prune {
			if _, err := gitx.Run(ctx, repo, "worktree", "prune"); err != nil {
				slog.Warn("worktree sweep: prune", "repo", repo, "err", err)
			}
		}
	}
	list = append(list, m.orphanFolders(work, known)...)
	if len(sw.Removed) > 0 {
		slog.Info("worktree sweep: done", "removed", len(sw.Removed), "bytes_freed", sw.BytesFreed)
	}
	return list, sw
}

// classifyWorktree decides one worktree row; repo is the project's replica on this node ("" when none).
func (m *Manager) classifyWorktree(ctx context.Context, work string, w store.WorktreeRow, graceHours int) (WorktreeStatus, string) {
	st := WorktreeStatus{Path: w.Path, WorktreeID: w.ID, ProjectID: w.ProjectID, AgentID: w.AgentID, Branch: w.Branch, State: w.State, LastActivity: w.CreatedAt}
	repo := m.replicaPath(ctx, w.ProjectID)
	if !insideDir(work, w.Path) {
		st.Reason, st.Detail = WorktreeOutsideWork, "not inside "+work
		return st, repo
	}
	exists := false
	if fi, err := os.Lstat(w.Path); err == nil && fi.IsDir() {
		exists = true
		st.Bytes = dirSize(w.Path)
	}
	var a store.Agent
	if w.AgentID != "" {
		var err error
		if a, err = m.DB.GetAgent(ctx, w.AgentID); err != nil && !errors.Is(err, store.ErrNotFound) {
			st.Reason, st.Detail = WorktreeError, "agent: "+err.Error()
			return st, repo
		} else if err != nil {
			a = store.Agent{}
		}
	}
	if a.ID == "" {
		st.AgentID = w.AgentID
		if !exists {
			st.Reason, st.Detail = WorktreeMissing, "no agent"
			return st, repo
		}
		st.Reason, st.Detail = WorktreeNoAgent, "no cat owns this worktree"
		return st, repo
	}
	st.AgentName, st.AgentKind = a.Name, a.Kind
	if act, err := m.DB.AgentLastActivity(ctx, a.ID); err == nil && act > st.LastActivity {
		st.LastActivity = act
	}
	if a.Kind == "purrvisor" {
		st.Reason = WorktreePurrvisor
		if !exists {
			st.Detail = "folder is gone"
		}
		return st, repo
	}
	if a.EndedAt == 0 {
		st.Reason = WorktreeActiveCat
		if !exists {
			st.Detail = "folder is gone"
		}
		return st, repo
	}
	if !exists {
		st.Reason, st.Detail = WorktreeMissing, "archived"
		return st, repo
	}
	if a.TasksRunning > 0 || a.TasksQueued > 0 {
		st.Reason, st.Detail = WorktreeBusy, fmt.Sprintf("%d task(s) running or queued", a.TasksRunning)
		return st, repo
	}
	if repo == "" {
		st.Reason, st.Detail = WorktreeError, "project has no replica on this node"
		return st, repo
	}
	dirty, err := gitx.Run(ctx, w.Path, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		st.Reason, st.Detail = WorktreeError, "git status: "+err.Error()
		return st, repo
	}
	if dirty != "" {
		n := len(strings.Split(dirty, "\n"))
		st.Reason, st.Detail = WorktreeDirty, fmt.Sprintf("%d uncommitted or untracked file(s)", n)
		return st, repo
	}
	ign, err := gitx.Run(ctx, w.Path, "status", "--porcelain", "--ignored=matching", "--untracked-files=normal")
	if err != nil {
		st.Reason, st.Detail = WorktreeError, "git status --ignored: "+err.Error()
		return st, repo
	}
	if keep := nonCacheIgnored(ign); len(keep) > 0 {
		st.Reason, st.Detail = WorktreeIgnored, fmt.Sprintf("%d ignored path(s) that are not build caches: %s", len(keep), strings.Join(keep[:min(3, len(keep))], ", "))
		return st, repo
	}
	head, err := gitx.Run(ctx, w.Path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		st.Reason, st.Detail = WorktreeError, "no HEAD: "+err.Error()
		return st, repo
	}
	if ct, err := gitx.Run(ctx, w.Path, "log", "-1", "--format=%ct", head); err == nil {
		if sec, err := strconv.ParseInt(ct, 10, 64); err == nil && sec*1000 > st.LastActivity {
			st.LastActivity = sec * 1000
		}
	}
	tipName := m.reviewTip(ctx, w.Worktree)
	if tipName == "" {
		st.Reason, st.Detail = WorktreeError, "default branch unknown"
		return st, repo
	}
	tip, err := gitx.Run(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+tipName)
	if err != nil {
		st.Reason, st.Detail = WorktreeError, "default branch "+tipName+" not found"
		return st, repo
	}
	revs := []string{head}
	if w.Branch != "" {
		if b, err := gitx.Run(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+w.Branch); err == nil && b != head {
			revs = append(revs, b)
		}
	}
	for _, r := range revs {
		ok, err := isAncestor(ctx, repo, r, tip)
		if err != nil {
			st.Reason, st.Detail = WorktreeError, "merge-base: "+err.Error()
			return st, repo
		}
		if !ok {
			st.Reason, st.Detail = WorktreeUnmerged, "commits not in "+tipName
			return st, repo
		}
	}
	idle := m.clk.Now().Sub(time.UnixMilli(st.LastActivity))
	if graceHours <= 0 {
		st.Reason, st.Detail = WorktreeEligible, "sweeping is off ("+WorktreeGraceKey+" = 0)"
		return st, repo
	}
	if grace := time.Duration(graceHours) * time.Hour; idle < grace {
		st.Reason, st.Detail = WorktreeGrace, fmt.Sprintf("idle %s of %s", idle.Truncate(time.Minute), grace)
		return st, repo
	}
	st.Reason = WorktreeEligible
	return st, repo
}

// removeSweptWorktree removes a worktree git considers clean (no --force) and prunes. The directory must be gone
// afterwards; a leftover is an error (reported, not forced).
func (m *Manager) removeSweptWorktree(ctx context.Context, work, repo string, w store.Worktree) error {
	if !insideDir(work, w.Path) { // checked before; re-checked right before deleting anything
		return fmt.Errorf("refusing: %s is not inside %s", w.Path, work)
	}
	_, err := gitx.Run(ctx, repo, "worktree", "remove", w.Path)
	gitx.Run(ctx, repo, "worktree", "prune")
	if err != nil {
		return err
	}
	if _, serr := os.Lstat(w.Path); serr == nil {
		return fmt.Errorf("%s still exists after git worktree remove", w.Path)
	}
	return m.DB.SetWorktreeState(ctx, w.ID, "removed")
}

// buildCacheDirs are ignored folders that are regenerated by a build; buildCacheFiles the same for single files.
var (
	buildCacheDirs  = map[string]bool{"build": true, ".dart_tool": true, "node_modules": true, ".gradle": true, ".build": true, ".buildlog": true, ".swiftpm": true, "ephemeral": true, "coverage": true, "__pycache__": true, ".pytest_cache": true, ".pub-cache": true, ".pub": true, ".widget_preview": true, "bin": true, "target": true}
	buildCacheFiles = map[string]bool{".DS_Store": true, ".flutter-plugins": true, ".flutter-plugins-dependencies": true, ".last_build_id": true}
	buildCacheExts  = map[string]bool{".log": true, ".pyc": true, ".class": true, ".swp": true, ".iml": true}
)

// nonCacheIgnored lists the ignored paths of `git status --porcelain --ignored=matching` ("!! path") that are not
// build caches: a path is a cache when one of its folders is a cache folder, or it is a known cache file.
func nonCacheIgnored(porcelain string) []string {
	var out []string
	for _, line := range strings.Split(porcelain, "\n") {
		p, ok := strings.CutPrefix(line, "!! ")
		if !ok {
			continue
		}
		p = strings.Trim(p, `"`)
		if !isBuildCache(p) {
			out = append(out, p)
		}
	}
	return out
}

func isBuildCache(p string) bool {
	dir := strings.HasSuffix(p, "/")
	parts := strings.Split(strings.TrimSuffix(p, "/"), "/")
	for i, c := range parts {
		if buildCacheDirs[c] && (i < len(parts)-1 || dir) {
			return true
		}
	}
	base := parts[len(parts)-1]
	return !dir && (buildCacheFiles[base] || buildCacheExts[filepath.Ext(base)])
}

// orphanFolders reports directories <work>/<project>/<name> that no live worktree row points at.
func (m *Manager) orphanFolders(work string, known map[string]bool) []WorktreeStatus {
	var out []WorktreeStatus
	projects, err := os.ReadDir(work)
	if err != nil {
		return out
	}
	for _, p := range projects {
		if !p.IsDir() {
			continue
		}
		kids, err := os.ReadDir(filepath.Join(work, p.Name()))
		if err != nil {
			continue
		}
		for _, k := range kids {
			path := filepath.Join(work, p.Name(), k.Name())
			if !k.IsDir() || known[path] {
				continue
			}
			st := WorktreeStatus{Path: path, Reason: WorktreeOrphan, Detail: "no worktree row points here", Bytes: dirSize(path)}
			if fi, err := os.Stat(path); err == nil {
				st.LastActivity = fi.ModTime().UnixMilli()
			}
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func (m *Manager) replicaPath(ctx context.Context, projectID string) string {
	p, err := m.DB.GetProject(ctx, projectID)
	if err != nil {
		return ""
	}
	for _, r := range p.Replicas {
		if r.NodeID == m.NodeID && r.RepoPath != "" {
			return r.RepoPath
		}
	}
	return ""
}

// isAncestor: `git merge-base --is-ancestor a b` (exit 1 = no; anything else is an error).
func isAncestor(ctx context.Context, repo, a, b string) (bool, error) {
	_, err := gitx.Run(ctx, repo, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// insideDir: path is strictly inside root, after resolving symlinks of both (a missing path is resolved through
// its nearest existing parent).
func insideDir(root, path string) bool {
	if root == "" || path == "" || !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return false
	}
	rr, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	rp := resolveExisting(filepath.Clean(path))
	rel, err := filepath.Rel(rr, rp)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func resolveExisting(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolveExisting(parent), filepath.Base(p))
}

// dirSize is the total size of the files under dir (symlinks counted as links, not followed).
func dirSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
