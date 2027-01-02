package store

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
)

// The title migration backfills existing rows from the first non-blank line of the text (trimmed, <= 80 chars)
// and leaves the text unchanged.
func TestBacklogTitleBackfill(t *testing.T) {
	t.Parallel()
	db, _, _, p := setup(t)
	ctx := context.Background()
	long := strings.Repeat("é", 100)
	texts := map[string]string{
		"a": "  Fix the door  \nmore details\nand more",
		"b": "\n\n\t second line wins\r\nrest",
		"c": "one line only",
		"d": long + "\nx",
	}
	want := map[string]string{"a": "Fix the door", "b": "second line wins", "c": "one line only", "d": strings.Repeat("é", 80)}
	for id, text := range texts {
		if _, err := db.ExecContext(ctx, `INSERT INTO backlog_item(id,project_id,text,status,created_at) VALUES(?,?,?,'open',1)`, id, p.ID, text); err != nil {
			t.Fatal(err)
		}
	}
	body, err := fs.ReadFile(migrationFiles(), "202612311200_backlog_title.sql")
	if err != nil {
		t.Fatal(err)
	}
	// the column exists already (fresh DB): re-run only the backfill statement
	stmt := string(body)[strings.Index(string(body), "UPDATE backlog_item"):]
	if _, err := db.ExecContext(ctx, stmt); err != nil {
		t.Fatal(err)
	}
	for id, text := range texts {
		b, err := db.GetBacklog(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if b.Title != want[id] || b.Text != text {
			t.Errorf("%s: title %q text %q", id, b.Title, b.Text)
		}
	}
}

func TestBacklogWorkText(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ title, text, want string }{
		{"Fix the door", "", "Fix the door"},
		{"Fix the door", "  \n", "Fix the door"},
		{"Fix the door", "It squeaks.\n", "Fix the door\n\nIt squeaks.\n"},
		{"Fix the door", "Fix the door\nIt squeaks.", "Fix the door\nIt squeaks."}, // derived title: not repeated
		{"", "only text", "only text"},
	} {
		if got := BacklogWorkText(c.title, c.text); got != c.want {
			t.Errorf("BacklogWorkText(%q, %q) = %q, want %q", c.title, c.text, got, c.want)
		}
	}
}

// ReleaseBacklog: the claimed item reopens with its priority, deps and addressee; its work item is cancelled without
// the hold, also when it was active; open items are refused. MoveBacklog with release does the same and places it.
func TestBacklogRelease(t *testing.T) {
	t.Parallel()
	db, n, a, p := setup(t)
	ctx := context.Background()
	ann := pv(t, db, n, a, "Ann", p.ID)
	dep, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Title: "dep", Intent: "do", CreatedBy: "user"})
	if _, err := db.UpdateBacklog(ctx, dep.ID, func(b *BacklogItem) error { b.Status = "done"; return nil }); err != nil {
		t.Fatal(err)
	}
	it, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Title: "one", Intent: "do", Priority: 4, AssigneeAgentID: ann.ID, CreatedBy: "user", DependsOn: []string{dep.ID}})
	if _, _, err := db.ReleaseBacklog(ctx, it.ID, nil); !errors.Is(err, ErrBacklogState) {
		t.Fatalf("release of an open item: %v", err)
	}
	_, w, err := db.ClaimBacklog(ctx, it.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w, ok, err := db.ClaimNextWork(ctx, ann.ID, false, false); err != nil || !ok || w.BacklogID != it.ID {
		t.Fatalf("activate: %v %v %+v", ok, err, w)
	}
	inv := "investigate"
	got, prev, err := db.ReleaseBacklog(ctx, it.ID, &inv)
	if err != nil {
		t.Fatal(err)
	}
	if prev.ID != w.ID || prev.State != "active" {
		t.Fatalf("prev %+v", prev)
	}
	if got.Status != "open" || got.Intent != "investigate" || got.Priority != 4 || got.AssigneeAgentID != ann.ID || len(got.DependsOn) != 1 || got.WorkItemID != "" {
		t.Fatalf("released %+v", got)
	}
	cw, _ := db.GetWorkItem(ctx, w.ID)
	if cw.State != "cancelled" || cw.BlockedReason != BacklogReleaseReason || cw.BacklogID != "" {
		t.Fatalf("work %+v", cw)
	}
	if _, hold, _ := db.WorkFlags(ctx, ann.ID); hold {
		t.Fatal("release set the hold")
	}

	// the board move: claimed -> placed before another open item, released in the same transaction
	other, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Title: "other", Intent: "do", CreatedBy: "user"})
	if _, _, err := db.ClaimBacklog(ctx, it.ID, ann.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.MoveBacklog(ctx, it.ID, other.ID, "", nil, false); !errors.Is(err, ErrBacklogState) {
		t.Fatalf("move of a claimed item without release: %v", err)
	}
	do := "do"
	got, prev, err = db.MoveBacklog(ctx, it.ID, other.ID, "", &do, true)
	if err != nil || got.Status != "open" || got.Intent != "do" || got.Priority != other.Priority || prev.State != "queued" {
		t.Fatalf("move+release: %v %+v %+v", err, got, prev)
	}
}
