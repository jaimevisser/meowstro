// Package gitx wraps the git CLI: bare replicas, worktrees, diffs, merges.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// committing lists the git commands that create commits or tags and therefore need an identity.
var committing = map[string]bool{"commit": true, "commit-tree": true, "merge": true, "tag": true, "cherry-pick": true,
	"revert": true, "rebase": true, "am": true, "stash": true, "pull": true, "notes": true}

// HasIdentity reports whether git resolves both user.name and user.email in dir (repo, global or system config).
func HasIdentity(ctx context.Context, dir string) bool {
	for _, k := range []string{"user.name", "user.email"} {
		cmd := exec.CommandContext(ctx, "git", "config", "--get", k)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) == "" {
			return false
		}
	}
	return true
}

// Run executes git in dir and returns trimmed stdout. Commands that create commits use the identity git is
// configured with (the user's, so GitHub maps them to the account); only when none resolves is the fallback
// identity "Meowstro <meowstro@localhost>" forced, so nothing fails on a machine without git config.
type envKey struct{}

// WithEnv makes every Run under the returned context add env (e.g. a credential helper) to git's environment.
func WithEnv(ctx context.Context, env []string) context.Context {
	return context.WithValue(ctx, envKey{}, env)
}

func Run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if extra, ok := ctx.Value(envKey{}).([]string); ok {
		cmd.Env = append(cmd.Env, extra...)
	}
	if len(args) > 0 && committing[args[0]] && !HasIdentity(ctx, dir) {
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=Meowstro", "GIT_AUTHOR_EMAIL=meowstro@localhost",
			"GIT_COMMITTER_NAME=Meowstro", "GIT_COMMITTER_EMAIL=meowstro@localhost")
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return strings.TrimSpace(out.String()), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// emptyTree is git's well-known empty tree object.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// InitBare creates a bare repository with an initial empty commit on branch.
func InitBare(ctx context.Context, dest, branch string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	if _, err := Run(ctx, dest, "init", "--bare", "-b", branch); err != nil {
		return err
	}
	if _, err := Run(ctx, dest, "hash-object", "-w", "-t", "tree", "/dev/null"); err != nil {
		return err
	}
	sha, err := Run(ctx, dest, "commit-tree", emptyTree, "-m", "Initial commit")
	if err != nil {
		return err
	}
	_, err = Run(ctx, dest, "update-ref", "refs/heads/"+branch, sha)
	return err
}

// CloneBare clones url into a bare repo at dest. If cloner is non-nil it is used instead of git
// (e.g. `gh repo clone`). The replica is left with the safe fetch refspec (see SafeFetchRefspec) and
// refs/remotes/origin/* seeded from the cloned branches.
func CloneBare(ctx context.Context, url, dest string, cloner func(ctx context.Context, url, dest string) error) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if cloner != nil {
		if err := cloner(ctx, url, dest); err != nil {
			return err
		}
	} else if _, err := Run(ctx, "", "clone", "--bare", url, dest); err != nil {
		return err
	}
	return InitOrigin(ctx, dest)
}

// DefaultBranch returns the repo's HEAD branch name.
func DefaultBranch(ctx context.Context, repo string) string {
	b, err := Run(ctx, repo, "symbolic-ref", "--short", "HEAD")
	if err != nil || b == "" {
		return "main"
	}
	return b
}

// AddWorktree creates a worktree at path on a new branch from base and returns the base commit sha.
func AddWorktree(ctx context.Context, repo, path, branch, base string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	sha, err := Run(ctx, repo, "rev-parse", base)
	if err != nil {
		// a branch that exists only upstream is not a local branch (see Fetch): branch from origin's copy
		var err2 error
		if sha, err2 = Run(ctx, repo, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+base); err2 != nil {
			return "", err
		}
	}
	if _, err := Run(ctx, repo, "worktree", "add", "-b", branch, path, sha); err != nil {
		return "", err
	}
	return sha, nil
}

// RemoveWorktree removes a worktree (force) and prunes.
func RemoveWorktree(ctx context.Context, repo, path string) error {
	_, err := Run(ctx, repo, "worktree", "remove", "--force", path)
	Run(ctx, repo, "worktree", "prune")
	return err
}

// File is a changed file.
type File struct {
	Path    string `json:"path"`
	Status  string `json:"status"` // A, M, D, R, ?
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// Changes lists files differing between base and the working tree (including untracked files).
func Changes(ctx context.Context, wt, base string) ([]File, error) {
	return changesBetween(ctx, wt, []string{base}, true)
}

// changesBetween lists the files of `git diff <revs...>`; untracked files are added when withUntracked
// (only meaningful when the diff's right side is the working tree).
func changesBetween(ctx context.Context, wt string, revs []string, withUntracked bool) ([]File, error) {
	byPath := map[string]*File{}
	var order []string
	add := func(f File) {
		if _, ok := byPath[f.Path]; !ok {
			order = append(order, f.Path)
		}
		c := f
		byPath[f.Path] = &c
	}
	st, err := Run(ctx, wt, append([]string{"diff", "--name-status"}, revs...)...)
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(st, "\n") {
		if l == "" {
			continue
		}
		parts := strings.Split(l, "\t")
		add(File{Path: parts[len(parts)-1], Status: parts[0][:1]})
	}
	ns, err := Run(ctx, wt, append([]string{"diff", "--numstat"}, revs...)...)
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(ns, "\n") {
		parts := strings.Split(l, "\t")
		if len(parts) < 3 {
			continue
		}
		if f, ok := byPath[parts[len(parts)-1]]; ok {
			f.Added, _ = strconv.Atoi(parts[0])
			f.Removed, _ = strconv.Atoi(parts[1])
		}
	}
	un := ""
	if withUntracked {
		if un, err = Run(ctx, wt, "ls-files", "--others", "--exclude-standard"); err != nil {
			return nil, err
		}
	}
	for _, p := range strings.Split(un, "\n") {
		if p == "" {
			continue
		}
		n := 0
		if b, err := os.ReadFile(filepath.Join(wt, p)); err == nil && len(b) > 0 {
			n = bytes.Count(b, []byte("\n"))
			if b[len(b)-1] != '\n' {
				n++
			}
		}
		add(File{Path: p, Status: "A", Added: n})
	}
	out := make([]File, 0, len(order))
	for _, p := range order {
		out = append(out, *byPath[p])
	}
	return out, nil
}

// Diff returns the unified diff against base (optionally for one path; untracked files are included).
func Diff(ctx context.Context, wt, base, path string) (string, error) {
	args := []string{"diff", base}
	if path != "" {
		args = append(args, "--", path)
	}
	d, err := Run(ctx, wt, args...)
	if err != nil {
		return "", err
	}
	un, _ := Run(ctx, wt, "ls-files", "--others", "--exclude-standard")
	for _, p := range strings.Split(un, "\n") {
		if p == "" || (path != "" && p != path) {
			continue
		}
		// --no-index exits 1 when files differ; ignore the error.
		cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--", "/dev/null", p)
		cmd.Dir = wt
		b, _ := cmd.Output()
		if len(b) > 0 {
			if d != "" {
				d += "\n"
			}
			d += strings.TrimRight(string(b), "\n")
		}
	}
	return d, nil
}

// Commit stages everything and commits; returns false if there was nothing to commit.
func Commit(ctx context.Context, wt, msg string) (bool, error) {
	if _, err := Run(ctx, wt, "add", "-A"); err != nil {
		return false, err
	}
	if out, _ := Run(ctx, wt, "status", "--porcelain"); out == "" {
		return false, nil
	}
	if msg == "" {
		msg = "WIP"
	}
	_, err := Run(ctx, wt, "commit", "-m", msg)
	return err == nil, err
}

// Merge merges branch into target inside the bare repo using a temporary worktree. The merge commit is authored
// by the configured git identity (the user); then it also carries a "Co-Authored-By: Meowstro (Meowstro)
// <trailerEmail>" trailer (default email when empty) so it stays clear that Meowstro made it. Without a configured
// identity the commit is authored by Meowstro itself and needs no trailer.
func Merge(ctx context.Context, repo, target, branch, trailerEmail string) error {
	tmp, err := os.MkdirTemp("", "meowstro-merge-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	wt := filepath.Join(tmp, "wt")
	if _, err := Run(ctx, repo, "worktree", "add", wt, target); err != nil {
		return err
	}
	defer RemoveWorktree(context.Background(), repo, wt)
	msg := "Merge " + branch
	if HasIdentity(ctx, wt) {
		msg += "\n\n" + AttributionTrailer("Meowstro", trailerEmail)
	}
	if _, err := Run(ctx, wt, "merge", "--no-ff", "-m", msg, branch); err != nil {
		Run(ctx, wt, "merge", "--abort")
		return fmt.Errorf("merge conflict or failure: %w", err)
	}
	return nil
}

// CurrentBranch returns the branch checked out in wt.
func CurrentBranch(ctx context.Context, wt string) (string, error) {
	return Run(ctx, wt, "rev-parse", "--abbrev-ref", "HEAD")
}

// Push pushes branch to remote (default origin, through PushOrigin so the replica's push guard is bypassed).
func Push(ctx context.Context, repo, remote, branch string) error {
	if branch == "" {
		return errors.New("branch required")
	}
	if remote == "" || remote == "origin" {
		return PushOrigin(ctx, repo, "", branch)
	}
	_, err := Run(ctx, repo, "push", remote, branch)
	return err
}

// BlockedPushURL is the replica's remote.origin.pushurl (see GuardPush): a path that cannot exist, so a plain
// `git push origin` from a cat's worktree fails with this name in the error instead of publishing upstream.
const BlockedPushURL = "/meowstro-blocked/publish-with-the-push_branch-or-open_pr-tool"

// savedPushURL keeps a real origin pushurl the replica had before GuardPush replaced it.
const savedPushURL = "meowstro.pushurl"

// GuardPush makes origin in the bare replica repo (and so in every worktree linked to it) refuse pushes:
// remote.origin.pushurl becomes BlockedPushURL. Fetching is unaffected; the node's own push paths use
// PushURL explicitly. A pre-existing real pushurl is kept under meowstro.pushurl. No-op without an origin.
func GuardPush(ctx context.Context, repo string) error {
	if _, err := Run(ctx, repo, "config", "--get", "remote.origin.url"); err != nil {
		return nil
	}
	// the same moments also migrate an old mirror refspec, so a plain `git fetch origin` in a worktree is safe
	if err := EnsureFetchRefspec(ctx, repo); err != nil {
		return err
	}
	cur, _ := Run(ctx, repo, "config", "--get-all", "remote.origin.pushurl")
	if cur == BlockedPushURL {
		return nil
	}
	if cur != "" && !strings.Contains(cur, "\n") {
		if _, err := Run(ctx, repo, "config", savedPushURL, cur); err != nil {
			return err
		}
	}
	_, err := Run(ctx, repo, "config", "--replace-all", "remote.origin.pushurl", BlockedPushURL)
	return err
}

// PushURL is where the node publishes origin's branches: the pushurl GuardPush saved, else origin's fetch URL.
// dir is the replica or any worktree linked to it.
func PushURL(ctx context.Context, dir string) (string, error) {
	if u, err := Run(ctx, dir, "config", "--get", savedPushURL); err == nil && u != "" {
		return u, nil
	}
	u, err := Run(ctx, dir, "config", "--get", "remote.origin.url")
	if err != nil || u == "" {
		return "", errors.New("no origin remote")
	}
	return u, nil
}

// PushOrigin pushes refspecs (plus flags such as --force-with-lease) to origin's real URL, bypassing the
// pushurl guard. With track it records branch's upstream as origin/<branch>, like `push -u origin`, without
// naming the URL in the branch config (so a later plain `git push` still meets the guard).
func PushOrigin(ctx context.Context, dir string, track string, args ...string) error {
	u, err := PushURL(ctx, dir)
	if err != nil {
		return err
	}
	var flags, specs []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			specs = append(specs, a)
		}
	}
	if _, err := Run(ctx, dir, append(append(append([]string{"push"}, flags...), u), specs...)...); err != nil {
		return err
	}
	if track != "" {
		Run(ctx, dir, "config", "branch."+track+".remote", "origin")
		Run(ctx, dir, "config", "branch."+track+".merge", "refs/heads/"+track)
	}
	return nil
}
