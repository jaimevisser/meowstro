package core

import (
	"context"
	"sync"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Concurrent callers for one card (a cat's terminal_send and the user opening it) must get the same
// shell: before EnsureCanvasTerminal was serialised each could start its own, splitting the terminal.
func TestEnsureCanvasTerminalStartsOneShell(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	p, err := m.CreateProject(ctx, "p1", "none", "")
	if err != nil {
		t.Fatal(err)
	}
	it, err := m.DB.CreateCanvasItem(ctx, store.CanvasItem{ProjectID: p.ID, Type: "terminal", Data: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	ids := make([]string, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			id, err := m.EnsureCanvasTerminal(ctx, it.ID)
			if err != nil {
				t.Error(err)
			}
			ids[i] = id
		}()
	}
	close(start)
	wg.Wait()
	t.Cleanup(func() {
		if p := m.PTY(ids[0]); p != nil {
			p.Kill()
		}
	})
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("concurrent callers got different shells: %v", ids)
		}
	}
	m.mu.Lock()
	live := len(m.ptys)
	m.mu.Unlock()
	if live != 1 {
		t.Fatalf("%d shells started for one card", live)
	}
}
