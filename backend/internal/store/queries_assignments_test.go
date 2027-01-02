package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAssignmentReplacesActiveAndPersists(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// The active assignment and the bound runs live in SQLite: a restarted node reads the same verification inputs.
func TestAssignmentSurvivesRestart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "meowstro.db")
	ctx := context.Background()
	db, err := openTest(path)
	if err != nil {
		t.Fatal(err)
	}
	n := Node{ID: NewID(), Name: "test", IsSelf: true, LastSeenAt: Now()}
	if err := db.UpsertNode(ctx, n); err != nil {
		t.Fatal(err)
	}
	acc, _ := db.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	proj, _ := db.CreateProject(ctx, Project{Name: "proj"})
	kit, _ := db.CreateAgent(ctx, Agent{Name: "Biscuit", Kind: "agent", ProjectID: proj.ID, NodeID: n.ID, AccountID: acc.ID})
	asg, err := db.CreateAssignment(ctx, Assignment{AgentID: kit.ID, Goal: "g", Kind: "code", Checks: []AssignmentCheck{{Label: "t", Command: "make"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateTask(ctx, Task{AgentID: kit.ID, Name: "t", Command: "make", Cwd: "/w", AssignmentID: &asg.ID, HeadStart: "h"}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = openTest(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := db.ActiveAssignment(ctx, kit.ID)
	if err != nil || got.ID != asg.ID || len(got.Checks) != 1 || got.Checks[0].Command != "make" {
		t.Fatalf("assignment after restart: %+v %v", got, err)
	}
	tasks, _ := db.ListTasks(ctx, kit.ID)
	if len(tasks) != 1 || tasks[0].AssignmentID == nil || *tasks[0].AssignmentID != asg.ID || tasks[0].HeadStart != "h" {
		t.Fatalf("bound task after restart: %+v", tasks)
	}
}
