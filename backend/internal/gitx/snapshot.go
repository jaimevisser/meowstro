package gitx

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SecretExcludes are the pathspecs a placed task's snapshot never contains (docs/work-nodes.md W-B): environment
// files, keys, credentials and the provider homes a cat's worktree might hold.
var SecretExcludes = []string{
	"**/.env", "**/.env.*", "**/*.pem", "**/*.key", "**/id_rsa*", "**/id_ed25519*", "**/id_ecdsa*", "**/id_dsa*",
	"**/.git-credentials", "**/.netrc", "**/.npmrc", "**/.pypirc",
	"**/.claude/**", "**/.codex/**", "**/.gemini/**", "**/.copilot/**", "**/.aws/**", "**/.ssh/**", "**/accounts/**",
}

// Snap is a snapshot of a working tree: a commit on top of Base holding the exact tree.
type Snap struct {
	Commit, Tree, Base string
	Dirty              int // files that differ from Base (edited, deleted, untracked)
}

// SnapRef is the ref that keeps the snapshot commit alive while it is bundled.
func SnapRef(id string) string { return "refs/meowstro/snap/" + id }

// Snapshot records the working tree of dir exactly as it is now, without touching the worktree, its index or its
// branch: a temporary index takes `git add -A` (so .gitignore is respected and deletions are simply absent), minus
// the secret excludes and extra; write-tree and commit-tree on top of HEAD give the snapshot commit, which is
// kept under SnapRef(id).
func Snapshot(ctx context.Context, dir, id string, extra []string) (Snap, error) {
	var s Snap
	base, err := Run(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return s, fmt.Errorf("snapshot needs a commit to sit on: %w", err)
	}
	s.Base = base
	f, err := os.CreateTemp("", "meowstro-snap-index-*")
	if err != nil {
		return s, err
	}
	idx := f.Name()
	f.Close()
	os.Remove(idx) // git creates it
	defer os.Remove(idx)
	defer os.Remove(idx + ".lock")
	ictx := WithEnv(ctx, []string{"GIT_INDEX_FILE=" + idx})
	// Seed the index from HEAD so tracked files stay tracked even when .gitignore now matches them; `add -A` then
	// records edits, deletions and untracked files, and the secret excludes are removed from the result.
	if _, err := Run(ictx, dir, "read-tree", "HEAD"); err != nil {
		return s, err
	}
	var globs []string
	for _, x := range append(append([]string{}, SecretExcludes...), extra...) {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		if !strings.ContainsAny(x, "*?[") {
			x = "**/" + strings.TrimPrefix(strings.TrimSuffix(x, "/"), "/")
			globs = append(globs, x, x+"/**")
			continue
		}
		globs = append(globs, x)
	}
	add := []string{"add", "-A", "--", "."}
	rm := []string{"rm", "-r", "-q", "--cached", "--ignore-unmatch", "--"}
	for _, g := range globs {
		add = append(add, ":(exclude,glob)"+g)
		rm = append(rm, ":(glob)"+g)
	}
	if _, err := Run(ictx, dir, add...); err != nil {
		return s, err
	}
	if _, err := Run(ictx, dir, rm...); err != nil {
		return s, err
	}
	if s.Tree, err = Run(ictx, dir, "write-tree"); err != nil {
		return s, err
	}
	cctx := WithEnv(ctx, []string{"GIT_AUTHOR_NAME=Meowstro", "GIT_AUTHOR_EMAIL=meowstro@localhost", "GIT_COMMITTER_NAME=Meowstro", "GIT_COMMITTER_EMAIL=meowstro@localhost"})
	if s.Commit, err = Run(cctx, dir, "commit-tree", s.Tree, "-p", base, "-m", "meowstro snapshot "+id); err != nil {
		return s, err
	}
	if _, err := Run(ctx, dir, "update-ref", SnapRef(id), s.Commit); err != nil {
		return s, err
	}
	out, err := Run(ctx, dir, "-c", "core.quotepath=off", "diff-tree", "-r", "--name-only", base, s.Commit)
	if err != nil {
		return s, err
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			s.Dirty++
		}
	}
	return s, nil
}

// SnapshotBundle writes the objects of the snapshot that the receiver lacks (everything after Base) into a bundle
// file; the caller removes it.
func SnapshotBundle(ctx context.Context, dir, id, base string) (string, error) {
	f, err := os.CreateTemp("", "meowstro-snap-*.bundle")
	if err != nil {
		return "", err
	}
	f.Close()
	os.Remove(f.Name())
	path := filepath.Clean(f.Name())
	if _, err := Run(ctx, dir, "bundle", "create", path, SnapRef(id), "^"+base); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// DropSnapshot removes the keep-alive ref (the objects are garbage collected later).
func DropSnapshot(ctx context.Context, dir, id string) {
	Run(ctx, dir, "update-ref", "-d", SnapRef(id))
}
