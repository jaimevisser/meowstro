package store

import (
	"context"
	"io/fs"
	"strings"
	"testing"
)

// The title migration backfills existing rows from the first non-blank line of the text (trimmed, <= 80 chars)
// and leaves the text unchanged.
func TestBacklogTitleBackfill(t *testing.T) {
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
