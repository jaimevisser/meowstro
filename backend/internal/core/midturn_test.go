package core

import (
	"context"
	"sync"
	"testing"
)

// A mid-turn message is claimed by exactly one of many concurrent tool calls, and only mid-turn-eligible prompts
// are taken; the rest stay queued for the turn loop.
func TestTakeMidTurnExactlyOnce(t *testing.T) {
	t.Parallel()
	m, cat, _ := maskTestCat(t) // a real cat: the rider is masked with its vault, and not taken without it
	r := m.runnerFor(cat.ID)
	r.mu.Lock()
	r.running = true // a turn is running (no loop goroutine: nothing consumes the queue here)
	r.queue = []queuedPrompt{{text: "note"}, {text: "answer", midTurn: "fenced answer"}, {text: "later"}}
	r.mu.Unlock()

	var mu sync.Mutex
	var got []string
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			texts := m.TakeMidTurn(context.Background(), cat.ID)
			mu.Lock()
			got = append(got, texts...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(got) != 1 || got[0] != "fenced answer" {
		t.Fatalf("taken %q, want exactly one fenced answer", got)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.queue) != 2 || r.queue[0].text != "note" || r.queue[1].text != "later" {
		t.Fatalf("queue left %+v", r.queue)
	}
	r.running = false
}

// No running turn (or no runner at all): nothing is taken.
func TestTakeMidTurnNeedsARunningTurn(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	if got := m.TakeMidTurn(context.Background(), "nobody"); got != nil {
		t.Fatalf("got %q", got)
	}
	r := m.runnerFor("cat")
	r.queue = []queuedPrompt{{text: "answer", midTurn: "fenced"}}
	if got := m.TakeMidTurn(context.Background(), "cat"); got != nil || len(r.queue) != 1 {
		t.Fatalf("got %q, queue %d", got, len(r.queue))
	}
}
