package gitx

import (
	"context"
	"strings"
)

// Observed is the git state of a worktree as Meowstro sees it right now.
type Observed struct {
	Branch     string `json:"branch"`      // "HEAD" when detached
	Head       string `json:"head"`        // full commit id, "" without commits
	DirtyFiles int    `json:"dirty_files"` // uncommitted entries in git status
}

// Observe reads the branch, HEAD and uncommitted state of a worktree.
func Observe(ctx context.Context, wt string) (Observed, error) {
	var o Observed
	branch, err := Run(ctx, wt, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return o, err
	}
	o.Branch = branch
	if head, err := Run(ctx, wt, "rev-parse", "HEAD"); err == nil {
		o.Head = head
	}
	status, err := Run(ctx, wt, "status", "--porcelain")
	if err != nil {
		return o, err
	}
	if status != "" {
		o.DirtyFiles = len(strings.Split(status, "\n"))
	}
	return o, nil
}
