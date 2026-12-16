package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// DefaultAttributionEmail is the trailer email used when the node has none configured.
const DefaultAttributionEmail = "noreply@meowstro.app"

// cleanTrailerPart strips characters that could break out of the trailer or the hook script.
func cleanTrailerPart(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '<', '>', '\'', '"', '\\', '`', '$', '\n', '\r', '\t':
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// AttributionTrailer returns "Co-Authored-By: <name> (Meowstro) <email>" with name and email sanitized.
func AttributionTrailer(name, email string) string {
	name = cleanTrailerPart(name)
	if name == "" {
		name = "Cat"
	}
	email = strings.ReplaceAll(cleanTrailerPart(email), " ", "")
	if email == "" {
		email = DefaultAttributionEmail
	}
	return "Co-Authored-By: " + name + " (Meowstro) <" + email + ">"
}

// attributionHook reads the trailer from a file in the worktree's own git dir, so one hook serves
// every worktree of the replica and worktrees without the file (e.g. merge scratch trees) get nothing.
const attributionHook = `#!/bin/sh
# Installed by Meowstro: adds a Co-Authored-By trailer naming the cat. Never fails the commit.
case "$2" in merge|squash) exit 0;; esac
t=$(cat "$(git rev-parse --absolute-git-dir 2>/dev/null)/meowstro-trailer" 2>/dev/null) || exit 0
[ -n "$t" ] || exit 0
grep -q '^[^#[:space:]]' "$1" 2>/dev/null || exit 0
git interpret-trailers --in-place --if-exists addIfDifferent --trailer "$t" "$1" >/dev/null 2>&1
exit 0
`

// InstallAttribution makes commits in the linked worktree wt carry the cat's Co-Authored-By trailer.
// The commit-msg hook lives in <common git dir>/meowstro-hooks, wired by core.hooksPath in the
// node-owned replica's config (the user's checkouts and global git config are untouched); the trailer
// is stored per worktree. Safe to call repeatedly (updates name/email).
func InstallAttribution(ctx context.Context, wt, name, email string) error {
	common, err := Run(ctx, wt, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	gitDir, err := Run(ctx, wt, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	hooks := filepath.Join(common, "meowstro-hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		return err
	}
	hook := filepath.Join(hooks, "commit-msg")
	if old, err := os.ReadFile(hook); err != nil || string(old) != attributionHook {
		if err := os.WriteFile(hook, []byte(attributionHook), 0o755); err != nil {
			return err
		}
	}
	if v, _ := Run(ctx, wt, "config", "--get", "core.hooksPath"); v != hooks {
		if _, err := Run(ctx, wt, "config", "core.hooksPath", hooks); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(gitDir, "meowstro-trailer"), []byte(AttributionTrailer(name, email)+"\n"), 0o644)
}
