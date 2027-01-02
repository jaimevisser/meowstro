package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// An explicit sync run that arrives while a pull is running must not return before a round that started after it
// has finished, even when the running round fails (a failed round does not repeat for a nudge, but it does for a
// waiting run). Before the fix the run returned with the failed round's partial data (TestOpsOfflineNodeCatchesUp,
// TestOwnedOfflineNodeCatchesUpOnCatHistory).
func TestSyncRunWaitsForItsOwnRoundAfterAFailedOne(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	t.Cleanup(m.Close)
	var cursors atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/mesh/cursors" && cursors.Add(1) == 1 {
			close(entered)
			<-release // the first round hangs here, then fails
		}
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	n := store.Node{ID: "PEER01", Name: "peer", URL: srv.URL}
	ctx := context.Background()
	if err := m.DB.UpsertNode(ctx, n); err != nil { // peer calls route by node id (internal/mesh)
		t.Fatal(err)
	}

	go m.SyncMemoryPeer(ctx, n) // a background pull (a nudge, a poll)
	<-entered
	done := make(chan struct{})
	go func() { m.syncPeer(ctx, n, true); close(done) }() // POST /sync/run meanwhile
	for deadline := time.Now().Add(10 * time.Second); ; runtime.Gosched() {
		m.sy.mu.Lock()
		asked := m.sy.again[n.ID]
		m.sy.mu.Unlock()
		if asked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sync run never asked for a round")
		}
	}
	close(release)
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the sync run did not return")
	}
	m.sy.mu.Lock()
	started, finished, running := m.sy.started[n.ID], m.sy.finished[n.ID], m.sy.running[n.ID]
	m.sy.mu.Unlock()
	if started != 2 || finished != 2 || running {
		t.Fatalf("want the failed round and the run's own round: started %d finished %d running %v", started, finished, running)
	}
	if c := cursors.Load(); c != 4 { // each round asks twice (memory, ops)
		t.Fatalf("/mesh/cursors asked %d times, want 4", c)
	}
}
