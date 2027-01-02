package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The credential helper supplies the token to git, and nothing is written to config or URLs.
func TestCredEnvHelper(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	c := store.GitCredential{ID: "c1", Kind: "gitlab", Host: "git.example.com", Username: "lab"}
	env := credEnv(c, "glpat-SECRET", []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=T"})
	cmd := exec.Command("git", "credential", "fill")
	cmd.Env = env
	cmd.Stdin = strings.NewReader("protocol=https\nhost=git.example.com\n\n")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "password=glpat-SECRET") || !strings.Contains(string(out), "username=oauth2") {
		t.Fatalf("helper did not answer: %v %s", err, out)
	}
	// another host gets nothing
	cmd = exec.Command("git", "credential", "fill")
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=other.example.com\n\n")
	if out, err := cmd.CombinedOutput(); err == nil || strings.Contains(string(out), "SECRET") {
		t.Fatalf("other host: %v %s", err, out)
	}

	// a real clone over http-less file transport never touches config: check after a clone through gitx.Run with the env
	src := filepath.Join(dir, "src.git")
	if err := gitx.InitBare(context.Background(), src, "main"); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst.git")
	ctx := gitx.WithEnv(context.Background(), credEnv(c, "glpat-SECRET", nil))
	if _, err := gitx.Run(ctx, "", "clone", "--bare", src, dst); err != nil {
		t.Fatal(err)
	}
	cfg, _ := os.ReadFile(filepath.Join(dst, "config"))
	if strings.Contains(string(cfg), "SECRET") || strings.Contains(string(cfg), "helper") {
		t.Fatalf("credential leaked into config:\n%s", cfg)
	}
	if u := cloneURL(c, "git@git.example.com:grp/sub/cats.git"); u != "https://git.example.com/grp/sub/cats.git" || strings.Contains(u, "SECRET") {
		t.Fatal(u)
	}
}

func TestOpenPRWithCredentialAPIs(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		got = map[string]string{"path": r.URL.EscapedPath(), "body": string(buf[:n]), "auth": r.Header.Get("PRIVATE-TOKEN") + r.Header.Get("Authorization")}
		w.Write([]byte(`{"web_url":"https://gl/mr/1","html_url":"https://gh/pr/1"}`))
	}))
	defer srv.Close()
	old := GitAPIBase
	GitAPIBase = func(kind, host string) string { return srv.URL }
	defer func() { GitAPIBase = old }()
	m := &Manager{}
	p := store.Project{UpstreamURL: "https://git.example.com/grp/sub/cats.git", DefaultBranch: "main"}
	u, err := m.openPRWithCredential(context.Background(), store.GitCredential{Kind: "gitlab", Host: "git.example.com"}, "tok", p, "agent/x", "T", "B")
	if err != nil || u != "https://gl/mr/1" || got["path"] != "/projects/grp%2Fsub%2Fcats/merge_requests" || !strings.Contains(got["body"], `"source_branch":"agent/x"`) || got["auth"] != "tok" {
		t.Fatalf("gitlab MR: %v %q %v", err, u, got)
	}
	p.UpstreamURL = "git@github.com:octo/cats.git"
	u, err = m.openPRWithCredential(context.Background(), store.GitCredential{Kind: "github", Host: "github.com"}, "tok", p, "agent/x", "T", "B")
	if err != nil || u != "https://gh/pr/1" || got["path"] != "/repos/octo/cats/pulls" || got["auth"] != "Bearer tok" {
		t.Fatalf("github PR: %v %q %v", err, u, got)
	}
}
