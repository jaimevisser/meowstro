package gitx

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// What is left to review is what the worktree changed since it forked from the default branch (the merge-base of
// HEAD and the branch tip) and that the tip does not already contain. It is computed on the fly from trees, not
// commits, so it shrinks to nothing after a normal merge, a squash merge or a cherry-pick, and keeps counting
// new commits and uncommitted files after a merge.

const pathChunk = 200

// EffectiveChanges lists the files of the worktree that differ from tip among those changed since the merge-base
// of HEAD and tip (committed, uncommitted and untracked). tip is a ref in the worktree's repo (the default
// branch); when it is empty or cannot be resolved (or shares no history), the files differ from fallback instead.
func EffectiveChanges(ctx context.Context, wt, tip, fallback string) ([]File, error) {
	return effectiveChanges(ctx, wt, tip, fallback, false)
}

// UncommittedChanges lists the files of the working tree that differ from HEAD, untracked files included.
func UncommittedChanges(ctx context.Context, wt string) ([]File, error) {
	return Changes(ctx, wt, "HEAD")
}

// CommittedChanges lists what is committed and not merged: the files that differ between the merge-base of
// HEAD and tip and HEAD, minus those whose content tip already has (squash-merge aware). Uncommitted and
// untracked files are ignored. Without a usable tip it is fallback..HEAD.
func CommittedChanges(ctx context.Context, wt, tip, fallback string) ([]File, error) {
	return effectiveChanges(ctx, wt, tip, fallback, true)
}

// UncommittedDiff is the unified diff of the working tree against HEAD (untracked files as added).
func UncommittedDiff(ctx context.Context, wt, path string) (string, error) {
	return Diff(ctx, wt, "HEAD", path)
}

// CommittedDiff is the unified diff of what CommittedChanges lists (or of one path of them).
func CommittedDiff(ctx context.Context, wt, tip, fallback, path string) (string, error) {
	return effectiveDiff(ctx, wt, tip, fallback, path, true)
}

// effectiveChanges implements EffectiveChanges (the right side is the working tree) and, with committedOnly,
// CommittedChanges (the right side is HEAD).
func effectiveChanges(ctx context.Context, wt, tip, fallback string, committedOnly bool) ([]File, error) {
	mb := mergeBaseWith(ctx, wt, tip)
	if mb == "" {
		if committedOnly {
			return changesBetween(ctx, wt, []string{fallback, "HEAD"}, false)
		}
		return Changes(ctx, wt, fallback)
	}
	var cand []File
	var err error
	right := []string{}
	untracked := map[string]bool{}
	if committedOnly {
		right = []string{"HEAD"}
		cand, err = changesBetween(ctx, wt, []string{mb, "HEAD"}, false)
	} else {
		cand, err = Changes(ctx, wt, mb)
		untracked = untrackedSet(ctx, wt)
	}
	if err != nil || len(cand) == 0 {
		return cand, err
	}
	var tracked, loose []string
	for _, f := range cand {
		if untracked[f.Path] {
			loose = append(loose, f.Path)
		} else {
			tracked = append(tracked, f.Path)
		}
	}
	byPath := map[string]File{}
	for i := 0; i < len(tracked); i += pathChunk {
		chunk := tracked[i:min(i+pathChunk, len(tracked))]
		args := append(append([]string{"diff", "--no-renames", "--name-status", tip}, append(right, "--")...), chunk...)
		st, err := Run(ctx, wt, args...)
		if err != nil {
			return nil, err
		}
		for _, l := range strings.Split(st, "\n") {
			if parts := strings.Split(l, "\t"); len(parts) >= 2 {
				byPath[parts[len(parts)-1]] = File{Path: parts[len(parts)-1], Status: parts[0][:1]}
			}
		}
		args = append(append([]string{"diff", "--no-renames", "--numstat", tip}, append(right, "--")...), chunk...)
		ns, err := Run(ctx, wt, args...)
		if err != nil {
			return nil, err
		}
		for _, l := range strings.Split(ns, "\n") {
			if parts := strings.Split(l, "\t"); len(parts) >= 3 {
				f := byPath[parts[2]]
				f.Added, _ = strconv.Atoi(parts[0])
				f.Removed, _ = strconv.Atoi(parts[1])
				byPath[parts[2]] = f
			}
		}
	}
	for _, p := range loose {
		content, err := os.ReadFile(filepath.Join(wt, p))
		if err != nil {
			continue
		}
		status := "A"
		if inTip, err := rawGit(ctx, wt, "cat-file", "blob", tip+":"+p); err == nil {
			if bytes.Equal(inTip, content) {
				continue // the tip already has this exact file
			}
			status = "M"
		}
		n := bytes.Count(content, []byte("\n"))
		if len(content) > 0 && content[len(content)-1] != '\n' {
			n++
		}
		byPath[p] = File{Path: p, Status: status, Added: n}
	}
	out := make([]File, 0, len(byPath))
	for _, f := range cand { // keep the order of the candidates
		if e, ok := byPath[f.Path]; ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// EffectiveDiff is the unified diff against tip of the files EffectiveChanges lists (or of one path of them).
func EffectiveDiff(ctx context.Context, wt, tip, fallback, path string) (string, error) {
	return effectiveDiff(ctx, wt, tip, fallback, path, false)
}

func effectiveDiff(ctx context.Context, wt, tip, fallback, path string, committedOnly bool) (string, error) {
	right := []string{}
	if committedOnly {
		right = []string{"HEAD"}
	}
	if mergeBaseWith(ctx, wt, tip) == "" {
		if committedOnly {
			args := []string{"diff", fallback, "HEAD"}
			if path != "" {
				args = append(args, "--", path)
			}
			return Run(ctx, wt, args...)
		}
		return Diff(ctx, wt, fallback, path)
	}
	files, err := effectiveChanges(ctx, wt, tip, fallback, committedOnly)
	if err != nil {
		return "", err
	}
	untracked := map[string]bool{}
	if !committedOnly {
		untracked = untrackedSet(ctx, wt)
	}
	var out []string
	var tracked []string
	for _, f := range files {
		if path != "" && f.Path != path {
			continue
		}
		if untracked[f.Path] {
			cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--", "/dev/null", f.Path)
			cmd.Dir = wt
			if b, _ := cmd.Output(); len(b) > 0 { // exit 1 just means "differs"
				out = append(out, strings.TrimRight(string(b), "\n"))
			}
		} else {
			tracked = append(tracked, f.Path)
		}
	}
	var parts []string
	for i := 0; i < len(tracked); i += pathChunk {
		chunk := tracked[i:min(i+pathChunk, len(tracked))]
		d, err := Run(ctx, wt, append(append([]string{"diff", "--no-renames", tip}, append(right, "--")...), chunk...)...)
		if err != nil {
			return "", err
		}
		if d != "" {
			parts = append(parts, d)
		}
	}
	return strings.Join(append(parts, out...), "\n"), nil
}

// mergeBaseWith returns the merge-base of HEAD and tip, "" when tip is empty/unresolvable or unrelated.
func mergeBaseWith(ctx context.Context, wt, tip string) string {
	if tip == "" {
		return ""
	}
	if _, err := Run(ctx, wt, "rev-parse", "--verify", "--quiet", tip+"^{commit}"); err != nil {
		return ""
	}
	mb, err := Run(ctx, wt, "merge-base", "HEAD", tip)
	if err != nil {
		return ""
	}
	return mb
}

func untrackedSet(ctx context.Context, wt string) map[string]bool {
	out := map[string]bool{}
	un, _ := Run(ctx, wt, "ls-files", "--others", "--exclude-standard")
	for _, p := range strings.Split(un, "\n") {
		if p != "" {
			out[p] = true
		}
	}
	return out
}

// CapDiff cuts a unified diff to at most limit bytes, on a line boundary, preferring a file boundary ("diff --git"
// line). It returns the (possibly shortened) text, whether it was cut, and the full size in bytes.
func CapDiff(s string, limit int) (string, bool, int) {
	total := len(s)
	if total <= limit {
		return s, false, total
	}
	head := s[:limit]
	if i := strings.LastIndex(head, "\ndiff --git "); i >= 0 {
		return head[:i+1], true, total
	}
	if i := strings.LastIndexByte(head, '\n'); i >= 0 {
		return head[:i+1], true, total
	}
	return "", true, total
}
