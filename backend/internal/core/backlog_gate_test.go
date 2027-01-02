package core

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

type gateEnv struct {
	t    *testing.T
	dir  string
	db   *store.DB
	m    *Manager
	ann  store.Agent
	p, q store.Project
}

// newGateEnv starts a manager (on clk when one is given, else the wall clock) with Purrvisor Ann on two projects.
func newGateEnv(t *testing.T, clk ...clock.Clock) *gateEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := Config{DataDir: dir, NodeName: "test", Version: "test", DockerProbe: noDocker}
	if len(clk) > 0 {
		cfg.Clock = clk[0]
	}
	m, err := New(cfg, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	ctx := context.Background()
	acc, _ := db.CreateAccount(ctx, store.Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	if err := db.SetAccountNode(ctx, acc.ID, m.NodeID, filepath.Join(dir, "home"), "ok"); err != nil {
		t.Fatal(err)
	}
	g := &gateEnv{t: t, dir: dir, db: db, m: m}
	g.p, _ = db.CreateProject(ctx, store.Project{Name: "primary"})
	g.q, _ = db.CreateProject(ctx, store.Project{Name: "secondary"})
	g.ann, err = db.CreateAgent(ctx, store.Agent{Name: "Ann", Kind: "purrvisor", ProjectIDs: []string{g.p.ID, g.q.ID}, NodeID: m.NodeID, AccountID: acc.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// busy makes the runner look like a chat turn is running: dispatches are queued in memory, not started.
func (g *gateEnv) busy(m *Manager) *runner {
	r := m.runnerFor(g.ann.ID)
	r.mu.Lock()
	r.running = true
	r.mu.Unlock()
	return r
}

// finishTurn lets the runner loop consume what waits (the "chat turn" ended).
func (g *gateEnv) finishTurn(m *Manager, r *runner) {
	if m.startTurnLoop() {
		go m.loop(g.ann.ID, r)
	}
}

func (g *gateEnv) claimNamed(project, text string) (store.BacklogItem, store.WorkItem) {
	g.t.Helper()
	ctx := context.Background()
	it, err := g.m.AddBacklog(ctx, project, "user", BacklogSpec{Text: text, AssigneeAgentID: g.ann.ID})
	if err != nil {
		g.t.Fatal(err)
	}
	it, w, err := g.m.ClaimBacklog(ctx, it.ID, g.ann.ID)
	if err != nil {
		g.t.Fatal(err)
	}
	return it, w
}

func (g *gateEnv) dropAccess() {
	g.t.Helper()
	if _, err := g.db.ExecContext(context.Background(), `DELETE FROM agent_project WHERE agent_id=? AND project_id=?`, g.ann.ID, g.q.ID); err != nil {
		g.t.Fatal(err)
	}
}

// providerSaw counts the provider turns whose input contained the item id (provider.Fake echoes "You said: ...").
func (g *gateEnv) providerSaw(workID string) int {
	ms, _ := g.db.ListMessages(context.Background(), g.ann.ID, 0, 1000)
	n := 0
	for _, m := range ms {
		if m.Role == "assistant" && strings.Contains(string(m.Content), "You said:") && strings.Contains(string(m.Content), "(id "+workID+",") {
			n++
		}
	}
	return n
}

func (g *gateEnv) work(id string) store.WorkItem {
	w, err := g.db.GetWorkItem(context.Background(), id)
	if err != nil {
		g.t.Fatal(err)
	}
	return w
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("timeout: %s", what)
}

func TestBacklogGateAccessLostWhilePending(t *testing.T) {
	t.Parallel()
	g := newGateEnv(t)
	ctx := context.Background()
	r := g.busy(g.m)
	b1, w1 := g.claimNamed(g.q.ID, "secondary job")
	_, wNext := g.claimNamed(g.p.ID, "primary job") // waits behind w1
	if g.work(w1.ID).State != "active" || g.work(w1.ID).DispatchedAt != 0 || g.work(wNext.ID).State != "queued" {
		t.Fatalf("setup: %+v", g.work(w1.ID))
	}
	g.dropAccess()
	g.finishTurn(g.m, r)

	waitFor(t, "the next eligible item is dispatched", func() bool { return g.providerSaw(wNext.ID) == 1 })
	w := g.work(w1.ID)
	if w.State != "cancelled" || !strings.Contains(w.BlockedReason, "no longer has access") {
		t.Fatalf("lost item: %s %q", w.State, w.BlockedReason)
	}
	if n := g.providerSaw(w1.ID); n != 0 {
		t.Fatalf("provider input was sent for the item without access (%d)", n)
	}
	if b, _ := g.db.GetBacklog(ctx, b1.ID); b.Status != "open" || b.WorkItemID != "" {
		t.Fatalf("backlog item should reopen: %+v", b)
	}
	if _, hold, _ := g.db.WorkFlags(ctx, g.ann.ID); hold {
		t.Fatal("a system cancel must not create a hold")
	}
	if g.work(wNext.ID).State != "active" {
		t.Fatalf("next: %s", g.work(wNext.ID).State)
	}
}

func TestBacklogGateUserHoldKept(t *testing.T) {
	t.Parallel()
	g := newGateEnv(t)
	ctx := context.Background()
	r := g.busy(g.m)
	_, w1 := g.claimNamed(g.q.ID, "secondary job")
	if err := g.db.SetWorkHold(ctx, g.ann.ID, true); err != nil { // the user cancelled something earlier
		t.Fatal(err)
	}
	g.dropAccess()
	g.finishTurn(g.m, r)
	waitFor(t, "cancelled", func() bool { return g.work(w1.ID).State == "cancelled" })
	if _, hold, _ := g.db.WorkFlags(ctx, g.ann.ID); !hold {
		t.Fatal("the user's hold was cleared")
	}
	if g.providerSaw(w1.ID) != 0 {
		t.Fatal("provider input sent")
	}
}

func TestBacklogGateRecoveryAfterRestart(t *testing.T) {
	t.Parallel()
	g := newGateEnv(t)
	ctx := context.Background()
	g.busy(g.m) // the item stays active and unacknowledged (dispatch_pending)
	b1, w1 := g.claimNamed(g.q.ID, "secondary job")
	g.dropAccess()
	// restart: a new manager on the same database recovers the pending dispatch
	m2, err := New(Config{DataDir: g.dir, NodeName: "test", Version: "test", DockerProbe: noDocker}, g.db, events.New(g.db))
	if err != nil {
		t.Fatal(err)
	}
	var closeM2 sync.Once
	defer closeM2.Do(m2.Close)
	m2.ResumeQueues()
	waitFor(t, "cancelled on recovery", func() bool { return g.work(w1.ID).State == "cancelled" })
	if g.providerSaw(w1.ID) != 0 {
		t.Fatal("provider input sent on recovery")
	}
	if b, _ := g.db.GetBacklog(ctx, b1.ID); b.Status != "open" {
		t.Fatalf("backlog item: %+v", b)
	}
	// the restarted manager must be gone before the second part: left running, it owns the same agent with an
	// idle runner and can start a turn on the next item before RedeliverWork on g.m sees it
	closeM2.Do(m2.Close)
	// redelivery by hand takes the same path
	g.restoreAccess()
	g.busy(g.m)
	_, w2 := g.claimNamed(g.q.ID, "again")
	g.dropAccess()
	if _, _, err := g.m.RedeliverWork(ctx, w2.ID); err != nil {
		t.Fatal(err)
	}
	if st := g.work(w2.ID).State; st != "cancelled" {
		t.Fatalf("redelivery of an item without access: %s", st)
	}
}

func (g *gateEnv) restoreAccess() {
	g.t.Helper()
	if _, err := g.db.ExecContext(context.Background(), `INSERT OR IGNORE INTO agent_project(agent_id,project_id,pos) VALUES(?,?,5)`, g.ann.ID, g.q.ID); err != nil {
		g.t.Fatal(err)
	}
}

func TestBacklogGateLookupErrorFailsClosed(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Now())
	g := newGateEnv(t, clk)
	retry := func() { // the failed lookup armed its retry timer: fire it
		t.Helper()
		if err := clk.WaitTimer(backlogGateRetry, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		clk.Advance(backlogGateRetry)
	}
	r := g.busy(g.m)
	_, w1 := g.claimNamed(g.p.ID, "primary job")
	var failing atomic.Bool
	failing.Store(true)
	var calls atomic.Int32
	g.m.backlogLookup = func(ctx context.Context, id string) (store.BacklogItem, bool, error) {
		if failing.Load() {
			calls.Add(1)
			return store.BacklogItem{}, false, errors.New("db hiccup")
		}
		return g.db.BacklogOfWork(ctx, id)
	}
	g.finishTurn(g.m, r)
	retry()
	waitFor(t, "the lookup was tried and retried", func() bool { return calls.Load() >= 2 })
	if w := g.work(w1.ID); w.State != "active" || w.DispatchedAt != 0 {
		t.Fatalf("item must stay pending: %+v", w)
	}
	if g.providerSaw(w1.ID) != 0 {
		t.Fatal("provider input sent while the lookup failed")
	}
	failing.Store(false)
	retry()
	waitFor(t, "delivered after the lookup works", func() bool { return g.providerSaw(w1.ID) == 1 })
}

func TestBacklogGatePatchedSourceRefCannotBypass(t *testing.T) {
	t.Parallel()
	g := newGateEnv(t)
	ctx := context.Background()
	r := g.busy(g.m)
	_, w1 := g.claimNamed(g.q.ID, "secondary job")
	forged, _ := json.Marshal(map[string]string{"kind": "backlog", "id": "x", "project_id": g.p.ID, "project_name": "primary"})
	if _, err := g.m.PatchWork(ctx, w1.ID, WorkPatch{SourceRef: forged}); err != nil {
		t.Fatal(err)
	}
	g.dropAccess()
	g.finishTurn(g.m, r)
	waitFor(t, "cancelled despite the forged source_ref", func() bool { return g.work(w1.ID).State == "cancelled" })
	if g.providerSaw(w1.ID) != 0 {
		t.Fatal("provider input sent")
	}
}

func TestBacklogGatePromptUsesAuthoritativeProject(t *testing.T) {
	t.Parallel()
	g := newGateEnv(t)
	ctx := context.Background()
	r := g.busy(g.m)
	_, w1 := g.claimNamed(g.q.ID, "secondary job")
	forged, _ := json.Marshal(map[string]string{"kind": "backlog", "id": "x", "project_id": g.p.ID, "project_name": "primary"})
	if _, err := g.m.PatchWork(ctx, w1.ID, WorkPatch{SourceRef: forged}); err != nil {
		t.Fatal(err)
	}
	g.finishTurn(g.m, r)
	waitFor(t, "delivered", func() bool { return g.providerSaw(w1.ID) == 1 })
	ms, _ := g.db.ListMessages(ctx, g.ann.ID, 0, 1000)
	want := "Project: secondary (" + g.q.ID + "). Do this work in the specified project."
	found := false
	for _, m := range ms {
		found = found || (m.Role == "assistant" && strings.Contains(string(m.Content), want))
	}
	if !found {
		t.Fatal("the prompt does not name the authoritative project")
	}
}

// The lost verdict reached through dispatchWork itself (complete → advance → dispatch → deliver → lose → dispatch)
// must not deadlock on the dispatch mutex.
func TestBacklogGateLostViaDispatchPath(t *testing.T) {
	t.Parallel()
	g := newGateEnv(t)
	ctx := context.Background()
	_, wa := g.claimNamed(g.p.ID, "first job") // dispatched at once
	_, wb := g.claimNamed(g.q.ID, "secondary job")
	_, wc := g.claimNamed(g.p.ID, "third job")
	if g.work(wb.ID).State != "queued" || g.work(wc.ID).State != "queued" {
		t.Fatal("setup: b and c must wait behind a")
	}
	g.dropAccess()
	done := make(chan error, 1)
	go func() {
		_, _, err := g.m.CompleteWork(ctx, wa.ID, WorkReceipt{Outcome: "ok"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock: CompleteWork did not return")
	}
	waitFor(t, "the item after the lost one is dispatched", func() bool { return g.providerSaw(wc.ID) == 1 })
	if w := g.work(wb.ID); w.State != "cancelled" || !strings.Contains(w.BlockedReason, "no longer has access") {
		t.Fatalf("lost item: %s %q", w.State, w.BlockedReason)
	}
	if g.providerSaw(wb.ID) != 0 {
		t.Fatal("provider input sent for the item without access")
	}
}
