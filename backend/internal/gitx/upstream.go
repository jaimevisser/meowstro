package gitx

import (
	"context"
	"fmt"
	"strings"
)

// SafeFetchRefspec is the replica's remote.origin.fetch: upstream branches land in refs/remotes/origin/*, never
// in refs/heads/*. A mirror refspec (+refs/heads/*:refs/heads/*) force-resets a local branch that is ahead of
// upstream and, with --prune, deletes every local-only branch, so a plain `git fetch origin` in any worktree of
// the replica would destroy unpushed work.
const SafeFetchRefspec = "+refs/heads/*:refs/remotes/origin/*"

// EnsureFetchRefspec rewrites remote.origin.fetch to SafeFetchRefspec when it is anything else (an old replica
// made with the mirror refspec, or none). Idempotent; it only edits config and touches no refs. No-op without
// an origin remote.
func EnsureFetchRefspec(ctx context.Context, repo string) error {
	if _, err := Run(ctx, repo, "config", "--get", "remote.origin.url"); err != nil {
		return nil
	}
	cur, _ := Run(ctx, repo, "config", "--get-all", "remote.origin.fetch")
	if cur == SafeFetchRefspec {
		return nil
	}
	_, err := Run(ctx, repo, "config", "--replace-all", "remote.origin.fetch", SafeFetchRefspec)
	return err
}

// InitOrigin finishes a fresh clone of upstream: the safe fetch refspec, and refs/remotes/origin/* seeded from the
// branches just cloned (so ahead/behind against origin works before the first sync). Only for a new clone: an
// existing replica is migrated with EnsureFetchRefspec, which touches no refs.
func InitOrigin(ctx context.Context, repo string) error {
	if err := EnsureFetchRefspec(ctx, repo); err != nil {
		return err
	}
	out, err := Run(ctx, repo, "for-each-ref", "--format=%(refname:strip=2) %(objectname)", "refs/heads")
	if err != nil {
		return err
	}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 2 {
			if _, err := Run(ctx, repo, "update-ref", "refs/remotes/origin/"+f[0], f[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// SyncResult is what a Fetch did to the local branches.
type SyncResult struct {
	FastForwarded []string `json:"fast_forwarded,omitempty"` // behind upstream: moved forward to origin/<b>
	Ahead         []string `json:"ahead,omitempty"`          // local has commits upstream lacks: left as is
	Diverged      []string `json:"diverged,omitempty"`       // local and upstream both moved: left as is
	CheckedOut    []string `json:"checked_out,omitempty"`    // behind but checked out in a worktree: left as is
}

// Summary is a one-line report ("" when every branch was already level).
func (r SyncResult) Summary() string {
	var parts []string
	add := func(what string, bs []string) {
		if len(bs) > 0 {
			parts = append(parts, what+": "+strings.Join(bs, ", "))
		}
	}
	add("fast-forwarded", r.FastForwarded)
	add("kept, ahead of upstream", r.Ahead)
	add("kept, diverged from upstream", r.Diverged)
	add("kept, checked out in a worktree and behind upstream", r.CheckedOut)
	return strings.Join(parts, "; ")
}

// Fetch updates the bare replica from origin (no-op if there is no origin). Upstream branches are fetched into
// refs/remotes/origin/* only (--prune applies to those). Then every local branch that is a strict ancestor of its
// origin counterpart is fast-forwarded; a branch that is ahead, diverged, or checked out in a worktree stays
// as it is and is reported in the result. A local branch is never rewritten or deleted, and a branch that exists
// only upstream is not created locally (except the unborn HEAD branch of an empty replica).
func Fetch(ctx context.Context, repo string) (SyncResult, error) {
	var res SyncResult
	if _, err := Run(ctx, repo, "remote", "get-url", "origin"); err != nil {
		return res, nil
	}
	if err := EnsureFetchRefspec(ctx, repo); err != nil {
		return res, err
	}
	// the refspec is explicit so this stays safe whatever the config says
	if _, err := Run(ctx, repo, "fetch", "--prune", "origin", SafeFetchRefspec); err != nil {
		return res, err
	}
	out, err := Run(ctx, repo, "for-each-ref", "--format=%(refname:strip=3) %(objectname)", "refs/remotes/origin")
	if err != nil {
		return res, err
	}
	busy := checkedOutBranches(ctx, repo)
	head := DefaultBranch(ctx, repo)
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) != 2 || f[0] == "HEAD" {
			continue
		}
		branch, up := f[0], f[1]
		local := "refs/heads/" + branch
		cur, err := Run(ctx, repo, "rev-parse", "--verify", "-q", local)
		if err != nil {
			if branch == head { // an empty replica: its default branch comes from upstream
				if _, err := Run(ctx, repo, "update-ref", local, up, ""); err != nil {
					return res, fmt.Errorf("create %s: %w", branch, err)
				}
				res.FastForwarded = append(res.FastForwarded, branch)
			}
			continue
		}
		if cur == up {
			continue
		}
		if _, err := Run(ctx, repo, "merge-base", "--is-ancestor", cur, up); err == nil {
			if busy[branch] {
				res.CheckedOut = append(res.CheckedOut, branch)
				continue
			}
			if _, err := Run(ctx, repo, "update-ref", local, up, cur); err != nil {
				return res, fmt.Errorf("fast-forward %s: %w", branch, err)
			}
			res.FastForwarded = append(res.FastForwarded, branch)
		} else if _, err := Run(ctx, repo, "merge-base", "--is-ancestor", up, cur); err == nil {
			res.Ahead = append(res.Ahead, branch)
		} else {
			res.Diverged = append(res.Diverged, branch)
		}
	}
	return res, nil
}

// checkedOutBranches are the branches some worktree of repo has checked out (moving one under it would desync
// that worktree's index and files).
func checkedOutBranches(ctx context.Context, repo string) map[string]bool {
	busy := map[string]bool{}
	out, err := Run(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return busy
	}
	for _, l := range strings.Split(out, "\n") {
		if b, ok := strings.CutPrefix(l, "branch refs/heads/"); ok {
			busy[b] = true
		}
	}
	return busy
}
