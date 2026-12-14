package gitx

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MaxDiffBytes caps the diff DiffCommit returns.
const MaxDiffBytes = 1 << 20

var shaRe = regexp.MustCompile(`^[0-9a-fA-F]{4,40}$`)

// RefInfo is a branch or tag with the commit it points at.
type RefInfo struct {
	Name    string `json:"name"`
	SHA     string `json:"sha"`
	Time    int64  `json:"time"` // unix ms
	Default bool   `json:"default,omitempty"`
}

// ListRefs returns the branches (default first, then newest tip first) and tags (newest first).
func ListRefs(ctx context.Context, repo, defaultBranch string) (branches, tags []RefInfo, err error) {
	const us = "\x1f"
	out, err := rawGit(ctx, repo, "for-each-ref", "--format=%(refname)"+us+"%(objectname)"+us+"%(*objectname)"+us+"%(creatordate:unix)", "refs/heads", "refs/tags")
	if err != nil {
		return nil, nil, err
	}
	branches, tags = []RefInfo{}, []RefInfo{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(line, us)
		if len(f) < 4 {
			continue
		}
		ri := RefInfo{SHA: f[1]}
		if f[2] != "" {
			ri.SHA = f[2]
		}
		if t, err := strconv.ParseInt(f[3], 10, 64); err == nil {
			ri.Time = t * 1000
		}
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			ri.Name = strings.TrimPrefix(f[0], "refs/heads/")
			ri.Default = ri.Name == defaultBranch
			branches = append(branches, ri)
		case strings.HasPrefix(f[0], "refs/tags/"):
			ri.Name = strings.TrimPrefix(f[0], "refs/tags/")
			tags = append(tags, ri)
		}
	}
	sort.SliceStable(branches, func(i, j int) bool {
		if branches[i].Default != branches[j].Default {
			return branches[i].Default
		}
		return branches[i].Time > branches[j].Time
	})
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Time > tags[j].Time })
	return branches, tags, nil
}

// CommitFile is one changed file of a commit.
type CommitFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"` // A | M | D | T
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary"`
}

// CommitDetail is a commit with its message and changed files.
type CommitDetail struct {
	ID      string       `json:"id"`
	Short   string       `json:"short"`
	Parents []string     `json:"parents"`
	Author  string       `json:"author"`
	Time    int64        `json:"time"` // unix ms
	Subject string       `json:"subject"`
	Body    string       `json:"body"`
	Files   []CommitFile `json:"files"`
}

// resolveCommit validates sha and returns the full id plus the diff base (first parent, or the empty tree).
func resolveCommit(ctx context.Context, repo, sha string) (id, base string, parents []string, err error) {
	if !shaRe.MatchString(sha) {
		return "", "", nil, ErrBadInput
	}
	out, err := rawGit(ctx, repo, "rev-parse", "--verify", "--quiet", sha+"^{commit}")
	if err != nil {
		return "", "", nil, ErrNoSuchObject
	}
	id = strings.TrimSpace(string(out))
	pout, err := rawGit(ctx, repo, "show", "-s", "--format=%P", id)
	if err != nil {
		return "", "", nil, err
	}
	parents = strings.Fields(string(pout))
	base = emptyTree
	if len(parents) > 0 {
		base = parents[0]
	}
	return id, base, parents, nil
}

// ShowCommit returns a commit's metadata and its changed files (against the first parent).
func ShowCommit(ctx context.Context, repo, sha string) (CommitDetail, error) {
	id, base, parents, err := resolveCommit(ctx, repo, sha)
	if err != nil {
		return CommitDetail{}, err
	}
	const us = "\x1f"
	out, err := rawGit(ctx, repo, "show", "-s", "--format=%an"+us+"%ct"+us+"%s"+us+"%b", id)
	if err != nil {
		return CommitDetail{}, err
	}
	f := strings.SplitN(string(out), us, 4)
	for len(f) < 4 {
		f = append(f, "")
	}
	cd := CommitDetail{ID: id, Short: id[:7], Parents: parents, Author: f[0], Subject: f[2], Body: strings.TrimSpace(f[3]), Files: []CommitFile{}}
	if cd.Parents == nil {
		cd.Parents = []string{}
	}
	if t, err := strconv.ParseInt(f[1], 10, 64); err == nil {
		cd.Time = t * 1000
	}
	ns, err := rawGit(ctx, repo, "diff", "--no-renames", "--name-status", "-z", base, id)
	if err != nil {
		return cd, err
	}
	stat, err := rawGit(ctx, repo, "diff", "--no-renames", "--numstat", "-z", base, id)
	if err != nil {
		return cd, err
	}
	counts := map[string]CommitFile{}
	for _, rec := range strings.Split(string(stat), "\x00") {
		p := strings.SplitN(rec, "\t", 3)
		if len(p) < 3 {
			continue
		}
		cf := CommitFile{Path: p[2]}
		if p[0] == "-" {
			cf.Binary = true
		} else {
			cf.Added, _ = strconv.Atoi(p[0])
			cf.Removed, _ = strconv.Atoi(p[1])
		}
		counts[p[2]] = cf
	}
	toks := strings.Split(string(ns), "\x00")
	for i := 0; i+1 < len(toks); i += 2 {
		cf := counts[toks[i+1]]
		cf.Path, cf.Status = toks[i+1], toks[i]
		cd.Files = append(cd.Files, cf)
	}
	return cd, nil
}

// DiffCommit returns the unified diff of a commit against its first parent, cut at MaxDiffBytes.
func DiffCommit(ctx context.Context, repo, sha, path string) (unified string, truncated bool, err error) {
	id, base, _, err := resolveCommit(ctx, repo, sha)
	if err != nil {
		return "", false, err
	}
	args := []string{"diff", "--no-renames", "--no-color", base, id}
	if path != "" {
		if path, err = CleanPath(path); err != nil {
			return "", false, err
		}
		args = append(args, "--", path)
	}
	out, err := rawGit(ctx, repo, args...)
	if err != nil {
		return "", false, err
	}
	if len(out) > MaxDiffBytes {
		out, truncated = out[:MaxDiffBytes], true
	}
	return strings.TrimRight(string(out), "\n"), truncated, nil
}

// SearchHit is a search result: a path, plus line and text for content matches.
type SearchHit struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
}

// SearchFiles finds paths containing q (case-insensitive) at ref; best matches first.
func SearchFiles(ctx context.Context, repo, ref, q string, limit int) (hits []SearchHit, truncated bool, err error) {
	if err := checkRef(ref); err != nil {
		return nil, false, err
	}
	out, err := rawGit(ctx, repo, "ls-tree", "-r", "-z", "--name-only", ref)
	if err != nil {
		return nil, false, noObject(err)
	}
	lq := strings.ToLower(q)
	type scored struct {
		path  string
		score int
	}
	var found []scored
	for _, p := range strings.Split(string(out), "\x00") {
		lp := strings.ToLower(p)
		if p == "" || !strings.Contains(lp, lq) {
			continue
		}
		score := 1
		if i := strings.LastIndex(lp, "/"); strings.Contains(lp[i+1:], lq) {
			score = 0 // the file name itself matches
		}
		found = append(found, scored{p, score})
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].score != found[j].score {
			return found[i].score < found[j].score
		}
		if len(found[i].path) != len(found[j].path) {
			return len(found[i].path) < len(found[j].path)
		}
		return found[i].path < found[j].path
	})
	if len(found) > limit {
		found, truncated = found[:limit], true
	}
	hits = []SearchHit{}
	for _, f := range found {
		hits = append(hits, SearchHit{Path: f.path})
	}
	return hits, truncated, nil
}

// SearchContent greps text files at ref for the fixed string q (case-insensitive).
func SearchContent(ctx context.Context, repo, ref, q string, limit int) (hits []SearchHit, truncated bool, err error) {
	if err := checkRef(ref); err != nil {
		return nil, false, err
	}
	if _, err := rawGit(ctx, repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
		return nil, false, ErrNoSuchObject
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", "grep", "-n", "-I", "-i", "-F", "-z", "--no-color", "-e", q, ref, "--")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var errb bytes.Buffer
	cmd.Stderr = &errb
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	hits = []SearchHit{}
	r := bufio.NewReaderSize(pipe, 64*1024)
	prefix := ref + ":"
	for {
		name, e1 := r.ReadString(0)
		if e1 != nil {
			break
		}
		ln, e2 := r.ReadString(0)
		if e2 != nil {
			break
		}
		text, _ := r.ReadString('\n') // a long line may arrive in pieces of the buffer; ReadString handles that
		if len(hits) >= limit {
			truncated = true
			break
		}
		text = strings.TrimRight(text, "\r\n")
		if len(text) > 300 {
			text = strings.ToValidUTF8(text[:300], "") + "…"
		}
		n, _ := strconv.Atoi(strings.TrimSuffix(ln, "\x00"))
		hits = append(hits, SearchHit{Path: strings.TrimPrefix(strings.TrimSuffix(name, "\x00"), prefix), Line: n, Text: text})
	}
	cancel()
	werr := cmd.Wait()
	if !truncated && werr != nil {
		var ee *exec.ExitError
		if errors.As(werr, &ee) && ee.ExitCode() == 1 { // no matches
			return hits, false, nil
		}
		if len(hits) == 0 {
			return nil, false, noObject(fmt.Errorf("git grep: %w: %s", werr, strings.TrimSpace(errb.String())))
		}
	}
	return hits, truncated, nil
}
