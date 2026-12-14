package core

import (
	"context"
	"errors"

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
