package core

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

// An agent left "working" by a node restart has no process any more: starting the node resets it.
func TestRestartResetsWorkingAgents(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	m, err := New(Config{DataDir: dir, NodeName: "test", Version: "test"}, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	acc, err := db.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, status string) store.Agent {
		a, err := db.CreateAgent(ctx, store.Agent{Name: name, Kind: "agent", NodeID: m.NodeID, AccountID: acc.ID, Status: status})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	busy, waiting, idle := mk("Busy", "working"), mk("Waiting", "waiting"), mk("Idle", "idle")
	m.Close()

	m2, err := New(Config{DataDir: dir, NodeName: "test", Version: "test"}, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	get := func(id string) store.Agent { a, _ := db.GetAgent(ctx, id); return a }
	if a := get(busy.ID); a.Status != "idle" || a.StatusText != "interrupted" {
		t.Fatalf("working agent not reset: %+v", a)
	}
	if get(waiting.ID).Status != "waiting" || get(idle.ID).Status != "idle" {
		t.Fatal("other agents must be left alone")
	}
	msgs, _ := db.ListMessages(ctx, busy.ID, 0, 0)
	if len(msgs) != 1 || msgs[0].Role != "system" || !strings.Contains(string(msgs[0].Content), "Interrupted by a restart") {
		t.Fatalf("transcript: %+v", msgs)
	}
	if m, _ := db.ListMessages(ctx, idle.ID, 0, 0); len(m) != 0 {
		t.Fatal("idle agent got a note")
	}
}
