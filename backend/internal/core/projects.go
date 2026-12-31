package core

import (
	"context"
	"encoding/json"
	"github.com/jaimevisser/meowstro/backend/internal/dirname"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

var ghRepoRe = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

// GHRepo is a GitHub repository listed through gh.
type GHRepo struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Private     bool   `json:"private"`
	UpdatedAt   string `json:"updated_at"`
}

// ListGitHubRepos lists the user's repositories via `gh`, filtered by q.
func (m *Manager) ListGitHubRepos(ctx context.Context, q string) ([]GHRepo, error) {
	if !has("gh") {
		return nil, badf("gh is not installed on this node")
	}
	out, err := cliCommand(ctx, "gh", "repo", "list", "--limit", "100", "--json", "nameWithOwner,url,description,isPrivate,updatedAt").Output()
	if err != nil {
		return nil, badf("gh repo list failed (is gh logged in?): %v", err)
	}
	var raw []struct {
		NameWithOwner string `json:"nameWithOwner"`
		URL           string `json:"url"`
		Description   string `json:"description"`
		IsPrivate     bool   `json:"isPrivate"`
		UpdatedAt     string `json:"updatedAt"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	res := []GHRepo{}
	q = strings.ToLower(q)
	for _, r := range raw {
		if q == "" || strings.Contains(strings.ToLower(r.NameWithOwner+" "+r.Description), q) {
			u := r.URL
			if u == "" {
				u = "https://github.com/" + r.NameWithOwner
			}
			res = append(res, GHRepo{Name: r.NameWithOwner, URL: u, Description: r.Description, Private: r.IsPrivate, UpdatedAt: r.UpdatedAt})
		}
	}
	return res, nil
}

func ghCloner(ctx context.Context, url, dest string) error {
	if has("gh") && ghRepoRe.MatchString(url) {
		cmd := cliCommand(ctx, "gh", "repo", "clone", url, dest, "--", "--bare")
		if out, err := cmd.CombinedOutput(); err != nil {
			return badf("gh repo clone: %v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil // CloneBare sets the fetch refspec
	}
	if _, err := gitx.Run(ctx, "", "clone", "--bare", url, dest); err != nil {
		return badf("%v", err)
	}
	return nil
}

// CreateProject creates a project and its replica on this node (clone for github/git upstreams, empty repo otherwise).
func (m *Manager) CreateProject(ctx context.Context, name, kind, url string) (store.Project, error) {
	return m.CreateProjectWith(ctx, name, kind, url, "")
}

// CreateProjectWith is CreateProject with an explicit repo credential ("" = auto-match / ambient login).
func (m *Manager) CreateProjectWith(ctx context.Context, name, kind, url, credID string) (store.Project, error) {
	name = strings.TrimSpace(name)
	if kind == "" {
		kind = "none"
	}
	if kind != "none" && kind != "github" && kind != "gitlab" && kind != "git" {
		return store.Project{}, badf("unsupported upstream_kind %q", kind)
	}
	if kind != "none" && url == "" {
		return store.Project{}, badf("upstream_url is required")
	}
	if name == "" && url != "" {
		name = strings.TrimSuffix(filepath.Base(url), ".git")
	}
	if name == "" {
		return store.Project{}, badf("name is required")
	}
	var cid *string
	if credID != "" {
		if _, err := m.DB.GetGitCredential(ctx, credID); err != nil {
			return store.Project{}, badf("unknown git_credential_id")
		}
		cid = &credID
	}
	p, err := m.DB.CreateProject(ctx, store.Project{Name: name, UpstreamKind: kind, UpstreamURL: url, GitCredentialID: cid})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return p, badf("a project named %q already exists", name)
		}
		return p, err
	}
	// The folder is named after the project and fixed from here on: renaming the project later never moves it.
	repo, err := dirname.Claim(filepath.Join(m.Cfg.DataDir, "repos"), DirName(p.Name), ".git")
	if err != nil {
		m.DB.Exec(`DELETE FROM project WHERE id=?`, p.ID)
		return p, err
	}
	if kind == "none" {
		err = gitx.InitBare(ctx, repo, "main")
	} else {
		cl := ghCloner
		gctx := ctx
		if pp, e := m.DB.GetProject(ctx, p.ID); e == nil {
			if c, tok, ok := m.projectCredential(ctx, pp); ok {
				gctx = gitx.WithEnv(ctx, credEnv(c, tok, nil))
				cu := cloneURL(c, url)
				cl = func(ctx context.Context, _, dest string) error { // plain git over https: the helper supplies the token
					if _, err := gitx.Run(ctx, "", "clone", "--bare", cu, dest); err != nil {
						return badf("%v", err)
					}
					return nil
				}
			}
		}
		err = gitx.CloneBare(gctx, url, repo, cl)
	}
	if err != nil {
		m.DB.Exec(`DELETE FROM project WHERE id=?`, p.ID)
		os.RemoveAll(repo)
		return p, err
	}
	if err := gitx.GuardPush(ctx, repo); err != nil {
		slog.Warn("push guard", "repo", repo, "err", err)
	}
	branch := gitx.DefaultBranch(ctx, repo)
	m.DB.UpdateProject(ctx, p.ID, nil, &branch, nil, nil)
	if err := m.DB.SetReplica(ctx, p.ID, m.NodeID, repo, kind == "none"); err != nil {
		return p, err
	}
	p, _ = m.DB.GetProject(ctx, p.ID)
	m.indexProject(ctx, p)
	m.Bus.Publish("project.created", "", p.ID, p)
	return p, nil
}

// projectDir is the folder name of a project on this node (its repo is repos/<name>.git), NoProjectDir without a replica.
func (m *Manager) projectDir(ctx context.Context, projectID string) string {
	if projectID != "" {
		if p, err := m.DB.GetProject(ctx, projectID); err == nil {
			for _, r := range p.Replicas {
				if r.NodeID == m.NodeID && r.RepoPath != "" {
					return projectDirOf(r.RepoPath)
				}
			}
		}
	}
	return NoProjectDir
}

// OpenPR pushes the agent's branch and opens a GitHub PR with gh.
func (m *Manager) OpenPR(ctx context.Context, agentID, title, body string) (string, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return "", err
	}
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return "", err
	}
	proj, err := m.DB.GetProject(ctx, m.ProjectOf(ctx, a))
	if err != nil {
		return "", err
	}
	cred, tok, haveCred := m.projectCredential(ctx, proj)
	if proj.UpstreamKind != "github" && !(proj.UpstreamKind == "gitlab" && haveCred) {
		return "", badf("project has no GitHub or GitLab upstream")
	}
	if _, err := m.CommitAgent(ctx, agentID, "Changes by "+a.Name); err != nil {
		return "", err
	}
	if err := gitx.PushOrigin(m.gitCtx(ctx, proj), wt.Path, wt.Branch, wt.Branch); err != nil {
		return "", err
	}
	if title == "" {
		title = a.Name + ": " + wt.Branch
	}
	if haveCred {
		return m.openPRWithCredential(ctx, cred, tok, proj, wt.Branch, title, body)
	}
	cmd := cliCommand(ctx, "gh", "pr", "create", "--title", title, "--body", body, "--base", proj.DefaultBranch, "--head", wt.Branch)
	cmd.Dir = wt.Path
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", badf("gh pr create: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// SyncProject fetches the project's replica from its upstream (see SyncProjectReport).
func (m *Manager) SyncProject(ctx context.Context, projectID string) error {
	_, err := m.SyncProjectReport(ctx, projectID)
	return err
}

// SyncProjectReport fetches upstream into refs/remotes/origin/* and fast-forwards the local branches that are
// behind; local branches that are ahead or diverged are kept (and logged), none is rewritten or deleted.
func (m *Manager) SyncProjectReport(ctx context.Context, projectID string) (gitx.SyncResult, error) {
	p, err := m.DB.GetProject(ctx, projectID)
	if err != nil {
		return gitx.SyncResult{}, err
	}
	for _, r := range p.Replicas {
		if r.NodeID == m.NodeID {
			res, err := gitx.Fetch(m.gitCtx(ctx, p), r.RepoPath)
			if err != nil {
				return res, err
			}
			if s := res.Summary(); s != "" {
				slog.Info("upstream sync", "project", p.Name, "branches", s)
			}
			gitx.GuardPush(ctx, r.RepoPath)
			return res, m.DB.SetReplica(ctx, projectID, m.NodeID, r.RepoPath, r.IsOrigin)
		}
	}
	return gitx.SyncResult{}, badf("no replica on this node")
}

// migrateFetchRefspecs rewrites the fetch refspec of every replica on this node that still has the old mirror
// refspec (+refs/heads/*:refs/heads/*), which makes a plain `git fetch origin` reset and prune local branches.
// Config only; no ref is touched.
func (m *Manager) migrateFetchRefspecs(ctx context.Context) {
	ps, err := m.DB.ListProjects(ctx)
	if err != nil {
		return
	}
	for _, p := range ps {
		for _, r := range p.Replicas {
			if r.NodeID == m.NodeID && r.RepoPath != "" {
				if err := gitx.EnsureFetchRefspec(ctx, r.RepoPath); err != nil {
					slog.Warn("fetch refspec migration", "repo", r.RepoPath, "err", err)
				}
			}
		}
	}
}
