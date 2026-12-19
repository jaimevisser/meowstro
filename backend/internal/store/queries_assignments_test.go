package store

import (
	"context"
	"testing"
)

func TestAssignmentReplacesActiveAndPersists(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	kit, err := db.CreateAgent(ctx, Agent{Name: "Biscuit", Kind: "agent", ProjectID: p.ID, NodeID: n.ID, AccountID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	first, err := db.CreateAssignment(ctx, Assignment{AgentID: kit.ID, Goal: "fix A", Kind: "code", Checks: []AssignmentCheck{{Label: "test", Command: "go test ./..."}}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.CreateAssignment(ctx, Assignment{AgentID: kit.ID, Goal: "review B", Kind: "review"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Seq != 2 {
		t.Fatalf("seq %d", second.Seq)
	}
	active, err := db.ActiveAssignment(ctx, kit.ID)
	if err != nil || active.ID != second.ID || active.Checks == nil {
		t.Fatalf("active %+v %v", active, err)
	}
	old, _ := db.GetAssignment(ctx, first.ID)
	if old.State != "closed" || old.ClosedAt == nil {
		t.Fatalf("previous assignment not closed: %+v", old)
	}
	if err := db.AckAssignment(ctx, second.ID, AssignmentAck{By: "Whiskers", At: Now(), Note: "looks fine"}); err != nil {
		t.Fatal(err)
	}
	list, _ := db.ListAssignments(ctx, kit.ID)
	if len(list) != 2 || list[0].ID != second.ID || list[0].Ack == nil || list[0].Ack.By != "Whiskers" || list[1].Checks[0].Command != "go test ./..." {
		t.Fatalf("list %+v", list)
	}
	if _, err := db.ActiveAssignment(ctx, "nobody"); err != ErrNotFound {
		t.Fatalf("legacy cat should have no active assignment, got %v", err)
	}
}

func TestTaskBindingRoundTrip(t *testing.T) {
	db, n, a, p := setup(t)
	ctx := context.Background()
	kit, _ := db.CreateAgent(ctx, Agent{Name: "Biscuit", Kind: "agent", ProjectID: p.ID, NodeID: n.ID, AccountID: a.ID})
	asg, _ := db.CreateAssignment(ctx, Assignment{AgentID: kit.ID, Goal: "g", Kind: "code"})
	bound, err := db.CreateTask(ctx, Task{AgentID: kit.ID, Name: "t", Command: "make", Cwd: "/w", AssignmentID: &asg.ID, HeadStart: "abc", DirtyStart: 0})
	if err != nil {
		t.Fatal(err)
	}
	legacy, _ := db.CreateTask(ctx, Task{AgentID: kit.ID, Name: "old", Command: "make", Cwd: "/w"})
	if err := db.SetTaskEndRevision(ctx, bound.ID, "abc", 2); err != nil {
		t.Fatal(err)
	}
	gb, _ := db.GetTask(ctx, bound.ID)
	if gb.AssignmentID == nil || *gb.AssignmentID != asg.ID || gb.HeadStart != "abc" || gb.HeadEnd != "abc" || gb.DirtyEnd != 2 {
		t.Fatalf("bound task %+v", gb)
	}
	gl, _ := db.GetTask(ctx, legacy.ID)
	if gl.AssignmentID != nil {
		t.Fatalf("historical task must have no assignment: %+v", gl)
	}
}
