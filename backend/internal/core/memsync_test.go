package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// commitAt flushes the manager's pending memory changes into a commit dated at the given unix second.
func commitAt(t *testing.T, m *Manager, unix string) {
	t.Helper()
	t.Setenv("GIT_COMMITTER_DATE", unix+" +0000")
	t.Setenv("GIT_AUTHOR_DATE", unix+" +0000")
	m.FlushMemoryForTest()
}

// fetchPeer is what pullMemory does with the bundle: put the peer's HEAD under refs/peers/<id>.
func fetchPeer(t *testing.T, to, from *Manager, id string) string {
	t.Helper()
	ref := "refs/peers/" + id
	if out, err := exec.Command("git", "-C", to.memoryDir(), "fetch", "-q", from.memoryDir(), "HEAD:"+ref).CombinedOutput(); err != nil {
		t.Fatalf("fetch: %v %s", err, out)
	}
	return ref
}

func TestMergeMemoryConflictIsDeterministicAndKeepsLoser(t *testing.T) {
	ctx := context.Background()
	a, b := testManager(t), testManager(t)
	if _, _, err := a.PutManual(ctx, "shared", "version from A"); err != nil {
		t.Fatal(err)
	}
	commitAt(t, a, "2000000000")
	if _, _, err := b.PutManual(ctx, "shared", "version from B"); err != nil {
		t.Fatal(err)
	}
	commitAt(t, b, "2000000100") // B touched it later
	refA, refB := fetchPeer(t, b, a, "a"), fetchPeer(t, a, b, "b")
	if _, err := a.mergeMemory(ctx, store.Node{ID: "NA", Name: "b"}, refB); err != nil {
		t.Fatal(err)
	}
	if _, err := b.mergeMemory(ctx, store.Node{ID: "NB", Name: "a"}, refA); err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]*Manager{"a": a, "b": b} {
		got, _ := os.ReadFile(filepath.Join(m.memoryDir(), "manuals", "shared.md"))
		if !strings.Contains(string(got), "version from B") {
			t.Fatalf("%s: the newer side must win, got %q", name, got)
		}
		kept, _ := filepath.Glob(filepath.Join(m.memoryDir(), "manuals", ".conflicts", "shared.*.md"))
		if len(kept) != 1 {
			t.Fatalf("%s: want one kept loser, got %v", name, kept)
		}
		if body, _ := os.ReadFile(kept[0]); !strings.Contains(string(body), "version from A") {
			t.Fatalf("%s: loser content lost: %q", name, body)
		}
	}
	// both nodes ended with the same files
	ta, _ := a.memGit("rev-parse", "HEAD^{tree}")
	tb, _ := b.memGit("rev-parse", "HEAD^{tree}")
	if ta != tb {
		t.Fatalf("trees differ: %s %s", ta, tb)
	}
	// the merged manual is searchable on A with B's text (reindexed by the diff)
	if mi, err := a.GetManual("shared"); err != nil || !strings.Contains(mi.Body, "version from B") {
		t.Fatalf("index/manual after merge: %+v %v", mi, err)
	}
}

func TestMergeMemoryTieBreaksOnCommitSha(t *testing.T) {
	ctx := context.Background()
	a, b := testManager(t), testManager(t)
	a.PutManual(ctx, "tie", "from A")
	commitAt(t, a, "2000000000")
	b.PutManual(ctx, "tie", "from B")
	commitAt(t, b, "2000000000") // same second
	refA, refB := fetchPeer(t, b, a, "a"), fetchPeer(t, a, b, "b")
	a.mergeMemory(ctx, store.Node{ID: "NA", Name: "b"}, refB)
	b.mergeMemory(ctx, store.Node{ID: "NB", Name: "a"}, refA)
	ba, _ := os.ReadFile(filepath.Join(a.memoryDir(), "manuals", "tie.md"))
	bb, _ := os.ReadFile(filepath.Join(b.memoryDir(), "manuals", "tie.md"))
	if string(ba) != string(bb) {
		t.Fatalf("tie resolved differently: %q vs %q", ba, bb)
	}
}

func TestMergeMemoryDeleteVersusEditKeepsTheEdit(t *testing.T) {
	ctx := context.Background()
	a, b := testManager(t), testManager(t)
	a.PutManual(ctx, "doomed", "v1")
	commitAt(t, a, "2000000000")
	refA := fetchPeer(t, b, a, "a")
	b.mergeMemory(ctx, store.Node{ID: "NB", Name: "a"}, refA) // B now has the manual too
	// A edits it, B deletes it, B's delete is the later change
	a.PutManual(ctx, "doomed", "v2 edited on A")
	commitAt(t, a, "2000000100")
	os.Remove(filepath.Join(b.memoryDir(), "manuals", "doomed.md"))
	b.memGit("add", "-A")
	t.Setenv("GIT_COMMITTER_DATE", "2000000200 +0000")
	b.memGit("commit", "-q", "-m", "delete")
	refA = fetchPeer(t, b, a, "a")
	refB := fetchPeer(t, a, b, "b")
	if _, err := b.mergeMemory(ctx, store.Node{ID: "NB", Name: "a"}, refA); err != nil {
		t.Fatal(err)
	}
	if _, err := a.mergeMemory(ctx, store.Node{ID: "NA", Name: "b"}, refB); err != nil {
		t.Fatal(err)
	}
	ta, _ := a.memGit("rev-parse", "HEAD^{tree}")
	tb, _ := b.memGit("rev-parse", "HEAD^{tree}")
	if ta != tb {
		t.Fatalf("trees differ after delete/edit: %s %s", ta, tb)
	}
	// the later delete wins, the edit survives under .conflicts
	if _, err := os.Stat(filepath.Join(a.memoryDir(), "manuals", "doomed.md")); err == nil {
		t.Fatal("deleted manual is back")
	}
	kept, _ := filepath.Glob(filepath.Join(a.memoryDir(), "manuals", ".conflicts", "doomed.*.md"))
	if len(kept) != 1 {
		t.Fatalf("the edit was not kept: %v", kept)
	}
}
