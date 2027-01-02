package core

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

func TestBacklogServiceRules(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	bus := events.New(db)
	m, err := New(Config{DataDir: dir, NodeName: "test", Version: "test", DockerProbe: noDocker}, db, bus)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	acc, _ := db.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	p, _ := db.CreateProject(ctx, store.Project{Name: "p"})
	q, _ := db.CreateProject(ctx, store.Project{Name: "q"})
	ann, _ := db.CreateAgent(ctx, store.Agent{Name: "Ann", Kind: "purrvisor", ProjectIDs: []string{p.ID}, NodeID: m.NodeID, AccountID: acc.ID, Status: "idle"})
	kit, _ := db.CreateAgent(ctx, store.Agent{Name: "Kit", Kind: "agent", ProjectID: p.ID, NodeID: m.NodeID, AccountID: acc.ID, Status: "idle"})

	if _, err := m.AddBacklog(ctx, p.ID, "user", BacklogSpec{Text: " \n"}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("blank: %v", err)
	}
	if _, err := m.AddBacklog(ctx, p.ID, "user", BacklogSpec{Text: "x", AssigneeAgentID: kit.ID}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("kitten addressee: %v", err)
	}
	if _, err := m.AddBacklog(ctx, q.ID, ann.ID, BacklogSpec{Text: "x"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("agent without project access: %v", err)
	}
	if _, err := m.AddBacklog(ctx, p.ID, "user", BacklogSpec{Text: "x", Intent: "note"}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("note: %v", err)
	}
	b, err := m.AddBacklog(ctx, p.ID, ann.ID, BacklogSpec{Text: "  keep\n", Labels: []string{"x", "x"}})
	if err != nil || b.Text != "  keep\n" || b.CreatedBy != ann.ID || len(b.Labels) != 1 || b.Intent != "do" {
		t.Fatalf("add: %+v %v", b, err)
	}
	// the change is announced to the project
	evs, _ := db.ListEvents(ctx, 0, 500)
	found := false
	for _, e := range evs {
		found = found || e.Type == "backlog.updated" && e.ProjectID == p.ID
	}
	if !found {
		t.Fatal("no backlog.updated event")
	}
	st := "done"
	if b, err = m.PatchBacklog(ctx, b.ID, BacklogPatch{Status: &st}); err != nil || b.Status != "done" || b.DoneAt == 0 {
		t.Fatalf("mark done: %+v %v", b, err)
	}
	txt := "y"
	if _, err := m.PatchBacklog(ctx, b.ID, BacklogPatch{Text: &txt}); !errors.Is(err, ErrConflict) {
		t.Fatalf("edit of a done item: %v", err)
	}
	if _, _, err := m.ClaimBacklog(ctx, b.ID, kit.ID); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("kitten claim: %v", err)
	}
	if _, _, err := m.ClaimBacklog(ctx, b.ID, ann.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("claim of a done item: %v", err)
	}

	// reassigning (the callback must not need a second connection): valid and invalid, bounded by a deadline
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	open2, err := m.AddBacklog(dctx, p.ID, "user", BacklogSpec{Text: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := m.PatchBacklog(dctx, open2.ID, BacklogPatch{AssigneeAgentID: &ann.ID}); err != nil || b.AssigneeAgentID != ann.ID {
		t.Fatalf("valid reassignment: %+v %v", b, err)
	}
	if _, err := m.PatchBacklog(dctx, open2.ID, BacklogPatch{AssigneeAgentID: &kit.ID}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("kitten reassignment: %v", err)
	}
	none := ""
	if b, err := m.PatchBacklog(dctx, open2.ID, BacklogPatch{AssigneeAgentID: &none}); err != nil || b.AssigneeAgentID != "" {
		t.Fatalf("back to Anyone: %+v %v", b, err)
	}
	if dctx.Err() != nil {
		t.Fatal("deadline hit: a patch hung")
	}
}
