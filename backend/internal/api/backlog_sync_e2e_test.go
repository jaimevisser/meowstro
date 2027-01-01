package api_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Slice 2 of docs/design/sync-node-local-state.md: the backlog is shared, and a claim is an entry in a claim log
// that every node resolves the same way (the earliest claim wins, the loser is told).

// backlogWorld: a project made on a, a Purrvisor Ann on a and two (Bob, Cid) on b, all with access to it.
func backlogWorld(t *testing.T, a, b *env) (proj store.Project, ann, bob, cid store.Agent) {
	t.Helper()
	var accA, accB store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake-a"}, &accA)
	b.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake-b"}, &accB)
	a.must("POST", "/projects", map[string]any{"name": "shared-backlog"}, &proj)
	a.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Ann", "project_ids": []string{proj.ID}, "account_id": accA.ID}, &ann)
	if st := b.syncRun(); len(st.Parked) != 0 {
		t.Fatalf("parked on b: %v", st.Parked)
	}
	b.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Bob", "project_ids": []string{proj.ID}, "account_id": accB.ID}, &bob)
	b.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Cid", "project_ids": []string{proj.ID}, "account_id": accB.ID}, &cid)
	if st := a.syncRun(); len(st.Parked) != 0 {
		t.Fatalf("parked on a: %v", st.Parked)
	}
	return
}

func (e *env) backlogItem(id string) store.BacklogItem {
	e.t.Helper()
	var it store.BacklogItem
	e.must("GET", "/backlog/"+id, nil, &it)
	return it
}

func (e *env) claimHead(id string) string {
	e.t.Helper()
	var h string
	if err := e.m.DB.QueryRowContext(context.Background(), `SELECT status||'|'||COALESCE(claimed_by,'')||'|'||COALESCE(work_item_id,'')||'|'||COALESCE(claim_head,'') FROM backlog_item WHERE id=?`, id).Scan(&h); err != nil {
		e.t.Fatal(err)
	}
	return h
}

func TestBacklogSharedAcrossNodes(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	proj, ann, bob, _ := backlogWorld(t, a, b)
	base := "/projects/" + proj.ID + "/backlog"

	// an item captured on A, with a dependency, is on B with the same id; an edit on B comes back to A
	var first, second store.BacklogItem
	a.must("POST", base, map[string]any{"title": "first", "priority": 3, "labels": []string{"x"}}, &first)
	a.must("POST", base, map[string]any{"title": "second", "depends_on": []string{first.ID}}, &second)
	b.syncRun()
	if got := b.backlogItem(second.ID); got.Title != "second" || len(got.DependsOn) != 1 || got.DependsOn[0] != first.ID || !got.Blocked || got.Status != "open" {
		t.Fatalf("on B: %+v", got)
	}
	b.must("PATCH", "/backlog/"+first.ID, map[string]any{"text": "details from B", "priority": 7}, nil)
	a.syncRun()
	if got := a.backlogItem(first.ID); got.Text != "details from B" || got.Priority != 7 || got.Title != "first" || len(got.Labels) != 1 {
		t.Fatalf("edit from B on A: %+v", got)
	}

	// Ann claims on A: B shows the claim (same work item); B cannot claim it for Ann, and Bob finds it taken
	var res struct {
		Item     store.BacklogItem `json:"item"`
		WorkItem store.WorkItem    `json:"work_item"`
	}
	a.must("POST", "/backlog/"+first.ID+"/claim", map[string]any{"agent_id": ann.ID}, &res)
	b.syncRun()
	if got := b.backlogItem(first.ID); got.Status != "claimed" || got.ClaimedBy != ann.ID || got.WorkItemID != res.WorkItem.ID || len(got.LostClaims) != 0 {
		t.Fatalf("claim on B: %+v", got)
	}
	if a.claimHead(first.ID) != b.claimHead(first.ID) {
		t.Fatalf("heads: A %s B %s", a.claimHead(first.ID), b.claimHead(first.ID))
	}
	if code, er := b.code("POST", "/backlog/"+second.ID+"/claim", map[string]any{"agent_id": ann.ID}); code != 409 || er.Error.Code != "replica" {
		t.Fatalf("claim for a replica Purrvisor: %d %+v", code, er)
	}
	if code, _ := b.code("POST", "/backlog/"+first.ID+"/claim", map[string]any{"agent_id": bob.ID}); code != 409 {
		t.Fatalf("claim of a claimed item: %d", code)
	}
	// Ann finishes it on A: done on B too, and the dependent is unblocked there
	a.must("POST", "/work/"+res.WorkItem.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	b.syncRun()
	if got := b.backlogItem(first.ID); got.Status != "done" || got.ClaimedBy != ann.ID || got.DoneAt == 0 {
		t.Fatalf("done on B: %+v", got)
	}
	if got := b.backlogItem(second.ID); got.Blocked {
		t.Fatalf("still blocked on B: %+v", got)
	}
	if a.claimHead(first.ID) != b.claimHead(first.ID) {
		t.Fatalf("heads after done: A %s B %s", a.claimHead(first.ID), b.claimHead(first.ID))
	}
	// a delete on B removes it on A
	b.must("DELETE", "/backlog/"+second.ID, nil, nil)
	a.syncRun()
	if code := a.do("GET", "/backlog/"+second.ID, nil, nil); code != 404 {
		t.Fatalf("deleted item on A: %d", code)
	}
	if st := a.syncRun(); len(st.Parked) != 0 {
		t.Fatalf("parked: %v", st.Parked)
	}
}

func TestBacklogClaimPartition(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ctx := context.Background()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	proj, ann, bob, cid := backlogWorld(t, a, b)
	base := "/projects/" + proj.ID + "/backlog"
	add := func(title string) store.BacklogItem {
		var it store.BacklogItem
		a.must("POST", base, map[string]any{"title": title}, &it)
		return it
	}
	queued, running, cancelled, x, y := add("queued loser"), add("running loser"), add("cancel wins"), add("x"), add("y")
	// Bob is busy, so a claim queues behind his active item; Cid is idle, so his claim starts at once
	var busy store.WorkItem
	b.must("POST", "/agents/"+bob.ID+"/work", map[string]any{"text": "say busy"}, &busy)
	b.syncRun()
	b.waitOn("Bob busy", func() bool {
		w, err := b.m.DB.GetWorkItem(ctx, busy.ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && b.settled(bob.ID)
	})

	// ---- partition ----
	a.stop()
	b.stop()
	_, wa1, err := a.m.ClaimBacklog(ctx, queued.ID, ann.ID) // Ann first on every item she claims
	if err != nil {
		t.Fatal(err)
	}
	_, wa2, err := a.m.ClaimBacklog(ctx, running.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.PatchBacklog(ctx, cancelled.ID, core.BacklogPatch{Status: ptr("cancelled")}); err != nil { // the user's cancel on A
		t.Fatal(err)
	}
	if _, err := a.m.AddBacklogDep(ctx, x.ID, y.ID); err != nil { // x -> y on A
		t.Fatal(err)
	}
	_, wb1, err := b.m.ClaimBacklog(ctx, queued.ID, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, wb2, err := b.m.ClaimBacklog(ctx, running.ID, cid.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, wb3, err := b.m.ClaimBacklog(ctx, cancelled.ID, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.m.AddBacklogDep(ctx, y.ID, x.ID); err != nil { // y -> x on B: a cycle once the nodes meet
		t.Fatal(err)
	}
	b.waitOn("Cid's claim running", func() bool {
		w, err := b.m.DB.GetWorkItem(ctx, wb2.ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && b.settled(cid.ID)
	})
	if w, _ := b.m.DB.GetWorkItem(ctx, wb1.ID); w.State != "queued" {
		t.Fatalf("Bob's claim should queue: %+v", w)
	}

	// ---- heal ----
	a.start()
	b.start()
	for _, e := range []*env{a, b, a, b} { // both ways, twice: a replay changes nothing
		if st := e.syncRun(); len(st.Parked) != 0 {
			t.Fatalf("parked: %v", st.Parked)
		}
	}
	// the same winner everywhere, with the loser listed
	for _, it := range []store.BacklogItem{queued, running, cancelled} {
		if a.claimHead(it.ID) != b.claimHead(it.ID) {
			t.Fatalf("%s: heads differ: A %s B %s", it.Title, a.claimHead(it.ID), b.claimHead(it.ID))
		}
	}
	for _, c := range []struct {
		it     store.BacklogItem
		status string
		by     string
		work   string
		loser  string
	}{{queued, "claimed", ann.ID, wa1.ID, bob.ID}, {running, "claimed", ann.ID, wa2.ID, cid.ID}, {cancelled, "cancelled", "", "", bob.ID}} {
		ia, ib := a.backlogItem(c.it.ID), b.backlogItem(c.it.ID)
		if ia.Status != c.status || ia.ClaimedBy != c.by || ia.WorkItemID != c.work || len(ia.LostClaims) != 1 || ia.LostClaims[0].AgentID != c.loser || ia.LostClaims[0].NodeID != b.m.NodeID {
			t.Fatalf("%s on A: %+v", c.it.Title, ia)
		}
		if ib.Status != ia.Status || ib.WorkItemID != ia.WorkItemID || len(ib.LostClaims) != 1 || ib.LostClaims[0] != ia.LostClaims[0] {
			t.Fatalf("%s on B: %+v, A %+v", c.it.Title, ib, ia)
		}
	}
	// the loser's queued items are cancelled without the hold; the running one is left alone, unlinked
	for _, id := range []string{wb1.ID, wb3.ID} {
		w, _ := b.m.DB.GetWorkItem(ctx, id)
		if w.State != "cancelled" || !strings.HasPrefix(w.BlockedReason, "claim lost to ") || w.BacklogID != "" {
			t.Fatalf("loser's queued item: %+v", w)
		}
	}
	if w, _ := b.m.DB.GetWorkItem(ctx, wb2.ID); w.State != "active" || w.BacklogID != "" {
		t.Fatalf("loser's running item: %+v", w)
	}
	for _, p := range []store.Agent{bob, cid} {
		if _, hold, _ := b.m.DB.WorkFlags(ctx, p.ID); hold {
			t.Fatalf("%s's queue is on hold", p.Name)
		}
	}
	if w, _ := b.m.DB.GetWorkItem(ctx, busy.ID); w.State != "active" {
		t.Fatalf("Bob's own work was touched: %+v", w)
	}
	// each loser is told once per lost claim, on its transcript and its feed; the winner is told nothing
	b.waitTranscript(bob.ID, "lost to Ann", "was cancelled (the queue is not on hold)")
	b.waitTranscript(bob.ID, "lost to the user's cancel")
	b.waitTranscript(cid.ID, "lost to Ann", "is no longer linked")
	if strings.Contains(a.transcript(ann.ID), "lost to") {
		t.Fatal("the winner was told")
	}
	if n := b.count(`SELECT COUNT(*) FROM feed_item WHERE kind='purr' AND title LIKE 'Backlog claim lost:%' AND agent_id IN (?,?)`, bob.ID, cid.ID); n != 3 {
		t.Fatalf("%d lost-claim purrs", n)
	}
	if n := b.count(`SELECT COUNT(*) FROM backlog_claim WHERE lost=1`); n != 0 {
		t.Fatalf("%d lost claims unhandled", n)
	}
	// the loser's cancel reached A as a replica row, and appended nothing to the log
	a.syncRun()
	if w, err := a.m.DB.GetWorkItem(ctx, wb1.ID); err != nil || w.State != "cancelled" || !w.Replica {
		t.Fatalf("loser's item on A: %+v %v", w, err)
	}
	// lineage: Cid stops his unlinked item; that cannot reopen the item Ann holds
	b.must("PATCH", "/work/"+wb2.ID, map[string]any{"state": "cancelled"}, nil)
	a.syncRun()
	if got := a.backlogItem(running.ID); got.Status != "claimed" || got.ClaimedBy != ann.ID {
		t.Fatalf("a loser's stop reopened the item: %+v", got)
	}
	if a.claimHead(running.ID) != b.claimHead(running.ID) {
		t.Fatal("heads differ after the loser's stop")
	}

	// the dependency cycle the two nodes closed is flagged on both, the same way; one edge is ignored
	for _, e := range []*env{a, b} {
		ix, iy := e.backlogItem(x.ID), e.backlogItem(y.ID)
		if !ix.DepConflict || !iy.DepConflict || len(ix.DependsOn) != 1 || len(iy.DependsOn) != 1 || ix.Blocked == iy.Blocked {
			t.Fatalf("cycle on %s: x %+v y %+v", e.m.NodeID, ix, iy)
		}
		if ix.Blocked != a.backlogItem(x.ID).Blocked {
			t.Fatal("the nodes break the cycle differently")
		}
		if !ix.Blocked { // x -> y was born first (on A), so it holds and y -> x is ignored
			t.Fatalf("the older edge was ignored: x %+v y %+v", ix, iy)
		}
	}
}

func ptr[T any](v T) *T { return &v }
