package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func TestKnowledgePaging(t *testing.T) {
	t.Parallel()
	db, err := openTest(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var es []KnowledgeEntry
	for i := 1; i <= 12; i++ { // two files, ten of them in the same minute
		file := "general/log/2026-01-01-a.md"
		if i > 6 {
			file = "general/log/2026-01-01-b.md"
		}
		es = append(es, KnowledgeEntry{ID: fmt.Sprintf("%s:%d", file, i), TS: 1000, Date: "2026-01-01", Cat: "A", Scope: "general", Text: fmt.Sprintf("note %d", i), File: file, Line: i})
	}
	es = append(es, KnowledgeEntry{ID: "x:1", TS: 5000, Date: "2026-01-01", Cat: "B", Project: "p", Scope: "project", Text: "newest", File: "projects/p/log/2026-01-01-b.md", Line: 1})
	if err := db.KnowledgeRebuild(ctx, es, nil); err != nil {
		t.Fatal(err)
	}
	var seen []string
	before := ""
	for i := 0; i < 20; i++ {
		got, next, err := db.KnowledgeLogs(ctx, KnowledgeFilter{Limit: 5, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range got {
			seen = append(seen, e.Text)
		}
		if next == "" {
			break
		}
		before = next
	}
	if len(seen) != 13 || seen[0] != "newest" || seen[1] != "note 12" || seen[12] != "note 1" {
		t.Fatalf("paged: %v", seen)
	}
	// an exact multiple of the limit has no phantom last page
	got, next, _ := db.KnowledgeLogs(ctx, KnowledgeFilter{Limit: 13})
	if len(got) != 13 || next != "" {
		t.Fatalf("exact page: %d %q", len(got), next)
	}
	if _, _, err := db.KnowledgeLogs(ctx, KnowledgeFilter{Before: "!!"}); err != ErrBadCursor {
		t.Fatalf("bad cursor: %v", err)
	}
	got, _, _ = db.KnowledgeLogs(ctx, KnowledgeFilter{HasProject: true, Project: "p"})
	if len(got) != 1 || got[0].Text != "newest" {
		t.Fatalf("project filter: %+v", got)
	}
	got, _, _ = db.KnowledgeLogs(ctx, KnowledgeFilter{Q: "note 3"})
	if len(got) == 0 {
		t.Fatal("fts filter found nothing")
	}
}
