package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotExactTreeMinusSecrets(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w := func(rel, s string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := func(args ...string) string {
		out, err := Run(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	g("init", "-q")
	w(".gitignore", "ignored.txt\ntracked-ignored.txt\n")
	w("a.txt", "one\n")
	w("b.txt", "bee\n")
	w("tracked-ignored.txt", "v1\n") // tracked although .gitignore matches it now
	w("cfg/.env.prod", "OLD=1")      // tracked secret
	g("add", "-A")
	g("add", "-f", "tracked-ignored.txt")
	g("commit", "-q", "-m", "base")
	base := g("rev-parse", "HEAD")
	w("a.txt", "edited\n")                 // edit
	os.Remove(filepath.Join(dir, "b.txt")) // deletion
	w("new.txt", "untracked\n")            // untracked
	w("ignored.txt", "x")                  // ignored
	w(".env", "TOKEN=1")                   // secrets
	w("sub/.env.local", "TOKEN=2")
	w("deploy/server.pem", "KEY")
	w(".claude/settings.json", "{}")
	w("accounts/acc/token", "t")
	w("sub/keep.txt", "kept\n")
	w("custom-secret.txt", "s")
	w("tracked-ignored.txt", "v2 edited\n") // an edit to a tracked-but-ignored file must travel
	w("cfg/.env.prod", "NEW=2")             // an edit to a tracked secret must not
	g("add", "a.txt")                       // the real index is staged differently; the snapshot must not care or change it
	staged := g("diff", "--cached", "--name-only")

	s, err := Snapshot(ctx, dir, "T1", []string{"custom-secret.txt"})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(g("ls-tree", "-r", "--name-only", s.Commit))
	want := []string{".gitignore", "a.txt", "new.txt", "sub/keep.txt", "tracked-ignored.txt"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("snapshot files %v, want %v", got, want)
	}
	if g("show", s.Commit+":a.txt") != "edited" {
		t.Fatal("edit missing")
	}
	if s.Base != base || g("rev-parse", s.Commit+"^") != base {
		t.Fatal("snapshot is not on top of HEAD")
	}
	if g("show", s.Commit+":tracked-ignored.txt") != "v2 edited" {
		t.Fatal("edit of a tracked, ignored file missing")
	}
	if s.Dirty != 6 { // a edited, b deleted, new + sub/keep added, tracked-ignored edited, cfg/.env.prod removed
		t.Fatalf("dirty %d", s.Dirty)
	}
	if after := g("diff", "--cached", "--name-only"); after != staged || g("rev-parse", "HEAD") != base {
		t.Fatalf("the worktree's own index or HEAD changed: %q vs %q", after, staged)
	}
	b, err := SnapshotBundle(ctx, dir, "T1", s.Base)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(b)
	// a receiver that has the base history takes the bundle and gets exactly that tree
	rec := t.TempDir()
	Run(ctx, rec, "init", "-q", "--bare")
	Run(ctx, rec, "fetch", "-q", dir, "HEAD:refs/heads/main")
	if _, err := Run(ctx, rec, "fetch", "-q", b, SnapRef("T1")+":refs/snap"); err != nil {
		t.Fatal(err)
	}
	if rt, _ := Run(ctx, rec, "rev-parse", "refs/snap^{tree}"); rt != s.Tree {
		t.Fatalf("tree %s != %s", rt, s.Tree)
	}
}
