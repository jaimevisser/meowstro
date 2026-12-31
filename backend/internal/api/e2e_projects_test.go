package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestProjectBrowse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "browse"}, &proj)

	// put some history into the replica through a scratch clone
	repo := filepath.Join(e.m.Cfg.DataDir, "repos", "browse.git")
	work := filepath.Join(t.TempDir(), "w")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@t"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(t.TempDir(), "clone", "-q", repo, work)
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(work, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# hello\n")
	write("src/main.go", "package main\n")
	write("bin.dat", "a\x00b")
	git(work, "add", "-A")
	git(work, "commit", "-q", "-m", "first")
	git(work, "tag", "v1")
	git(work, "checkout", "-q", "-b", "feature")
	write("src/extra.txt", "extra\n")
	git(work, "add", "-A")
	git(work, "commit", "-q", "-m", "second on feature")
	git(work, "push", "-q", "origin", "--all")
	git(work, "push", "-q", "origin", "--tags")

	var tree struct {
		Ref     string `json:"ref"`
		Path    string `json:"path"`
		Entries []struct {
			Name, Path, Type string
			Size             int64
		} `json:"entries"`
	}
	e.must("GET", "/projects/"+proj.ID+"/tree", nil, &tree)
	if len(tree.Entries) != 3 || tree.Entries[0].Name != "src" || tree.Entries[0].Type != "dir" || tree.Entries[1].Name != "README.md" || tree.Entries[1].Size != 8 {
		t.Fatalf("root tree %+v", tree)
	}
	e.must("GET", "/projects/"+proj.ID+"/tree?path=src&ref=feature", nil, &tree)
	if tree.Path != "src" || len(tree.Entries) != 2 || tree.Entries[0].Path != "src/extra.txt" {
		t.Fatalf("src tree on feature %+v", tree)
	}
	e.must("GET", "/projects/"+proj.ID+"/tree?path=src", nil, &tree) // default branch has no extra.txt
	if len(tree.Entries) != 1 || tree.Entries[0].Path != "src/main.go" {
		t.Fatalf("src tree on default branch %+v", tree)
	}

	var file struct {
		Path, Content     string
		Size              int64
		Binary, Truncated bool
	}
	e.must("GET", "/projects/"+proj.ID+"/file?path=README.md", nil, &file)
	if file.Content != "# hello\n" || file.Binary || file.Size != 8 {
		t.Fatalf("file %+v", file)
	}
	e.must("GET", "/projects/"+proj.ID+"/file?path=bin.dat", nil, &file)
	if !file.Binary || file.Content != "" {
		t.Fatalf("binary file %+v", file)
	}
	for path, want := range map[string]int{
		"/file?path=nope.txt":           404,
		"/file?path=src":                400,
		"/file":                         400,
		"/file?path=../etc/passwd":      400,
		"/file?path=README.md&ref=-x":   400,
		"/file?path=README.md&ref=nope": 404,
		"/tree?path=../x":               400,
		"/tree?path=nope":               404,
	} {
		if got := e.do("GET", "/projects/"+proj.ID+path, nil, nil); got != want {
			t.Errorf("GET %s -> %d, want %d", path, got, want)
		}
	}

	var graph struct {
		DefaultBranch string `json:"default_branch"`
		Head          string `json:"head"`
		Commits       []struct {
			ID, Short, Subject string
			Parents            []string
			Time               int64
			Refs               []struct{ Name, Type string }
		} `json:"commits"`
	}
	e.must("GET", "/projects/"+proj.ID+"/git/graph", nil, &graph)
	if len(graph.Commits) != 3 { // initial empty commit, first, second
		t.Fatalf("graph %+v", graph)
	}
	top := graph.Commits[0]
	if top.Subject != "second on feature" || len(top.Parents) != 1 || top.Parents[0] != graph.Commits[1].ID || top.Time == 0 {
		t.Fatalf("top commit %+v", top)
	}
	has := func(refs []struct{ Name, Type string }, name, typ string) bool {
		for _, r := range refs {
			if r.Name == name && r.Type == typ {
				return true
			}
		}
		return false
	}
	if !has(top.Refs, "feature", "branch") || !has(graph.Commits[1].Refs, "v1", "tag") {
		t.Fatalf("refs: %+v / %+v", top.Refs, graph.Commits[1].Refs)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/graph?limit=1", nil, &graph)
	if len(graph.Commits) != 1 {
		t.Fatalf("limit ignored: %+v", graph)
	}

	// ---- refs, commit details, commit diff, search ----
	e.must("GET", "/projects/"+proj.ID+"/git/graph", nil, &graph)
	second, first, root := graph.Commits[0], graph.Commits[1], graph.Commits[2]

	var refs struct {
		DefaultBranch string `json:"default_branch"`
		Branches      []struct {
			Name, SHA string
			Time      int64
			Default   bool
		} `json:"branches"`
		Tags []struct{ Name, SHA string } `json:"tags"`
	}
	e.must("GET", "/projects/"+proj.ID+"/git/refs", nil, &refs)
	if len(refs.Branches) != 2 || !refs.Branches[0].Default || refs.Branches[0].Name != refs.DefaultBranch || refs.Branches[1].Name != "feature" ||
		refs.Branches[1].SHA != second.ID || refs.Branches[1].Time == 0 {
		t.Fatalf("refs %+v", refs)
	}
	if len(refs.Tags) != 1 || refs.Tags[0].Name != "v1" || refs.Tags[0].SHA != first.ID {
		t.Fatalf("tags %+v", refs.Tags)
	}

	type commitFile struct {
		Path, Status   string
		Added, Removed int
		Binary         bool
	}
	var cd struct {
		ID, Short, Author, Subject, Body string
		Parents                          []string
		Time                             int64
		Files                            []commitFile
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+second.Short, nil, &cd) // abbreviated id
	if cd.ID != second.ID || cd.Subject != "second on feature" || cd.Author != "T" || len(cd.Parents) != 1 || len(cd.Files) != 1 ||
		cd.Files[0] != (commitFile{Path: "src/extra.txt", Status: "A", Added: 1}) {
		t.Fatalf("commit %+v", cd)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+first.ID, nil, &cd)
	bin := false
	for _, f := range cd.Files {
		if f.Path == "bin.dat" {
			bin = f.Binary && f.Status == "A"
		}
	}
	if len(cd.Files) != 3 || !bin {
		t.Fatalf("first commit files %+v", cd.Files)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+root.ID, nil, &cd) // root: empty tree base
	if len(cd.Parents) != 0 || len(cd.Files) != 0 {
		t.Fatalf("root commit %+v", cd)
	}

	var diff struct {
		Path, Unified string
		Truncated     bool
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+second.ID+"/diff", nil, &diff)
	if !strings.Contains(diff.Unified, "+extra") || !strings.Contains(diff.Unified, "src/extra.txt") || diff.Truncated {
		t.Fatalf("diff %+v", diff)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+first.ID+"/diff?path=README.md", nil, &diff)
	if !strings.Contains(diff.Unified, "+# hello") || strings.Contains(diff.Unified, "main.go") {
		t.Fatalf("path diff %+v", diff)
	}
	for path, want := range map[string]int{
		"/git/commits/zz":                              400,
		"/git/commits/-x":                              400,
		"/git/commits/deadbeef":                        404,
		"/git/commits/" + first.ID + "/diff?path=../x": 400,
		"/search":                              400,
		"/search?q=x&mode=nope":                400,
		"/search?q=main&ref=nope":              404,
		"/search?q=main&mode=content&ref=nope": 404,
		"/search?q=main&ref=-x":                400,
	} {
		if got := e.do("GET", "/projects/"+proj.ID+path, nil, nil); got != want {
			t.Errorf("GET %s -> %d, want %d", path, got, want)
		}
	}

	var sr struct {
		Mode, Ref, Q string
		Truncated    bool
		Results      []struct {
			Path, Text string
			Line       int
		}
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=MAIN", nil, &sr)
	if sr.Mode != "files" || len(sr.Results) != 1 || sr.Results[0].Path != "src/main.go" {
		t.Fatalf("file search %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=extra&ref=feature", nil, &sr)
	if len(sr.Results) != 1 || sr.Results[0].Path != "src/extra.txt" {
		t.Fatalf("file search on feature %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=extra", nil, &sr) // not on the default branch
	if len(sr.Results) != 0 || sr.Truncated {
		t.Fatalf("file search on default %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=.&limit=1", nil, &sr)
	if len(sr.Results) != 1 || !sr.Truncated {
		t.Fatalf("limit %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=PACKAGE&mode=content", nil, &sr)
	if sr.Mode != "content" || len(sr.Results) != 1 || sr.Results[0].Path != "src/main.go" || sr.Results[0].Line != 1 || sr.Results[0].Text != "package main" {
		t.Fatalf("content search %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=hello&mode=content&ref=feature", nil, &sr)
	if len(sr.Results) != 1 || sr.Results[0].Path != "README.md" {
		t.Fatalf("content search README %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=a&mode=content&ref=feature&limit=1", nil, &sr) // main.go and extra.txt both match
	if len(sr.Results) != 1 || !sr.Truncated {
		t.Fatalf("content limit %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=zzz-nothing&mode=content", nil, &sr) // no match is a 200 with no results
	if len(sr.Results) != 0 {
		t.Fatalf("expected no hits %+v", sr)
	}
}

func TestDeleteProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	var gone, keep store.Project
	e.must("POST", "/projects", map[string]any{"name": "gone"}, &gone)
	e.must("POST", "/projects", map[string]any{"name": "keep"}, &keep)
	var kit, pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": gone.ID, "account_id": acc.ID}, &kit)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{gone.ID, keep.ID}, "account_id": acc.ID}, &pv)
	var item store.CanvasItem
	e.must("POST", "/projects/"+gone.ID+"/canvas/items", map[string]any{"type": "note", "w": 10, "h": 10}, &item)
	repo := filepath.Join(e.m.Cfg.DataDir, "repos", "gone.git")
	work := filepath.Join(e.m.Cfg.DataDir, "work", "gone")
	if kit.WorktreePath != filepath.Join(work, core.DirName(kit.Name)) {
		t.Fatalf("worktree %q, want work/gone/%s (names, not ids)", kit.WorktreePath, kit.Name)
	}
	if kit.WorktreePath == "" || !exists(kit.WorktreePath) || !exists(repo) {
		t.Fatalf("setup: worktree %q repo %q", kit.WorktreePath, repo)
	}

	if code := e.do("DELETE", "/projects/"+gone.ID, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete: got %d", code)
	}
	if code := e.do("GET", "/projects/"+gone.ID, nil, nil); code != http.StatusNotFound {
		t.Fatalf("deleted project still readable: %d", code)
	}
	if code := e.do("DELETE", "/projects/"+gone.ID, nil, nil); code != http.StatusNotFound {
		t.Fatalf("second delete: got %d", code)
	}
	if code := e.do("DELETE", "/projects/nope", nil, nil); code != http.StatusNotFound {
		t.Fatalf("unknown id: got %d", code)
	}
	if code := e.do("GET", "/projects/"+keep.ID, nil, nil); code != http.StatusOK {
		t.Fatalf("other project: got %d", code)
	}

	if k, err := e.m.DB.GetAgent(ctx, kit.ID); err != nil || k.ProjectID != "" || k.EndedAt == 0 {
		t.Fatalf("kitten should be archived without a project: %+v %v", k, err)
	}
	if p, err := e.m.DB.GetAgent(ctx, pv.ID); err != nil || p.EndedAt != 0 || len(p.ProjectIDs) != 1 || p.ProjectIDs[0] != keep.ID {
		t.Fatalf("purrvisor should keep running with only the other project: %+v %v", p, err)
	}
	for _, path := range []string{kit.WorktreePath, repo, work} {
		if exists(path) {
			t.Errorf("%s still on disk", path)
		}
	}
	var published int
	e.m.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM event WHERE type='project.deleted' AND project_id=?`, gone.ID).Scan(&published)
	if published != 1 {
		t.Errorf("project.deleted events: %d", published)
	}
}

func TestGitCredentials(t *testing.T) {
	var logBuf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	const ghTok, glTok = "ghp_SECRETTOKEN1", "glpat-SECRETTOKEN2"
	var mrBody map[string]string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/gh/user":
			if r.Header.Get("Authorization") != "Bearer "+ghTok {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"login":"octo"}`)
		case r.URL.Path == "/gh/user/repos":
			fmt.Fprint(w, `[{"full_name":"octo/cats","clone_url":"https://github.com/octo/cats.git","description":"d","private":true,"updated_at":"2026-01-01T00:00:00Z"},{"full_name":"octo/dogs","clone_url":"https://github.com/octo/dogs.git","description":"","private":false,"updated_at":"x"}]`)
		case r.URL.Path == "/gl/user":
			if r.Header.Get("PRIVATE-TOKEN") != glTok {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"username":"lab"}`)
		case r.URL.Path == "/gl/projects":
			if r.URL.Query().Get("membership") != "true" || r.URL.Query().Get("search") != "ca" {
				w.WriteHeader(400)
			}
			fmt.Fprint(w, `[{"path_with_namespace":"grp/sub/cats","http_url_to_repo":"https://git.example.com/grp/sub/cats.git","description":"x","visibility":"private","last_activity_at":"t"}]`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.EscapedPath(), "/merge_requests"):
			json.NewDecoder(r.Body).Decode(&mrBody)
			fmt.Fprint(w, `{"web_url":"https://git.example.com/grp/sub/cats/-/merge_requests/1"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()
	oldBase := core.GitAPIBase
	core.GitAPIBase = func(kind, host string) string {
		if kind == "gitlab" {
			return fake.URL + "/gl"
		}
		return fake.URL + "/gh"
	}
	defer func() { core.GitAPIBase = oldBase }()

	e := newEnv(t)
	var gh, gl store.GitCredential
	raw := map[string]any{}
	if c := e.do("POST", "/git-credentials", map[string]any{"kind": "github", "label": "x", "token": "wrong"}, &raw); c != 400 || raw["error"] == nil {
		t.Fatalf("bad token: %d %v", c, raw)
	}
	var list []store.GitCredential
	e.must("GET", "/git-credentials", nil, &list)
	if len(list) != 0 {
		t.Fatalf("invalid credential stored: %v", list)
	}
	e.must("POST", "/git-credentials", map[string]any{"kind": "github", "label": "Personal", "token": ghTok}, &gh)
	e.must("POST", "/git-credentials", map[string]any{"kind": "gitlab", "label": "Work", "host": "git.example.com", "token": glTok}, &gl)
	if gh.Username != "octo" || gh.Host != "github.com" || gl.Username != "lab" || gl.Host != "git.example.com" {
		t.Fatalf("%+v %+v", gh, gl)
	}
	var repos []core.GHRepo
	e.must("GET", "/git-credentials/"+gh.ID+"/repos?q=cats", nil, &repos)
	if len(repos) != 1 || repos[0].Name != "octo/cats" || !repos[0].Private {
		t.Fatalf("gh repos %v", repos)
	}
	e.must("GET", "/git-credentials/"+gl.ID+"/repos?q=ca", nil, &repos)
	if len(repos) != 1 || repos[0].Name != "grp/sub/cats" || repos[0].URL == "" {
		t.Fatalf("gl repos %v", repos)
	}
	// a new token must belong to the same user
	if c := e.do("PATCH", "/git-credentials/"+gh.ID, map[string]any{"token": "nope"}, nil); c != 400 {
		t.Fatalf("patch bad token %d", c)
	}
	e.must("PATCH", "/git-credentials/"+gh.ID, map[string]any{"label": "Me", "token": ghTok}, &gh)
	if gh.Label != "Me" {
		t.Fatal(gh)
	}

	// resolution: auto-match by host, explicit wins, none falls back to nil
	mk := func(name, url, cred string) store.Project {
		var p store.Project
		e.must("POST", "/projects", map[string]any{"name": name, "upstream_kind": "none"}, &p)
		return p
	}
	p := mk("a", "", "")
	if p.GitCredential != nil {
		t.Fatal("local project must have no credential")
	}
	ctx := context.Background()
	e.m.DB.Exec(`UPDATE project SET upstream_kind='gitlab', upstream_url='git@git.example.com:grp/sub/cats.git' WHERE id=?`, p.ID)
	e.must("GET", "/projects/"+p.ID, nil, &p)
	if p.GitCredential == nil || p.GitCredential.ID != gl.ID || p.GitCredentialID != nil {
		t.Fatalf("auto-match: %+v", p.GitCredential)
	}
	e.must("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": gh.ID}, &p)
	if p.GitCredentialID == nil || *p.GitCredentialID != gh.ID || p.GitCredential.ID != gh.ID {
		t.Fatalf("explicit: %+v", p)
	}
	if c := e.do("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": "nope"}, nil); c != 400 {
		t.Fatalf("unknown credential %d", c)
	}
	e.must("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": nil}, &p)
	if p.GitCredentialID != nil || p.GitCredential == nil || p.GitCredential.ID != gl.ID {
		t.Fatalf("cleared: %+v", p)
	}
	// two credentials on one host: ambiguous, falls back to ambient
	var gl2 store.GitCredential
	e.must("POST", "/git-credentials", map[string]any{"kind": "gitlab", "label": "Work2", "host": "git.example.com", "token": glTok}, &gl2)
	e.must("GET", "/projects/"+p.ID, nil, &p)
	if p.GitCredential != nil {
		t.Fatalf("ambiguous match must resolve to none: %+v", p.GitCredential)
	}
	e.must("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": gl2.ID}, &p)

	// merge request through the REST API with the explicit credential
	cred, tok, ok := e.m.ProjectCredentialForTest(ctx, p)
	if !ok || cred.ID != gl2.ID || tok != glTok {
		t.Fatalf("project credential %v %v", cred, ok)
	}

	// the token is in no GET response and not in the logs
	var body strings.Builder
	for _, path := range []string{"/git-credentials", "/projects", "/projects/" + p.ID, "/git-credentials/" + gh.ID + "/repos"} {
		req, _ := http.NewRequest("GET", e.url+"/api/v1"+path, nil)
		req.Header.Set("Authorization", "Bearer "+e.tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		body.Write(b)
	}
	for _, s := range []string{ghTok, glTok, "SECRETTOKEN"} {
		if strings.Contains(body.String(), s) || strings.Contains(logBuf.String(), s) {
			t.Fatalf("token %q leaked", s)
		}
	}

	// deleting a credential clears the choice and falls back
	e.must("DELETE", "/git-credentials/"+gl2.ID, nil, nil)
	e.must("GET", "/projects/"+p.ID, nil, &p)
	if p.GitCredentialID != nil || p.GitCredential == nil || p.GitCredential.ID != gl.ID {
		t.Fatalf("after delete: %+v", p)
	}
	if c := e.do("DELETE", "/git-credentials/"+gl2.ID, nil, nil); c != 404 {
		t.Fatalf("delete twice %d", c)
	}
}
