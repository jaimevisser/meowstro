package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

// Deleting a project must leave no row pointing at it: every table with a project_id column (except the
// append-only event log) is checked, and foreign_key_check must come back clean.
func TestDeleteProjectLeavesNoOrphans(t *testing.T) {
	t.Parallel()
	db, n, acc, p := setup(t)
	ctx := context.Background()
	other, err := db.CreateProject(ctx, Project{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, kind, projectID string) Agent {
		a, err := db.CreateAgent(ctx, Agent{Name: name, Kind: kind, ProjectID: projectID, NodeID: n.ID, AccountID: acc.ID})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	kitten := mk("Biscuit", "agent", p.ID)
	purrvisor := mk("Whiskers", "purrvisor", p.ID)
	outsider := mk("Mochi", "agent", other.ID)
	visitor := mk("Pickles", "purrvisor", "")
	if err := db.SetAgentProjects(ctx, visitor.ID, []string{p.ID, other.ID}, ""); err != nil {
		t.Fatal(err)
	}

	for _, a := range []Agent{kitten, purrvisor, outsider} {
		s, err := db.CreateSession(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.AddMessage(ctx, s.ID, "user", []map[string]string{{"type": "text", "text": "hi"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.CreateTask(ctx, Task{AgentID: kitten.ID, Name: "tests", Command: "make", Cwd: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateWorktree(ctx, Worktree{ProjectID: p.ID, AgentID: kitten.ID, NodeID: n.ID, Path: "/tmp/w", Branch: "agent/x", BaseRef: "abc"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateBoop(ctx, Boop{Name: "nightly", AgentID: kitten.ID, Source: "node_start", Prompt: "hi", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateFeedItem(ctx, FeedItem{AgentID: kitten.ID, Kind: "question", Title: "ok?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddCatMessage(ctx, CatMessage{From: CatRef{ID: kitten.ID}, To: CatRef{ID: outsider.ID}, Kind: "note", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.BumpCatPair(ctx, kitten.ID, outsider.ID); err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateCanvasItem(ctx, CanvasItem{ProjectID: p.ID, Type: "note", W: 10, H: 10, Data: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateCanvasItem(ctx, CanvasItem{ProjectID: p.ID, Type: "note", W: 10, H: 10, Data: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateCanvasEdge(ctx, CanvasEdge{ProjectID: p.ID, From: a.ID, To: b.ID}); err != nil {
		t.Fatal(err)
	}
	db.Index(ctx, "project", p.ID, p.Name, "")

	if err := db.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetProject(ctx, p.ID); err != ErrNotFound {
		t.Fatalf("project still there: %v", err)
	}
	if err := db.DeleteProject(ctx, p.ID); err != ErrNotFound {
		t.Fatalf("second delete: %v", err)
	}

	tables, err := db.idList(ctx, `SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c ON c.name='project_id' WHERE m.type='table' AND m.name<>'event'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) < 6 {
		t.Fatalf("expected project_id columns in several tables, found %v", tables)
	}
	for _, table := range tables {
		var left int
		if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE project_id=?`, table), p.ID).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != 0 {
			t.Errorf("%s still has %d row(s) for the deleted project", table, left)
		}
	}
	var fkErrors int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fkErrors); err != nil {
		t.Fatal(err)
	}
	if fkErrors != 0 {
		t.Fatalf("%d foreign key violation(s) after delete", fkErrors)
	}

	k, err := db.GetAgent(ctx, kitten.ID)
	if err != nil || k.ProjectID != "" {
		t.Fatalf("kitten after delete: %+v %v", k, err)
	}
	if ts, _ := db.ListTasks(ctx, kitten.ID); len(ts) != 0 {
		t.Errorf("tasks of the archived cat survive: %d", len(ts))
	}
	if bs, _ := db.ListBoops(ctx); len(bs) != 0 {
		t.Errorf("boops of the archived cat survive: %d", len(bs))
	}
	var sessions, feedOpen int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session WHERE agent_id=?`, kitten.ID).Scan(&sessions)
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM feed_item WHERE agent_id=? AND state='open'`, kitten.ID).Scan(&feedOpen)
	if sessions != 0 || feedOpen != 0 {
		t.Errorf("archived cat keeps %d session(s), %d open feed item(s)", sessions, feedOpen)
	}
	var outSessions int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session WHERE agent_id=?`, outsider.ID).Scan(&outSessions)
	if outSessions != 1 {
		t.Errorf("cat of another project lost its transcript: %d session(s)", outSessions)
	}
	v, err := db.GetAgent(ctx, visitor.ID)
	if err != nil || len(v.ProjectIDs) != 1 || v.ProjectIDs[0] != other.ID {
		t.Fatalf("visitor access set: %+v %v", v, err)
	}
}
