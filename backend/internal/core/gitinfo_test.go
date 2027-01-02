package core

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

// The git-info cache runs one refresh per cat at a time, reuses it within GitInfoTTL, refreshes after
// InvalidateGit, falls back to the last good values (marked stale, no revision) when a reader stops waiting, and
// starts nothing once the node is closing.
func TestGitInfoSingleFlightInvalidateAndStale(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var calls atomic.Int32
	var gate atomic.Pointer[chan struct{}] // non-nil: refreshes block until it is closed
	entered := make(chan struct{}, 8)
	m, err := New(Config{DataDir: dir, NodeName: "test", Version: "test", DockerProbe: noDocker, GitInfoHook: func(ctx context.Context, _ string) {
		calls.Add(1)
		entered <- struct{}{}
		if g := gate.Load(); g != nil {
			select {
			case <-*g:
			case <-ctx.Done():
			}
		}
	}}, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a := store.Agent{ID: "01TESTAGENT", WorktreePath: ""}

	g1 := make(chan struct{})
	gate.Store(&g1)
	var wg sync.WaitGroup
	res := make([]GitInfo, 2)
	for i := range res {
		wg.Add(1)
		go func() { defer wg.Done(); res[i] = m.GitInfo(ctx, a) }()
	}
	<-entered
	close(g1)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("concurrent readers ran %d refreshes, want 1", n)
	}
	for _, r := range res {
		if r.Stale || !r.Known {
			t.Fatalf("finished refresh read as %+v", r)
		}
	}
	if m.GitInfo(ctx, a); calls.Load() != 1 {
		t.Fatal("a read within GitInfoTTL refreshed again")
	}

	g2 := make(chan struct{})
	gate.Store(&g2)
	m.InvalidateGit(a.ID)
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan GitInfo, 1)
	go func() { done <- m.GitInfo(cctx, a) }()
	<-entered // the refresh after InvalidateGit is running and blocked
	cancel()
	var gi GitInfo
	select {
	case gi = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a reader whose context ended still waits for git")
	}
	if !gi.Stale || !gi.Known || gi.Rev.OK {
		t.Fatalf("stale read should be the last good values without a revision: %+v", gi)
	}
	if calls.Load() != 2 {
		t.Fatalf("InvalidateGit did not start a refresh (%d calls)", calls.Load())
	}
	close(g2)

	m.Close() // waits for the running refresh
	m.InvalidateGit(a.ID)
	if gi := m.GitInfo(ctx, a); !gi.Stale || calls.Load() != 2 {
		t.Fatalf("a closed node refreshed git (%d calls) or read fresh: %+v", calls.Load(), gi)
	}
}
