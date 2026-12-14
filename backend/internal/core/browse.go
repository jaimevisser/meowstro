package core

import (
	"context"
	"errors"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// browseRepo returns the project's replica path on this node and the ref to read (default: the default branch).
func (m *Manager) browseRepo(ctx context.Context, projectID, ref string) (repo, resolved string, err error) {
	proj, err := m.DB.GetProject(ctx, projectID)
	if err != nil {
		return "", "", err
	}
	for _, r := range proj.Replicas {
		if r.NodeID == m.NodeID {
			repo = r.RepoPath
		}
	}
	if repo == "" {
		return "", "", badf("project %q has no replica on this node", proj.Name)
	}
	if ref == "" {
		ref = gitx.DefaultBranch(ctx, repo)
	}
	return repo, ref, nil
}

func browseErr(err error) error {
	switch {
	case errors.Is(err, gitx.ErrBadInput):
		return badf("%v", err)
	case errors.Is(err, gitx.ErrNoSuchObject):
		return store.ErrNotFound
	}
	return err
}

// ProjectTreeResult is the result of ProjectTree.
type ProjectTreeResult struct {
	Ref     string           `json:"ref"`
	Path    string           `json:"path"`
	Entries []gitx.TreeEntry `json:"entries"`
}

// ProjectTree lists one directory level of the project's replica.
func (m *Manager) ProjectTree(ctx context.Context, projectID, ref, path string) (ProjectTreeResult, error) {
	repo, ref, err := m.browseRepo(ctx, projectID, ref)
	if err != nil {
		return ProjectTreeResult{}, err
	}
	clean, err := gitx.CleanPath(path)
	if err != nil {
		return ProjectTreeResult{}, browseErr(err)
	}
	es, err := gitx.ListTree(ctx, repo, ref, clean)
	if err != nil {
		return ProjectTreeResult{}, browseErr(err)
	}
	return ProjectTreeResult{Ref: ref, Path: clean, Entries: es}, nil
}

// ProjectFile reads a file from the project's replica.
func (m *Manager) ProjectFile(ctx context.Context, projectID, ref, path string) (gitx.FileContent, error) {
	repo, ref, err := m.browseRepo(ctx, projectID, ref)
	if err != nil {
		return gitx.FileContent{}, err
	}
	fc, err := gitx.ReadFile(ctx, repo, ref, path)
	return fc, browseErr(err)
}

// ProjectGraphResult is the result of ProjectGraph.
type ProjectGraphResult struct {
	DefaultBranch string             `json:"default_branch"`
	Head          string             `json:"head"`
	Commits       []gitx.GraphCommit `json:"commits"`
}

// ProjectGraph returns the commit graph of all branches and tags.
func (m *Manager) ProjectGraph(ctx context.Context, projectID string, limit int) (ProjectGraphResult, error) {
	repo, _, err := m.browseRepo(ctx, projectID, "HEAD")
	if err != nil {
		return ProjectGraphResult{}, err
	}
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 1000)
	cs, err := gitx.Graph(ctx, repo, limit)
	if err != nil {
		return ProjectGraphResult{}, err
	}
	proj, _ := m.DB.GetProject(ctx, projectID)
	head, _ := gitx.Run(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD")
	def := proj.DefaultBranch
	if def == "" {
		def = gitx.DefaultBranch(ctx, repo)
	}
	return ProjectGraphResult{DefaultBranch: def, Head: head, Commits: cs}, nil
}

// ProjectRefsResult is the result of ProjectRefs.
type ProjectRefsResult struct {
	DefaultBranch string         `json:"default_branch"`
	Head          string         `json:"head"`
	Branches      []gitx.RefInfo `json:"branches"`
	Tags          []gitx.RefInfo `json:"tags"`
}

func (m *Manager) defaultBranchOf(ctx context.Context, projectID, repo string) string {
	if proj, err := m.DB.GetProject(ctx, projectID); err == nil && proj.DefaultBranch != "" {
		return proj.DefaultBranch
	}
	return gitx.DefaultBranch(ctx, repo)
}

// ProjectRefs lists all branches and tags of the project's replica.
func (m *Manager) ProjectRefs(ctx context.Context, projectID string) (ProjectRefsResult, error) {
	repo, _, err := m.browseRepo(ctx, projectID, "HEAD")
	if err != nil {
		return ProjectRefsResult{}, err
	}
	def := m.defaultBranchOf(ctx, projectID, repo)
	bs, ts, err := gitx.ListRefs(ctx, repo, def)
	if err != nil {
		return ProjectRefsResult{}, err
	}
	head, _ := gitx.Run(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD")
	return ProjectRefsResult{DefaultBranch: def, Head: head, Branches: bs, Tags: ts}, nil
}

// ProjectCommit returns one commit with its changed files.
func (m *Manager) ProjectCommit(ctx context.Context, projectID, sha string) (gitx.CommitDetail, error) {
	repo, _, err := m.browseRepo(ctx, projectID, "HEAD")
	if err != nil {
		return gitx.CommitDetail{}, err
	}
	cd, err := gitx.ShowCommit(ctx, repo, sha)
	return cd, browseErr(err)
}

// ProjectCommitDiffResult is the result of ProjectCommitDiff.
type ProjectCommitDiffResult struct {
	Path      string `json:"path"`
	Unified   string `json:"unified"`
	Truncated bool   `json:"truncated"`
}

// ProjectCommitDiff returns the unified diff of a commit against its first parent.
func (m *Manager) ProjectCommitDiff(ctx context.Context, projectID, sha, path string) (ProjectCommitDiffResult, error) {
	repo, _, err := m.browseRepo(ctx, projectID, "HEAD")
	if err != nil {
		return ProjectCommitDiffResult{}, err
	}
	u, trunc, err := gitx.DiffCommit(ctx, repo, sha, path)
	return ProjectCommitDiffResult{Path: path, Unified: u, Truncated: trunc}, browseErr(err)
}

// ProjectSearchResult is the result of ProjectSearch.
type ProjectSearchResult struct {
	Mode      string           `json:"mode"`
	Ref       string           `json:"ref"`
	Q         string           `json:"q"`
	Truncated bool             `json:"truncated"`
	Results   []gitx.SearchHit `json:"results"`
}

// ProjectSearch searches file names or file contents of the project's replica at ref.
func (m *Manager) ProjectSearch(ctx context.Context, projectID, ref, q, mode string, limit int) (ProjectSearchResult, error) {
	q = strings.TrimSpace(q)
	if q == "" || len(q) > 200 {
		return ProjectSearchResult{}, badf("q must be 1-200 characters")
	}
	if mode == "" {
		mode = "files"
	}
	if mode != "files" && mode != "content" {
		return ProjectSearchResult{}, badf("mode must be files or content")
	}
	repo, ref, err := m.browseRepo(ctx, projectID, ref)
	if err != nil {
		return ProjectSearchResult{}, err
	}
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 500)
	var hits []gitx.SearchHit
	var trunc bool
	if mode == "files" {
		hits, trunc, err = gitx.SearchFiles(ctx, repo, ref, q, limit)
	} else {
		hits, trunc, err = gitx.SearchContent(ctx, repo, ref, q, limit)
	}
	if err != nil {
		return ProjectSearchResult{}, browseErr(err)
	}
	return ProjectSearchResult{Mode: mode, Ref: ref, Q: q, Truncated: trunc, Results: hits}, nil
}
