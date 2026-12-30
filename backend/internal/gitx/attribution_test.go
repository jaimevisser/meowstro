package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/testenv"
)

func commitMsg(t *testing.T, wt string, args ...string) string {
	t.Helper()
	ctx := context.Background()
	os.WriteFile(filepath.Join(wt, "f"+strings.ReplaceAll(args[1], " ", "_")[:5]), []byte(args[1]), 0o644)
	if _, err := Run(ctx, wt, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, wt, append([]string{"commit"}, args...)...); err != nil {
		t.Fatal(err)
	}
	out, _ := Run(ctx, wt, "log", "-1", "--format=%B")
	return out
}

func TestInstallAttribution(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	ctx := context.Background()
	dir := t.TempDir()
	bare := filepath.Join(dir, "r.git")
	if err := InitBare(ctx, bare, "main"); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(dir, "wt")
	if _, err := AddWorktree(ctx, bare, wt, "agent/x", "main"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := InstallAttribution(ctx, wt, "Gear<box>\n'x", "bot@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	want := "Co-Authored-By: Gearboxx (Meowstro) <bot@example.com>"
	msg := commitMsg(t, wt, "-m", "feat: thing")
	if strings.Count(msg, want) != 1 {
		t.Fatalf("trailer missing or duplicated:\n%s", msg)
	}
	// a pre-existing Claude trailer is kept, ours is added once; amend does not duplicate
	msg = commitMsg(t, wt, "-m", "fix: other\n\nCo-Authored-By: Claude <noreply@anthropic.com>")
	if !strings.Contains(msg, "Co-Authored-By: Claude <noreply@anthropic.com>") || strings.Count(msg, want) != 1 {
		t.Fatalf("claude trailer lost or ours duplicated:\n%s", msg)
	}
	if _, err := Run(ctx, wt, "commit", "--amend", "--no-edit"); err != nil {
		t.Fatal(err)
	}
	out, _ := Run(ctx, wt, "log", "-1", "--format=%B")
	if strings.Count(out, want) != 1 {
		t.Fatalf("amend duplicated:\n%s", out)
	}
	// a worktree without a trailer file (e.g. a scratch merge tree) is not touched
	wt2 := filepath.Join(dir, "wt2")
	if _, err := AddWorktree(ctx, bare, wt2, "agent/y", "main"); err != nil {
		t.Fatal(err)
	}
	if m := commitMsg(t, wt2, "-m", "chore: plain"); strings.Contains(m, "Meowstro") {
		t.Fatalf("unmarked worktree got a trailer:\n%s", m)
	}
	// default email and empty name
	if got := AttributionTrailer("", ""); got != "Co-Authored-By: Cat (Meowstro) <cats@meowstro.app>" {
		t.Fatal(got)
	}
}

func TestAttributionEnvOutsideWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	hooks := filepath.Join(dir, "hooks")
	base := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=T"}
	env, err := AttributionEnv(hooks, "Whiskers", "bot@example.com", base)
	if err != nil {
		t.Fatal(err)
	}
	git := func(repo string, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(env, "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@a", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@a")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	want := "Co-Authored-By: Whiskers (Meowstro) <bot@example.com>"

	plain := filepath.Join(dir, "plain")
	os.Mkdir(plain, 0o755)
	git(plain, "init", "-q")
	os.WriteFile(filepath.Join(plain, "f"), []byte("x"), 0o644)
	git(plain, "add", "-A")
	git(plain, "commit", "-q", "-m", "feat: x")
	git(plain, "commit", "-q", "--amend", "--no-edit")
	if msg := git(plain, "log", "-1", "--format=%B"); strings.Count(msg, want) != 1 {
		t.Fatalf("trailer missing or duplicated:\n%s", msg)
	}

	// the repo's own commit-msg hook still runs, and can still reject
	own := filepath.Join(dir, "own")
	os.Mkdir(own, 0o755)
	git(own, "init", "-q")
	os.WriteFile(filepath.Join(own, ".git", "hooks", "commit-msg"), []byte("#!/bin/sh\necho repo-hook >> \"$1\"\ngrep -q REJECT \"$1\" && exit 1\nexit 0\n"), 0o755)
	os.WriteFile(filepath.Join(own, "f"), []byte("x"), 0o644)
	git(own, "add", "-A")
	git(own, "commit", "-q", "-m", "feat: y")
	msg := git(own, "log", "-1", "--format=%B")
	if !strings.Contains(msg, "repo-hook") || strings.Count(msg, want) != 1 {
		t.Fatalf("repo hook or trailer missing:\n%s", msg)
	}
	os.WriteFile(filepath.Join(own, "g"), []byte("x"), 0o644)
	git(own, "add", "-A")
	cmd := exec.Command("git", "commit", "-q", "-m", "REJECT")
	cmd.Dir = own
	cmd.Env = append(env, "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@a", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@a")
	if err := cmd.Run(); err == nil {
		t.Fatal("repo hook rejection was swallowed")
	}

	// existing GIT_CONFIG entries are kept
	if !strings.Contains(strings.Join(env, "\n"), "GIT_CONFIG_COUNT=2\n") || !strings.Contains(strings.Join(env, "\n"), "GIT_CONFIG_KEY_0=user.name") {
		t.Fatalf("config env not appended: %v", env)
	}
}

// A cat that exports its own GIT_CONFIG_* (replacing the injected core.hooksPath) still gets the trailer
// through the git wrapper on PATH, and the repo's own commit-msg hook still runs.
func TestAttributionSurvivesConfigOverride(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	hooks := filepath.Join(dir, "hooks")
	env, err := AttributionEnv(hooks, "Whiskers", "bot@example.com", []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir})
	if err != nil {
		t.Fatal(err)
	}
	// the cat replaces the config env wholesale
	var cat []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "GIT_CONFIG_") {
			cat = append(cat, kv)
		}
	}
	cat = append(cat, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.bareRepository", "GIT_CONFIG_VALUE_0=all",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@a", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@a")
	wrapper := filepath.Join(WrapperDir(hooks), "git")
	repo := filepath.Join(dir, "r")
	os.Mkdir(repo, 0o755)
	git := func(args ...string) string {
		cmd := exec.Command(wrapper, args...)
		cmd.Dir = repo
		cmd.Env = cat
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	os.WriteFile(filepath.Join(repo, ".git", "hooks", "commit-msg"), []byte("#!/bin/sh\necho repo-hook >> \"$1\"\nexit 0\n"), 0o755)
	os.WriteFile(filepath.Join(repo, "f"), []byte("x"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "feat: x")
	msg := git("log", "-1", "--format=%B")
	if !strings.Contains(msg, "repo-hook") || strings.Count(msg, "Co-Authored-By: Whiskers (Meowstro) <bot@example.com>") != 1 {
		t.Fatalf("trailer or repo hook lost after config override:\n%s", msg)
	}
	var p string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			p = v
		}
	}
	if !strings.HasPrefix(p, WrapperDir(hooks)+string(os.PathListSeparator)) {
		t.Fatalf("wrapper not first on PATH: %s", p)
	}
}

// Two git wrappers on PATH (a cat whose env already holds another node's wrapper dir) must not exec each
// other forever: each skips every Meowstro wrapper when it looks for the real git.
func TestStackedWrappersDoNotLoop(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if wrapperMarker != testenv.WrapperMarker {
		t.Fatal("testenv.WrapperMarker out of sync with the git wrapper")
	}
	dir := t.TempDir()
	outer, inner := filepath.Join(dir, "outer"), filepath.Join(dir, "inner")
	innerEnv, err := AttributionEnv(inner, "Inner", "", []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir})
	if err != nil {
		t.Fatal(err)
	}
	env, err := AttributionEnv(outer, "Outer", "", innerEnv)
	if err != nil {
		t.Fatal(err)
	}
	p := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			p = v
		}
	}
	if !strings.HasPrefix(p, WrapperDir(outer)+":"+WrapperDir(inner)+":") {
		t.Fatalf("both wrappers should be on PATH: %s", p)
	}
	if testenv.StripWrappers(p) != os.Getenv("PATH") {
		t.Fatalf("StripWrappers kept a wrapper: %s", testenv.StripWrappers(p))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repo := filepath.Join(dir, "r")
	os.Mkdir(repo, 0o755)
	git := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = repo
		cmd.Env = append(env, "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@a", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@a")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	os.WriteFile(filepath.Join(repo, "f"), []byte("x"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "feat: x")
	if msg := git("log", "-1", "--format=%B"); !strings.Contains(msg, "Co-Authored-By: Outer (Meowstro)") || strings.Contains(msg, "Inner") {
		t.Fatalf("outer trailer expected:\n%s", msg)
	}
}
