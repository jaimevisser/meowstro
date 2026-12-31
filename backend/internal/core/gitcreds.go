package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Repo credentials: personal access tokens for GitHub / GitLab hosts (docs/api.md "git-credentials").
// The token is sealed per node (like account tokens) and only ever travels in process env
// (MEOWSTRO_GIT_TOKEN, GH_TOKEN, GITLAB_TOKEN) and request headers; never in URLs, git config, responses or logs.

var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:\d{1,5})?$`)

// GitAPIBase is the REST API root of a host; tests replace it to point at a fake server.
var GitAPIBase = func(kind, host string) string {
	switch {
	case kind == "gitlab":
		return "https://" + host + "/api/v4"
	case host == "github.com":
		return "https://api.github.com"
	}
	return "https://" + host + "/api/v3" // GitHub Enterprise
}

var gitHTTP = &http.Client{Timeout: 20 * time.Second}

func hostName(kind string) string {
	if kind == "gitlab" {
		return "GitLab"
	}
	return "GitHub"
}

// gitAPI performs an authenticated GET/POST against the host and decodes the JSON reply into out.
func gitAPI(ctx context.Context, kind, host, token, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, GitAPIBase(kind, host)+path, rd)
	if err != nil {
		return badf("invalid host %q", host)
	}
	if kind == "gitlab" {
		req.Header.Set("PRIVATE-TOKEN", token)
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := gitHTTP.Do(req)
	if err != nil {
		return badf("could not reach %s: %v", host, errNoURL(err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode/100 != 2 {
		msg := ""
		var e struct {
			Message any `json:"message"`
			Error   any `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil {
			if e.Message != nil {
				msg = fmt.Sprint(e.Message)
			} else if e.Error != nil {
				msg = fmt.Sprint(e.Error)
			}
		}
		switch resp.StatusCode {
		case 401:
			return badf("%s (%s) rejected this token (401 Unauthorized)", hostName(kind), host)
		case 403:
			return badf("%s (%s) refused the request (403 Forbidden): %s", hostName(kind), host, msg)
		}
		return badf("%s (%s) answered %d: %s", hostName(kind), host, resp.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return badf("%s (%s) sent an unexpected reply", hostName(kind), host)
		}
	}
	return nil
}

func errNoURL(err error) error {
	if ue, ok := err.(*url.Error); ok {
		return ue.Err
	}
	return err
}

// validateGitToken asks the host who the token belongs to.
func validateGitToken(ctx context.Context, kind, host, token string) (string, error) {
	var u struct {
		Login    string `json:"login"`
		Username string `json:"username"`
	}
	if err := gitAPI(ctx, kind, host, token, "GET", "/user", nil, &u); err != nil {
		return "", err
	}
	name := u.Login
	if kind == "gitlab" {
		name = u.Username
	}
	if name == "" {
		return "", badf("%s (%s) did not say who this token belongs to", hostName(kind), host)
	}
	return name, nil
}

func (m *Manager) ListGitCredentials(ctx context.Context) ([]store.GitCredential, error) {
	return m.DB.ListGitCredentials(ctx)
}

// AddGitCredential validates the token against its host, then stores the credential and the sealed token.
func (m *Manager) AddGitCredential(ctx context.Context, kind, label, host, token string) (store.GitCredential, error) {
	kind, label, token = strings.TrimSpace(kind), strings.TrimSpace(label), strings.TrimSpace(token)
	if kind != "github" && kind != "gitlab" {
		return store.GitCredential{}, badf("kind must be github or gitlab")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		host = kind + ".com"
	}
	if !hostRe.MatchString(host) {
		return store.GitCredential{}, badf("invalid host %q (use a bare host name like gitlab.example.com)", host)
	}
	if token == "" {
		return store.GitCredential{}, badf("token is required")
	}
	if label == "" {
		label = hostName(kind)
	}
	user, err := validateGitToken(ctx, kind, host, token)
	if err != nil {
		return store.GitCredential{}, err
	}
	ct, err := m.seal([]byte(token))
	if err != nil {
		return store.GitCredential{}, err
	}
	c, err := m.DB.CreateGitCredential(ctx, store.GitCredential{Kind: kind, Label: label, Host: host, Username: user})
	if err != nil {
		return c, err
	}
	if err := m.DB.PutGitCredentialSecret(ctx, c.ID, m.NodeID, ct); err != nil {
		m.DB.DeleteGitCredential(ctx, c.ID)
		return c, err
	}
	m.Bus.Publish("git_credentials.changed", "", "", events.GitCredentialsChanged{ID: c.ID})
	return c, nil
}

// UpdateGitCredential renames and/or replaces the token (which must belong to the same user).
func (m *Manager) UpdateGitCredential(ctx context.Context, id string, label, token *string) (store.GitCredential, error) {
	c, err := m.DB.GetGitCredential(ctx, id)
	if err != nil {
		return c, err
	}
	if token != nil {
		t := strings.TrimSpace(*token)
		if t == "" {
			return c, badf("token is empty")
		}
		user, err := validateGitToken(ctx, c.Kind, c.Host, t)
		if err != nil {
			return c, err
		}
		if user != c.Username {
			return c, badf("this token belongs to %s, not %s; add a new credential instead", user, c.Username)
		}
		ct, err := m.seal([]byte(t))
		if err != nil {
			return c, err
		}
		if err := m.DB.PutGitCredentialSecret(ctx, id, m.NodeID, ct); err != nil {
			return c, err
		}
	}
	if label != nil {
		l := strings.TrimSpace(*label)
		if l == "" {
			return c, badf("label is empty")
		}
		if err := m.DB.UpdateGitCredentialLabel(ctx, id, l); err != nil {
			return c, err
		}
	}
	m.Bus.Publish("git_credentials.changed", "", "", events.GitCredentialsChanged{ID: id})
	return m.DB.GetGitCredential(ctx, id)
}

// DeleteGitCredential removes it; projects that used it fall back to auto-match / ambient login.
func (m *Manager) DeleteGitCredential(ctx context.Context, id string) error {
	if _, err := m.DB.GetGitCredential(ctx, id); err != nil {
		return err
	}
	projects, err := m.DB.DeleteGitCredential(ctx, id)
	if err != nil {
		return err
	}
	for _, pid := range projects {
		if p, err := m.DB.GetProject(ctx, pid); err == nil {
			m.Bus.Publish("project.updated", "", p.ID, p)
		}
	}
	m.Bus.Publish("git_credentials.changed", "", "", events.GitCredentialsChanged{ID: id, Deleted: true})
	return nil
}

// gitToken returns the plaintext token of a credential on this node.
func (m *Manager) gitToken(ctx context.Context, credID string) (string, error) {
	ct, err := m.DB.GitCredentialSecret(ctx, credID, m.NodeID)
	if err != nil {
		return "", badf("this node has no token for that credential")
	}
	pt, err := m.open(ct)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

// ListCredentialRepos lists the repositories the credential can see, filtered by q.
func (m *Manager) ListCredentialRepos(ctx context.Context, id, q string) ([]GHRepo, error) {
	c, err := m.DB.GetGitCredential(ctx, id)
	if err != nil {
		return nil, err
	}
	tok, err := m.gitToken(ctx, id)
	if err != nil {
		return nil, err
	}
	res := []GHRepo{}
	if c.Kind == "gitlab" {
		var raw []struct {
			Path        string `json:"path_with_namespace"`
			URL         string `json:"http_url_to_repo"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
			Activity    string `json:"last_activity_at"`
		}
		path := "/projects?membership=true&order_by=last_activity_at&per_page=100&search=" + url.QueryEscape(q)
		if err := gitAPI(ctx, c.Kind, c.Host, tok, "GET", path, nil, &raw); err != nil {
			return nil, err
		}
		for _, r := range raw {
			res = append(res, GHRepo{Name: r.Path, URL: r.URL, Description: r.Description, Private: r.Visibility != "public", UpdatedAt: r.Activity})
		}
		return res, nil
	}
	var raw []struct {
		FullName    string `json:"full_name"`
		URL         string `json:"clone_url"`
		Description string `json:"description"`
		Private     bool   `json:"private"`
		UpdatedAt   string `json:"updated_at"`
	}
	if err := gitAPI(ctx, c.Kind, c.Host, tok, "GET", "/user/repos?per_page=100&sort=updated", nil, &raw); err != nil {
		return nil, err
	}
	q = strings.ToLower(q)
	for _, r := range raw {
		if q == "" || strings.Contains(strings.ToLower(r.FullName+" "+r.Description), q) {
			res = append(res, GHRepo{Name: r.FullName, URL: r.URL, Description: r.Description, Private: r.Private, UpdatedAt: r.UpdatedAt})
		}
	}
	return res, nil
}

// credEnv adds the credential to env: an in-memory git credential helper for the host (token read from
// MEOWSTRO_GIT_TOKEN at use time, nothing written to config or URLs) and the CLI variables of the kind.
func credEnv(c store.GitCredential, token string, env []string) []string {
	key := "credential.https://" + c.Host + ".helper"
	user := "x-access-token"
	if c.Kind == "gitlab" {
		user = "oauth2"
	}
	env = gitx.AppendConfig(env,
		[2]string{key, ""}, // reset helpers configured elsewhere for this host
		[2]string{key, `!f() { test "$1" = get && echo username=` + user + ` && echo "password=$MEOWSTRO_GIT_TOKEN"; }; f`})
	env = append(env, "MEOWSTRO_GIT_TOKEN="+token)
	if c.Kind == "gitlab" {
		return append(env, "GITLAB_TOKEN="+token, "GITLAB_HOST="+c.Host)
	}
	return append(env, "GH_TOKEN="+token, "GH_HOST="+c.Host)
}

// projectCredential resolves the project's credential (api.md "Credential resolution") with its token.
func (m *Manager) projectCredential(ctx context.Context, p store.Project) (store.GitCredential, string, bool) {
	rc := m.DB.ResolveGitCredential(ctx, p)
	if rc == nil {
		return store.GitCredential{}, "", false
	}
	c, err := m.DB.GetGitCredential(ctx, rc.ID)
	if err != nil {
		return c, "", false
	}
	tok, err := m.gitToken(ctx, c.ID)
	if err != nil {
		slog.Warn("git credential unusable", "credential", c.ID, "err", err)
		return c, "", false
	}
	return c, tok, true
}

// gitCtx returns ctx with the project's credential helper env for gitx.Run (clone, fetch, push); unchanged without one.
func (m *Manager) gitCtx(ctx context.Context, p store.Project) context.Context {
	if c, tok, ok := m.projectCredential(ctx, p); ok {
		return gitx.WithEnv(ctx, credEnv(c, tok, nil))
	}
	return ctx
}

// GitCtxForProject is gitCtx by project id.
func (m *Manager) GitCtxForProject(ctx context.Context, projectID string) context.Context {
	if p, err := m.DB.GetProject(ctx, projectID); err == nil {
		return m.gitCtx(ctx, p)
	}
	return ctx
}

// withProjectCredential adds the credential of the project the cat works in to env. Only that one:
// never several accounts' tokens in one env, so a cat without a project (Purrvisors) gets none.
// The vault env (the `meowstro secret` helper env for every cat, auto secrets for cats with a project) is added last.
func (m *Manager) withProjectCredential(ctx context.Context, a store.Agent, env []string) []string {
	if a.ProjectID != "" {
		if p, err := m.DB.GetProject(ctx, a.ProjectID); err == nil {
			if c, tok, ok := m.projectCredential(ctx, p); ok {
				env = credEnv(c, tok, env)
			}
		}
	}
	return m.Vault.Env(ctx, a, env) // docs/api.md "Vault"
}

// repoPath is "owner/name" (or the GitLab group path) of an upstream URL.
func repoPath(raw string) string {
	raw = strings.TrimSuffix(strings.TrimSpace(raw), ".git")
	if i := strings.Index(raw, "://"); i >= 0 {
		if u, err := url.Parse(raw); err == nil {
			return strings.Trim(u.Path, "/")
		}
	}
	if at := strings.Index(raw, "@"); at >= 0 {
		if c := strings.Index(raw[at:], ":"); c > 0 {
			return strings.Trim(raw[at+c+1:], "/")
		}
	}
	return strings.Trim(raw, "/")
}

// cloneURL turns shorthand and ssh URLs into https for credential use.
func cloneURL(c store.GitCredential, raw string) string {
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	return "https://" + c.Host + "/" + repoPath(raw) + ".git"
}

// openPRWithCredential opens a pull request (GitHub) or merge request (GitLab) through the REST API.
func (m *Manager) openPRWithCredential(ctx context.Context, c store.GitCredential, token string, p store.Project, branch, title, body string) (string, error) {
	path := repoPath(p.UpstreamURL)
	if path == "" {
		return "", badf("project has no upstream URL")
	}
	if c.Kind == "gitlab" {
		var out struct {
			WebURL string `json:"web_url"`
		}
		err := gitAPI(ctx, c.Kind, c.Host, token, "POST", "/projects/"+url.PathEscape(path)+"/merge_requests",
			map[string]string{"source_branch": branch, "target_branch": p.DefaultBranch, "title": title, "description": body}, &out)
		return out.WebURL, err
	}
	var out struct {
		HTMLURL string `json:"html_url"`
	}
	err := gitAPI(ctx, c.Kind, c.Host, token, "POST", "/repos/"+path+"/pulls",
		map[string]string{"head": branch, "base": p.DefaultBranch, "title": title, "body": body}, &out)
	return out.HTMLURL, err
}

// CheckGitCredential reports a 400 for a non-empty id that is not a credential.
func (m *Manager) CheckGitCredential(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if _, err := m.DB.GetGitCredential(ctx, id); err != nil {
		return badf("unknown git_credential_id")
	}
	return nil
}

// ProjectCredentialForTest exposes projectCredential to the e2e tests.
func (m *Manager) ProjectCredentialForTest(ctx context.Context, p store.Project) (store.GitCredential, string, bool) {
	return m.projectCredential(ctx, p)
}
