package mcp

import (
	"context"
	"fmt"
	pathpkg "path"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
)

// gitTools is the registry area for git and worktree operations that need the node.
func gitTools() []Tool {
	return []Tool{
		{Name: "checkpoint", Description: "Commit work-in-progress in your worktree so it is safe.", Schema: `{"type":"object","properties":{"message":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Message string }
			c.Bind(&a)
			ok, err := c.M.CommitAgent(ctx, c.Agent.ID, ifEmpty(a.Message, "", "WIP checkpoint"))
			return map[string]bool{"committed": ok}, err
		}},
		{Name: "get_diff", Description: "Worktree diff vs base: patch if small, else stat + hint. path: one file/dir; patch: all (20 KB cap); stat: files only.", Schema: `{"type":"object","properties":{"agent_id":{"type":"string","description":"Purrvisors: a child agent"},"path":{"type":"string","description":"A file or directory."},"stat":{"type":"boolean","description":"Files with +/- counts only."},"patch":{"type":"boolean","description":"Whole patch."},"exclude":{"type":"array","items":{"type":"string"}}}}`, Run: toolGetDiff},
		{Name: "sync_upstream", Description: "Fetch the project's upstream into refs/remotes/origin/* and fast-forward local branches that are behind. Never rewrites or deletes a local branch; ahead/diverged ones are kept and named.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			res, err := c.M.SyncProjectReport(ctx, c.M.ProjectOf(ctx, c.Agent))
			if err != nil {
				return nil, err
			}
			if s := res.Summary(); s != "" {
				return "synced; " + s, nil
			}
			return "synced", nil
		}},
		{Name: "push_branch", Description: "Push. Purrvisor: ref,to,force,expect,delete", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Ref, To, Expect string
				Force, Delete   bool
			}
			c.Bind(&a)
			wt, err := c.M.DB.AgentWorktree(ctx, c.Agent.ID)
			if err != nil {
				return nil, bad("no worktree")
			}
			gctx := c.M.GitCtxForProject(ctx, c.M.ProjectOf(ctx, c.Agent))
			if c.Agent.Kind != "purrvisor" || (a.Ref == "" && a.To == "" && !a.Force && !a.Delete && a.Expect == "") {
				// origin's pushurl is a guard (gitx.GuardPush) so only this tool publishes
				err = gitx.PushOrigin(gctx, wt.Path, wt.Branch, wt.Branch)
				return "pushed " + wt.Branch, err
			}
			// Purrvisors manage their project's repo with full authority.
			dst := a.To
			if dst == "" {
				dst = strings.TrimPrefix(ifEmpty(a.Ref, "", wt.Branch), "refs/heads/")
			}
			if !strings.HasPrefix(dst, "refs/") {
				dst = "refs/heads/" + dst
			}
			url, err := gitx.PushURL(gctx, wt.Path)
			if err != nil {
				return nil, err
			}
			remoteSHA := func() string {
				out, _ := gitx.Run(gctx, wt.Path, "ls-remote", url, dst)
				if f := strings.Fields(out); len(f) > 0 {
					return f[0]
				}
				return ""
			}
			old := remoteSHA()
			var args []string
			switch {
			case a.Delete:
				args = append(args, ":"+dst)
			default:
				src := ifEmpty(a.Ref, "", wt.Branch)
				if a.Force || a.Expect != "" {
					lease := old
					if a.Expect != "" {
						lease = a.Expect
					}
					args = append(args, "--force-with-lease="+dst+":"+lease)
				}
				args = append(args, src+":"+dst)
			}
			if err := gitx.PushOrigin(gctx, wt.Path, "", args...); err != nil {
				return nil, err
			}
			return map[string]string{"pushed": dst, "old": old, "new": remoteSHA()}, nil
		}},
		{Name: "open_pr", Description: "Open a pull request for your branch through the project's upstream (GitHub PR or GitLab MR).", Schema: `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Title, Body string }
			c.Bind(&a)
			url, err := c.M.OpenPR(ctx, c.Agent.ID, a.Title, a.Body)
			return map[string]string{"url": url}, err
		}},
		{Name: "rebase_onto", Description: "Rebase your branch onto a ref; aborts and reports on conflict.", Schema: `{"type":"object","properties":{"ref":{"type":"string"}},"required":["ref"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Ref string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			wt, err := c.M.DB.AgentWorktree(ctx, c.Agent.ID)
			if err != nil {
				return nil, bad("no worktree")
			}
			if _, err := gitx.Run(ctx, wt.Path, "rebase", a.Ref); err != nil {
				gitx.Run(ctx, wt.Path, "rebase", "--abort")
				return nil, bad("rebase conflict, aborted: %v", err)
			}
			return "rebased", nil
		}},
	}
}

type statRow struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

func excluded(p string, globs []string) bool {
	for _, g := range globs {
		if pathMatch(p, g) {
			return true
		}
		if ok, _ := pathpkg.Match(g, p); ok {
			return true
		}
		if ok, _ := pathpkg.Match(g, pathpkg.Base(p)); ok {
			return true
		}
	}
	return false
}

// capDiff cuts a patch at max bytes on a line boundary and says how many lines are left.
func capDiff(d string, max int) string {
	if len(d) <= max {
		return d
	}
	cut := strings.LastIndex(d[:max], "\n")
	if cut < 0 {
		cut = max
	}
	left := strings.Count(d[cut:], "\n") - 1 // d[cut] ends the last kept line
	return d[:cut] + fmt.Sprintf("\n…(cut, %d more lines; use path for one file's patch)", left)
}

func toolGetDiff(ctx context.Context, c *Call) (any, error) {
	var a struct {
		AgentID string `json:"agent_id"`
		Path    string
		Stat    bool
		Patch   bool
		Exclude []string
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	target := c.Agent
	if a.AgentID != "" && a.AgentID != c.Agent.ID {
		t, err := child(ctx, c, a.AgentID)
		if err != nil {
			return nil, err
		}
		target = t
	}
	all, err := c.M.AgentChanges(ctx, target.ID)
	if err != nil {
		return nil, err
	}
	files := []gitx.File{}
	var paths []string
	rows := []statRow{}
	lines := 0
	for _, f := range all {
		if pathMatch(f.Path, a.Path) && !excluded(f.Path, a.Exclude) {
			files = append(files, f)
			paths = append(paths, f.Path)
			rows = append(rows, statRow{f.Path, f.Added, f.Removed})
			lines += f.Added + f.Removed
		}
	}
	if a.Stat {
		return map[string]any{"files": rows}, nil
	}
	if len(files) == 0 {
		return "no changes" + map[bool]string{true: " matching the filter", false: ""}[a.Path != "" || len(a.Exclude) > 0], nil
	}
	d, err := c.M.AgentDiff(ctx, target.ID, "")
	if err != nil {
		return nil, err
	}
	if len(files) != len(all) {
		d = keepDiffFiles(d, paths)
	}
	switch {
	case a.Patch:
		return capDiff(d, diffPatchCap), nil
	case a.Path != "":
		return capDiff(d, diffPathCap), nil
	case len(d) <= diffSmall:
		return d, nil
	}
	return map[string]any{"files": rows, "hint": fmt.Sprintf("%d lines changed in %d files; pass `path` for one file's patch or `patch: true` for the whole patch", lines, len(files))}, nil
}
