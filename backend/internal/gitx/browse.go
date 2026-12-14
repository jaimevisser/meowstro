package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrBadInput marks an invalid ref or path (the caller's fault).
var ErrBadInput = errors.New("invalid ref or path")

// ErrNoSuchObject marks a ref/path that does not exist in the repository.
var ErrNoSuchObject = errors.New("no such ref or path")

// MaxFileBytes caps the content ReadFile returns.
const MaxFileBytes = 512 * 1024

// TreeEntry is one entry of a directory in a git tree.
type TreeEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"` // dir | file | symlink | submodule
	Size int64  `json:"size"`
}

// FileContent is a blob read from a git tree.
type FileContent struct {
	Ref       string `json:"ref"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	Content   string `json:"content"`
}

// GraphRef labels a commit with a branch or tag.
type GraphRef struct {
	Name string `json:"name"`
	Type string `json:"type"` // branch | tag
}

// GraphCommit is a commit in the history graph.
type GraphCommit struct {
	ID      string     `json:"id"`
	Short   string     `json:"short"`
	Parents []string   `json:"parents"`
	Author  string     `json:"author"`
	Time    int64      `json:"time"` // unix ms
	Subject string     `json:"subject"`
	Refs    []GraphRef `json:"refs"`
}

// CleanPath normalises a repo-relative path ("" = root) and rejects anything that could escape or confuse git.
func CleanPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if strings.ContainsAny(p, "\x00\n\r") {
		return "", ErrBadInput
	}
	if p == "" {
		return "", nil
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrBadInput
		}
	}
	return p, nil
}

func checkRef(ref string) error {
	if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\x00\n\r :") {
		return ErrBadInput
	}
	return nil
}

func noObject(err error) error {
	if err == nil {
		return nil
	}
	m := err.Error()
	if strings.Contains(m, "Not a valid object name") || strings.Contains(m, "invalid object name") || strings.Contains(m, "not a tree object") || strings.Contains(m, "does not exist") ||
		strings.Contains(m, "unknown revision") || strings.Contains(m, "bad revision") || strings.Contains(m, "exists on disk, but not in") {
		return ErrNoSuchObject
	}
	return err
}

// ListTree lists one directory level of ref in the bare repo.
func ListTree(ctx context.Context, repo, ref, path string) ([]TreeEntry, error) {
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	path, err := CleanPath(path)
	if err != nil {
		return nil, err
	}
	spec := ref
	if path != "" {
		spec = ref + ":" + path
	}
	out, err := rawGit(ctx, repo, "ls-tree", "-z", "-l", spec)
	if err != nil {
		return nil, noObject(err)
	}
	res := []TreeEntry{}
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		meta, name, ok := strings.Cut(rec, "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta) // mode type object size
		if len(f) < 4 {
			continue
		}
		e := TreeEntry{Name: name, Path: name}
		if path != "" {
			e.Path = path + "/" + name
		}
		switch {
		case f[1] == "tree":
			e.Type = "dir"
		case f[1] == "commit":
			e.Type = "submodule"
		case f[0] == "120000":
			e.Type = "symlink"
		default:
			e.Type = "file"
		}
		if n, err := strconv.ParseInt(f[3], 10, 64); err == nil && e.Type != "dir" {
			e.Size = n
		}
		res = append(res, e)
	}
	sort.SliceStable(res, func(i, j int) bool {
		di, dj := res[i].Type == "dir", res[j].Type == "dir"
		if di != dj {
			return di
		}
		return res[i].Name < res[j].Name
	})
	return res, nil
}

// ReadFile reads a blob (up to MaxFileBytes) from ref in the bare repo.
func ReadFile(ctx context.Context, repo, ref, path string) (FileContent, error) {
	fc := FileContent{Ref: ref}
	if err := checkRef(ref); err != nil {
		return fc, err
	}
	path, err := CleanPath(path)
	if err != nil || path == "" {
		return fc, ErrBadInput
	}
	fc.Path = path
	spec := ref + ":" + path
	typ, err := rawGit(ctx, repo, "cat-file", "-t", spec)
	if err != nil {
		return fc, noObject(err)
	}
	if strings.TrimSpace(string(typ)) != "blob" {
		return fc, fmt.Errorf("%w: %s is not a file", ErrBadInput, path)
	}
	sz, err := rawGit(ctx, repo, "cat-file", "-s", spec)
	if err != nil {
		return fc, noObject(err)
	}
	fc.Size, _ = strconv.ParseInt(strings.TrimSpace(string(sz)), 10, 64)

	cmd := exec.CommandContext(ctx, "git", "cat-file", "blob", spec)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return fc, err
	}
	if err := cmd.Start(); err != nil {
		return fc, err
	}
	buf, rerr := io.ReadAll(io.LimitReader(pipe, MaxFileBytes))
	if fc.Size > MaxFileBytes {
		fc.Truncated = true
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	if rerr != nil {
		return fc, rerr
	}
	if bytes.IndexByte(buf[:min(len(buf), 8000)], 0) >= 0 {
		fc.Binary = true
		return fc, nil
	}
	if fc.Truncated {
		// don't end in the middle of a multi-byte character
		for len(buf) > 0 && !utf8.Valid(buf) && len(buf) > MaxFileBytes-4 {
			buf = buf[:len(buf)-1]
		}
	}
	if !utf8.Valid(buf) {
		fc.Binary = true
		return fc, nil
	}
	fc.Content = string(buf)
	return fc, nil
}

// Graph returns up to limit commits of all branches and tags, newest first in topological order.
func Graph(ctx context.Context, repo string, limit int) ([]GraphCommit, error) {
	const us, rs = "\x1f", "\x1e"
	out, err := rawGit(ctx, repo, "log", "--branches", "--tags", "--topo-order", "--decorate=short",
		"-n", strconv.Itoa(limit), "--format=%H"+us+"%P"+us+"%an"+us+"%ct"+us+"%s"+us+"%D"+rs)
	if err != nil {
		return nil, err
	}
	res := []GraphCommit{}
	for _, rec := range strings.Split(string(out), rs) {
		rec = strings.Trim(rec, "\n")
		if rec == "" {
			continue
		}
		f := strings.Split(rec, us)
		if len(f) < 6 {
			continue
		}
		c := GraphCommit{ID: f[0], Short: f[0][:min(len(f[0]), 7)], Parents: strings.Fields(f[1]), Author: f[2], Subject: f[4], Refs: []GraphRef{}}
		if ct, err := strconv.ParseInt(f[3], 10, 64); err == nil {
			c.Time = ct * 1000
		}
		for _, d := range strings.Split(f[5], ", ") {
			d = strings.TrimSpace(d)
			switch {
			case d == "" || d == "HEAD":
			case strings.HasPrefix(d, "tag: "):
				c.Refs = append(c.Refs, GraphRef{Name: strings.TrimPrefix(d, "tag: "), Type: "tag"})
			case strings.HasPrefix(d, "HEAD -> "):
				c.Refs = append(c.Refs, GraphRef{Name: strings.TrimPrefix(d, "HEAD -> "), Type: "branch"})
			default:
				c.Refs = append(c.Refs, GraphRef{Name: d, Type: "branch"})
			}
		}
		res = append(res, c)
	}
	return res, nil
}

// rawGit runs git in dir and returns stdout untrimmed.
func rawGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}
