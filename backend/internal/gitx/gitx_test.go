package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorktreeLifecycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	repo := filepath.Join(dir, "r.git")
	if err := InitBare(ctx, repo, "main"); err != nil {
		t.Fatal(err)
	}
	if DefaultBranch(ctx, repo) != "main" {
		t.Fatal("default branch")
	}
	wt := filepath.Join(dir, "wt")
	base, err := AddWorktree(ctx, repo, wt, "agent/x", "main")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("one\ntwo\n"), 0o644)
	files, err := Changes(ctx, wt, base)
	if err != nil || len(files) != 1 || files[0].Path != "a.txt" || files[0].Added != 2 {
		t.Fatalf("changes %+v %v", files, err)
	}
	d, _ := Diff(ctx, wt, base, "a.txt")
	if !strings.Contains(d, "+one") {
		t.Fatalf("diff %q", d)
	}
	if ok, err := Commit(ctx, wt, "add a"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("one\ntwo\nthree\n"), 0o644)
	files, _ = Changes(ctx, wt, base)
	if len(files) != 1 || files[0].Added != 3 || files[0].Status != "A" {
		t.Fatalf("after commit %+v", files)
	}
	Commit(ctx, wt, "more")
	if err := Merge(ctx, repo, "main", "agent/x", ""); err != nil {
		t.Fatal(err)
	}
	out, _ := Run(ctx, repo, "show", "main:a.txt")
	if !strings.Contains(out, "three") {
		t.Fatalf("merge result %q", out)
	}
	if err := RemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatal(err)
	}
}

func TestEffectiveChanges(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	repo := filepath.Join(dir, "r.git")
	if err := InitBare(ctx, repo, "main"); err != nil {
		t.Fatal(err)
	}
	write := func(wt, name, content string) { os.WriteFile(filepath.Join(wt, name), []byte(content), 0o644) }
	files := func(wt, base string) []string {
		fs, err := EffectiveChanges(ctx, wt, "main", base)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range fs {
			out = append(out, f.Path)
		}
		return out
	}
	want := func(got []string, w ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(w, ",") {
			t.Fatalf("got %v, want %v", got, w)
		}
	}
	wt := filepath.Join(dir, "wt")
	base, _ := AddWorktree(ctx, repo, wt, "agent/x", "main")
	write(wt, "a.txt", "one\n")
	want(files(wt, base), "a.txt") // uncommitted
	Commit(ctx, wt, "add a")
	want(files(wt, base), "a.txt") // committed, not merged

	// merged into main: nothing left, and main moving on does not show up as the kitten's change
	if err := Merge(ctx, repo, "main", "agent/x", ""); err != nil {
		t.Fatal(err)
	}
	want(files(wt, base))
	if d, _ := EffectiveDiff(ctx, wt, "main", base, ""); d != "" {
		t.Fatalf("diff after merge: %q", d)
	}
	// a new commit after the merge: only that file; an uncommitted file too
	write(wt, "b.txt", "two\n")
	Commit(ctx, wt, "add b")
	want(files(wt, base), "b.txt")
	write(wt, "c.txt", "three\nthree\n")
	want(files(wt, base), "b.txt", "c.txt")
	d, _ := EffectiveDiff(ctx, wt, "main", base, "")
	if !strings.Contains(d, "+two") || !strings.Contains(d, "+three") || strings.Contains(d, "+one") {
		t.Fatalf("diff %q", d)
	}
	if d, _ := EffectiveDiff(ctx, wt, "main", base, "c.txt"); strings.Contains(d, "+two") || !strings.Contains(d, "+three") {
		t.Fatalf("single path diff %q", d)
	}

	// squash merge: the branch's commits are not ancestors of main, but the content is identical
	wt2 := filepath.Join(dir, "wt2")
	base2, _ := AddWorktree(ctx, repo, wt2, "agent/y", "main")
	write(wt2, "y.txt", "y\n")
	Commit(ctx, wt2, "add y")
	want2 := func(w ...string) {
		t.Helper()
		fs, _ := EffectiveChanges(ctx, wt2, "main", base2)
		var got []string
		for _, f := range fs {
			got = append(got, f.Path)
		}
		want(got, w...)
	}
	want2("y.txt")
	sq := filepath.Join(dir, "sq")
	if _, err := Run(ctx, repo, "worktree", "add", sq, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, sq, "merge", "--squash", "agent/y"); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, sq, "commit", "-m", "squash y"); err != nil {
		t.Fatal(err)
	}
	RemoveWorktree(ctx, repo, sq)
	want2() // content is on main now
	write(wt2, "z.txt", "z\n")
	want2("z.txt")

	// unresolvable tip: falls back to the spawn-time base
	fs, _ := EffectiveChanges(ctx, wt2, "nope", base2)
	if len(fs) != 2 {
		t.Fatalf("fallback: %+v", fs)
	}
}

// mergeShow builds a replica with one kitten commit, merges it and returns the merge commit's
// "author|committer|body" as git logs it.
func mergeShow(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	repo := filepath.Join(dir, "r.git")
	if err := InitBare(ctx, repo, "main"); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(dir, "wt")
	if _, err := AddWorktree(ctx, repo, wt, "agent/x", "main"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("one\n"), 0o644)
	if ok, err := Commit(ctx, wt, "add a"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := Merge(ctx, repo, "main", "agent/x", "cats@example.org"); err != nil {
		t.Fatal(err)
	}
	out, err := Run(ctx, repo, "log", "-1", "--format=%an <%ae>|%cn <%ce>|%B", "main")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func isolateGitConfig(t *testing.T, global string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte(global), 0o644)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestMergeUsesConfiguredIdentity(t *testing.T) {
	isolateGitConfig(t, "[user]\n\tname = Jaime Test\n\temail = jaime@example.org\n")
	out := mergeShow(t)
	if !strings.HasPrefix(out, "Jaime Test <jaime@example.org>|Jaime Test <jaime@example.org>|Merge agent/x") {
		t.Fatalf("identity: %q", out)
	}
	if !strings.Contains(out, "Co-Authored-By: Meowstro (Meowstro) <cats@example.org>") {
		t.Fatalf("trailer missing: %q", out)
	}
}

func TestMergeFallsBackToMeowstroIdentity(t *testing.T) {
	isolateGitConfig(t, "")
	out := mergeShow(t)
	if !strings.HasPrefix(out, "Meowstro <meowstro@localhost>|Meowstro <meowstro@localhost>|Merge agent/x") {
		t.Fatalf("fallback: %q", out)
	}
	if strings.Contains(out, "Co-Authored-By") {
		t.Fatalf("no trailer without an identity: %q", out)
	}
}
