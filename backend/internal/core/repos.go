package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/dirname"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Project repos (docs/sync.md "Stage 3 plan"): the project rows sync as shared data; the git repo itself moves as a
// git bundle. A node without a replica of a project clones it from a peer that has one; replicas of projects
// without an upstream are refreshed fast-forward only.

// MaxRepoBundleBytes caps what one repo bundle may weigh.
const MaxRepoBundleBytes = 1 << 30

// ErrNoBundle: the caller already has everything (HTTP 204).
var ErrNoBundle = errors.New("nothing new")

func (m *Manager) localRepo(ctx context.Context, projectID string) (string, error) {
	p, err := m.DB.GetProject(ctx, projectID)
	if err != nil {
		return "", err
	}
	for _, r := range p.Replicas {
		if r.NodeID == m.NodeID && r.RepoPath != "" {
			return r.RepoPath, nil
		}
	}
	return "", store.ErrNotFound
}

// RepoBundle builds a bundle of the project's branches and tags in this node's replica, minus what the caller holds.
// The caller removes the returned file. ErrNoBundle = nothing new; store.ErrNotFound = no replica here.
func (m *Manager) RepoBundle(ctx context.Context, projectID string, have []string) (string, error) {
	repo, err := m.localRepo(ctx, projectID)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "meowstro-repo-*.bundle")
	if err != nil {
		return "", err
	}
	f.Close()
	args := []string{"bundle", "create", f.Name(), "--branches", "--tags"}
	for _, h := range have {
		if !shaRE.MatchString(h) {
			continue
		}
		if _, err := gitx.Run(ctx, repo, "cat-file", "-e", h+"^{commit}"); err == nil {
			args = append(args, "^"+h)
		}
	}
	if _, err := gitx.Run(ctx, repo, args...); err != nil {
		os.Remove(f.Name())
		if strings.Contains(err.Error(), "empty bundle") {
			return "", ErrNoBundle
		}
		return "", err
	}
	if st, err := os.Stat(f.Name()); err == nil && st.Size() > MaxRepoBundleBytes {
		os.Remove(f.Name())
		return "", ErrBundleTooLarge
	}
	return f.Name(), nil
}

// headShas are the branch tips of a repo (what we already hold, for the peer's exclusions).
func headShas(ctx context.Context, repo string) []string {
	out, err := gitx.Run(ctx, repo, "for-each-ref", "--format=%(objectname)", "refs/heads", "refs/tags")
	if err != nil {
		return nil
	}
	var shas []string
	for _, l := range strings.Fields(out) {
		shas = append(shas, l)
	}
	if len(shas) > 200 {
		shas = shas[:200]
	}
	return shas
}

// downloadBundle fetches the peer's bundle of a project to a temp file ("" = nothing new).
func (m *Manager) downloadBundle(ctx context.Context, n store.Node, projectID string, have []string) (string, error) {
	path := "/mesh/repo/" + url.PathEscape(projectID) + "/bundle"
	if len(have) > 0 {
		path += "?have=" + url.QueryEscape(strings.Join(have, ","))
	}
	resp, err := m.peerReq(ctx, n, "GET", path, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 204:
		return "", nil
	case 200:
	default:
		return "", fmt.Errorf("%s answered %s to the repo bundle request", n.Name, resp.Status)
	}
	f, err := os.CreateTemp("", "meowstro-repo-*.bundle")
	if err != nil {
		return "", err
	}
	if n, err := io.Copy(f, io.LimitReader(resp.Body, MaxRepoBundleBytes+1)); err != nil || n > MaxRepoBundleBytes {
		f.Close()
		os.Remove(f.Name())
		return "", errors.New("repo bundle unreadable or too large")
	}
	f.Close()
	return f.Name(), nil
}

// syncRepos clones the projects this node has no replica of from the peer, and refreshes the replicas that follow it.
func (m *Manager) syncRepos(ctx context.Context, n store.Node) {
	ps, err := m.DB.ListProjects(ctx)
	if err != nil {
		return
	}
	for _, p := range ps {
		var mine, theirs bool
		for _, r := range p.Replicas {
			if r.NodeID == m.NodeID && r.RepoPath != "" {
				mine = true
			}
			if r.NodeID == n.ID {
				theirs = true
			}
		}
		if !theirs || ctx.Err() != nil {
			continue
		}
		var err error
		switch {
		case !mine:
			err = m.cloneReplica(ctx, n, p)
		case p.UpstreamKind == "none":
			err = m.refreshReplica(ctx, n, p)
		}
		if err != nil {
			slog.Warn("repo sync", "project", p.Name, "peer", n.Name, "err", err)
			m.sy.mu.Lock()
			if m.sy.repoErr == nil {
				m.sy.repoErr = map[string]string{}
			}
			m.sy.repoErr[p.ID] = err.Error()
			m.sy.mu.Unlock()
		} else {
			m.sy.mu.Lock()
			delete(m.sy.repoErr, p.ID)
			m.sy.mu.Unlock()
		}
	}
}

// cloneReplica creates this node's bare replica of a project from a peer's bundle.
func (m *Manager) cloneReplica(ctx context.Context, n store.Node, p store.Project) error {
	bundle, err := m.downloadBundle(ctx, n, p.ID, nil)
	if err != nil {
		return err
	}
	if bundle == "" {
		return errors.New("the peer's repo is empty")
	}
	defer os.Remove(bundle)
	repo, err := dirname.Claim(filepath.Join(m.Cfg.DataDir, "repos"), DirName(p.Name), ".git")
	if err != nil {
		return err
	}
	fail := func(err error) error { os.RemoveAll(repo); return err }
	branch := p.DefaultBranch
	if branch == "" {
		branch = "main"
	}
	if _, err := gitx.Run(ctx, repo, "init", "--bare", "-b", branch); err != nil {
		return fail(err)
	}
	if _, err := gitx.Run(ctx, repo, "fetch", bundle, "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"); err != nil {
		return fail(err)
	}
	if p.UpstreamURL != "" { // pushing and `SyncProject` keep working with this node's own credentials
		gitx.Run(ctx, repo, "remote", "add", "origin", p.UpstreamURL)
		gitx.Run(ctx, repo, "config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
		gitx.GuardPush(ctx, repo)
	}
	if err := m.DB.SetReplica(ctx, p.ID, m.NodeID, repo, false); err != nil {
		return fail(err)
	}
	if np, err := m.DB.GetProject(ctx, p.ID); err == nil {
		m.Bus.Publish("project.updated", "", np.ID, np)
	}
	slog.Info("repo replica cloned", "project", p.Name, "from", n.Name)
	return nil
}

// refreshReplica brings the peer's new commits into this node's replica: they are fetched into
// refs/meowstro/peer/<node>/ and a local branch only moves forward (a diverged branch is left alone).
func (m *Manager) refreshReplica(ctx context.Context, n store.Node, p store.Project) error {
	repo, err := m.localRepo(ctx, p.ID)
	if err != nil {
		return err
	}
	bundle, err := m.downloadBundle(ctx, n, p.ID, headShas(ctx, repo))
	if err != nil || bundle == "" {
		return err
	}
	defer os.Remove(bundle)
	ns := "refs/meowstro/peer/" + n.ID + "/"
	if _, err := gitx.Run(ctx, repo, "fetch", bundle, "+refs/heads/*:"+ns+"*", "+refs/tags/*:refs/tags/*"); err != nil {
		return err
	}
	out, err := gitx.Run(ctx, repo, "for-each-ref", "--format=%(refname) %(objectname)", ns)
	if err != nil {
		return err
	}
	var diverged []string
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		branch := strings.TrimPrefix(f[0], ns)
		local := "refs/heads/" + branch
		cur, cerr := gitx.Run(ctx, repo, "rev-parse", "--verify", "-q", local)
		if cerr != nil { // new branch
			gitx.Run(ctx, repo, "update-ref", local, f[1])
			continue
		}
		if cur == f[1] {
			continue
		}
		if _, err := gitx.Run(ctx, repo, "merge-base", "--is-ancestor", cur, f[1]); err == nil {
			gitx.Run(ctx, repo, "update-ref", local, f[1], cur)
		} else if _, err := gitx.Run(ctx, repo, "merge-base", "--is-ancestor", f[1], cur); err != nil {
			diverged = append(diverged, branch)
		}
	}
	m.sy.mu.Lock()
	if m.sy.diverged == nil {
		m.sy.diverged = map[string][]string{}
	}
	if len(diverged) > 0 {
		m.sy.diverged[p.ID] = diverged
	} else {
		delete(m.sy.diverged, p.ID)
	}
	m.sy.mu.Unlock()
	m.DB.SetReplica(ctx, p.ID, m.NodeID, repo, false)
	return nil
}

var _ = time.Second
