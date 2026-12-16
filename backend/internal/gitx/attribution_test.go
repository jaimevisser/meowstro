package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
	if got := AttributionTrailer("", ""); got != "Co-Authored-By: Cat (Meowstro) <noreply@meowstro.app>" {
		t.Fatal(got)
	}
}
