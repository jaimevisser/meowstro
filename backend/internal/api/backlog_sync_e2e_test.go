package api_test

import (
	"context"
	"path/filepath"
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
	beaten := add("claim beats cancel")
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
	_, wa3, err := a.m.ClaimBacklog(ctx, beaten.ID, ann.ID)
	if err != nil {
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
	if _, err := b.m.PatchBacklog(ctx, beaten.ID, core.BacklogPatch{Status: ptr("cancelled")}); err != nil { // the user's cancel on B, after Ann's claim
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
		if ia.Status != c.status || ia.ClaimedBy != c.by || ia.WorkItemID != c.work || len(ia.LostClaims) != 1 || ia.LostClaims[0].AgentID != c.loser || ia.LostClaims[0].NodeID != b.m.NodeID || ia.LostClaims[0].Kind != "claim" {
			t.Fatalf("%s on A: %+v", c.it.Title, ia)
		}
		if ib.Status != ia.Status || ib.WorkItemID != ia.WorkItemID || len(ib.LostClaims) != 1 || ib.LostClaims[0] != ia.LostClaims[0] {
			t.Fatalf("%s on B: %+v, A %+v", c.it.Title, ib, ia)
		}
	}
	// the user's cancel on B lost to Ann's earlier claim: the item stays Ann's and the cancel is listed (kind cancel)
	for _, e := range []*env{a, b} {
		got := e.backlogItem(beaten.ID)
		if got.Status != "claimed" || got.ClaimedBy != ann.ID || got.WorkItemID != wa3.ID || len(got.LostClaims) != 1 {
			t.Fatalf("claim beats cancel on %s: %+v", e.m.NodeID, got)
		}
		if lc := got.LostClaims[0]; lc.Kind != "cancel" || lc.AgentID != "" || lc.AgentName != "" || lc.NodeID != b.m.NodeID || lc.At == 0 {
			t.Fatalf("losing cancel on %s: %+v", e.m.NodeID, lc)
		}
	}
	if a.claimHead(beaten.ID) != b.claimHead(beaten.ID) {
		t.Fatal("heads differ for the losing cancel")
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

// TestBacklogDeletedWhileClaimedElsewhere: the user deletes items on A while Purrvisors on B claim them (the
// nodes cannot see each other, so A's refusal to delete a claimed item cannot apply). The delete wins on both: A drops
// B's claim entries without parking them, and B cancels the queued claim's work item (no hold) and unlinks the
// running one, telling each claimer once. An item A sees as claimed cannot be deleted there.
func TestBacklogDeletedWhileClaimedElsewhere(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ctx := context.Background()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	proj, _, bob, cid := backlogWorld(t, a, b)
	base := "/projects/" + proj.ID + "/backlog"
	add := func(title string) store.BacklogItem {
		var it store.BacklogItem
		a.must("POST", base, map[string]any{"title": title}, &it)
		return it
	}
	queued, running, guarded := add("queued claim"), add("running claim"), add("claimed first")
	var busy store.WorkItem
	b.must("POST", "/agents/"+bob.ID+"/work", map[string]any{"text": "say busy"}, &busy)
	b.syncRun()
	b.waitOn("Bob busy", func() bool {
		w, err := b.m.DB.GetWorkItem(ctx, busy.ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && b.settled(bob.ID)
	})

	// ---- partition: A deletes two items, B claims them ----
	a.stop()
	b.stop()
	for _, it := range []store.BacklogItem{queued, running} {
		if err := a.m.RemoveBacklog(ctx, it.ID); err != nil {
			t.Fatal(err)
		}
	}
	_, wq, err := b.m.ClaimBacklog(ctx, queued.ID, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, wr, err := b.m.ClaimBacklog(ctx, running.ID, cid.ID)
	if err != nil {
		t.Fatal(err)
	}
	b.waitOn("Cid's claim running", func() bool {
		w, err := b.m.DB.GetWorkItem(ctx, wr.ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && b.settled(cid.ID)
	})

	// ---- heal: A hears of the claims after its delete, B of the delete after its claims ----
	a.start()
	b.start()
	for _, e := range []*env{a, b, a, b} {
		if st := e.syncRun(); len(st.Parked) != 0 {
			t.Fatalf("parked on %s: %v", e.m.NodeID, st.Parked)
		}
	}
	for _, e := range []*env{a, b} {
		for _, it := range []store.BacklogItem{queued, running} {
			if code := e.do("GET", "/backlog/"+it.ID, nil, nil); code != 404 {
				t.Fatalf("%s on %s: %d", it.Title, e.m.NodeID, code)
			}
		}
		if n := e.count(`SELECT COUNT(*) FROM backlog_claim WHERE item_id IN (?,?)`, queued.ID, running.ID); n != 0 {
			t.Fatalf("%d dangling claim entries on %s", n, e.m.NodeID)
		}
		if n := e.count(`SELECT COUNT(*) FROM backlog_claim_gone`); n != 0 {
			t.Fatalf("%d deleted claims unhandled on %s", n, e.m.NodeID)
		}
	}
	// B: the queued claim is cancelled without the hold, the running one keeps running, linked to nothing
	w, _ := b.m.DB.GetWorkItem(ctx, wq.ID)
	if w.State != "cancelled" || !strings.HasPrefix(w.BlockedReason, "backlog item deleted on ") || w.BacklogID != "" {
		t.Fatalf("queued claim's item: %+v", w)
	}
	if w, _ := b.m.DB.GetWorkItem(ctx, wr.ID); w.State != "active" || w.BacklogID != "" {
		t.Fatalf("running claim's item: %+v", w)
	}
	for _, p := range []store.Agent{bob, cid} {
		if _, hold, _ := b.m.DB.WorkFlags(ctx, p.ID); hold {
			t.Fatalf("%s's queue is on hold", p.Name)
		}
	}
	if w, _ := b.m.DB.GetWorkItem(ctx, busy.ID); w.State != "active" {
		t.Fatalf("Bob's own work was touched: %+v", w)
	}
	b.waitTranscript(bob.ID, "queued claim", "was deleted on", "was cancelled (the queue is not on hold)")
	b.waitTranscript(cid.ID, "running claim", "was deleted on", "finishing it completes nothing")
	if n := b.count(`SELECT COUNT(*) FROM feed_item WHERE kind='purr' AND title LIKE 'Backlog item deleted:%' AND agent_id IN (?,?)`, bob.ID, cid.ID); n != 2 {
		t.Fatalf("%d deleted-item purrs", n)
	}
	// the cancel reached A as an ordinary replica row; Cid stopping his unlinked item appends nothing anywhere
	a.syncRun()
	if w, err := a.m.DB.GetWorkItem(ctx, wq.ID); err != nil || w.State != "cancelled" || !w.Replica {
		t.Fatalf("queued claim's item on A: %+v %v", w, err)
	}
	b.must("PATCH", "/work/"+wr.ID, map[string]any{"state": "cancelled"}, nil)
	for _, e := range []*env{a, b} {
		if st := e.syncRun(); len(st.Parked) != 0 {
			t.Fatalf("parked after the stop on %s: %v", e.m.NodeID, st.Parked)
		}
		if n := e.count(`SELECT COUNT(*) FROM backlog_claim WHERE item_id IN (?,?)`, queued.ID, running.ID); n != 0 {
			t.Fatalf("entries after the stop on %s: %d", e.m.NodeID, n)
		}
	}
	if n := b.count(`SELECT COUNT(*) FROM feed_item WHERE kind='purr' AND title LIKE 'Backlog item deleted:%'`); n != 2 {
		t.Fatalf("told again: %d purrs", n)
	}

	// once A sees a claim, it refuses the delete (and so does B)
	b.must("POST", "/backlog/"+guarded.ID+"/claim", map[string]any{"agent_id": bob.ID}, nil) // (Cid's stop held his queue)
	a.syncRun()
	if got := a.backlogItem(guarded.ID); got.Status != "claimed" || got.ClaimedBy != bob.ID {
		t.Fatalf("claim on A: %+v", got)
	}
	for _, e := range []*env{a, b} {
		if code, _ := e.code("DELETE", "/backlog/"+guarded.ID, nil); code != 409 {
			t.Fatalf("delete of a claimed item on %s: %d", e.m.NodeID, code)
		}
	}
}

// TestBacklogClaimLogSeededOnUpgrade: a node whose backlog predates the claim log (claimed, done, marked done,
// cancelled and open items written as plain columns, not synced) upgrades: the migration seeds the log, the
// backfill ships it, and a new peer shows the same claims and heads. A claim the seed made can then finish.
func TestBacklogClaimLogSeededOnUpgrade(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	a := newEnvOpts(t, envOpts{dataDir: dir})
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake-a"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "old-backlog"}, &proj)
	var ann store.Agent
	a.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Ann", "project_ids": []string{proj.ID}, "account_id": acc.ID}, &ann)
	base := "/projects/" + proj.ID + "/backlog"
	add := func(title string) store.BacklogItem {
		var it store.BacklogItem
		a.must("POST", base, map[string]any{"title": title}, &it)
		return it
	}
	open, claimed, done, marked, cancelled := add("open"), add("claimed"), add("done"), add("marked done"), add("cancelled")
	type claimRes struct {
		WorkItem store.WorkItem `json:"work_item"`
	}
	var dw, cw claimRes
	a.must("POST", "/backlog/"+done.ID+"/claim", map[string]any{"agent_id": ann.ID}, &dw)
	a.waitOn("Ann on the first claim", func() bool {
		w, err := a.m.DB.GetWorkItem(ctx, dw.WorkItem.ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && a.settled(ann.ID)
	})
	a.must("POST", "/work/"+dw.WorkItem.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	a.must("POST", "/backlog/"+claimed.ID+"/claim", map[string]any{"agent_id": ann.ID}, &cw)
	a.waitOn("Ann on the second claim", func() bool {
		w, err := a.m.DB.GetWorkItem(ctx, cw.WorkItem.ID)
		return err == nil && w.State == "active" && w.DispatchedAt != 0 && a.settled(ann.ID)
	})
	a.must("PATCH", "/backlog/"+marked.ID, map[string]any{"status": "done"}, nil)
	a.must("PATCH", "/backlog/"+cancelled.ID, map[string]any{"status": "cancelled"}, nil)
	items := []store.BacklogItem{open, claimed, done, marked, cancelled}
	want := map[string]store.BacklogItem{}
	for _, it := range items {
		want[it.ID] = a.backlogItem(it.ID)
	}
	if want[claimed.ID].Status != "claimed" || want[done.ID].Status != "done" || want[done.ID].ClaimedBy != ann.ID || want[marked.ID].Status != "done" || want[cancelled.ID].Status != "cancelled" {
		t.Fatalf("before the upgrade: %+v", want)
	}

	// stop the node and take its database back to before the claim log: no log, the backlog not synced yet
	a.srv.Close()
	a.m.Close()
	a.m.DB.Close()
	db, err := store.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP TRIGGER backlog_item_claim_gone`, `DROP TABLE backlog_claim_gone`,
		`DROP TRIGGER backlog_work_done`, `DROP TRIGGER backlog_work_cancelled`, `DROP TRIGGER backlog_work_deleted`,
		`DROP VIEW backlog_claim_newid`, `DROP TABLE backlog_claim`, `ALTER TABLE backlog_item DROP COLUMN claim_head`,
		`CREATE TRIGGER backlog_work_done AFTER UPDATE OF state ON work_item BEGIN SELECT 1; END`,
		`CREATE TRIGGER backlog_work_cancelled AFTER UPDATE OF state ON work_item BEGIN SELECT 1; END`,
		`CREATE TRIGGER backlog_work_deleted AFTER DELETE ON work_item BEGIN SELECT 1; END`,
		`CREATE TRIGGER backlog_work_moved AFTER UPDATE OF agent_id ON work_item BEGIN SELECT 1; END`,
		`DELETE FROM schema_migrations WHERE name IN ('202701011600_backlog_claim.sql','202701011700_backlog_claim_gone.sql')`,
		`DELETE FROM oplog WHERE tbl IN ('backlog_item','backlog_dep','backlog_claim')`,
		`DELETE FROM crdt_clock WHERE tbl IN ('backlog_item','backlog_dep','backlog_claim')`,
		`DELETE FROM sync_backfill WHERE tbl IN ('backlog_item','backlog_dep','backlog_claim')`,
		`UPDATE sync_state SET schema_hash=''`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE 'sync\_backlog%' ESCAPE '\'`)
	if err != nil {
		t.Fatal(err)
	}
	var trig []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		trig = append(trig, n)
	}
	rows.Close()
	for _, n := range trig {
		if _, err := db.Exec(`DROP TRIGGER ` + n); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	// the upgraded node starts on the same data (the migration runs), and a new node pairs with it
	a = newEnvOpts(t, envOpts{dataDir: dir})
	if n := a.count(`SELECT COUNT(*) FROM backlog_claim WHERE node_id=?`, a.m.NodeID); n != 5 { // claimed, done (claim + done), marked, cancelled
		t.Fatalf("%d seeded entries of this node", n)
	}
	if n := a.count(`SELECT COUNT(*) FROM backlog_claim WHERE node_id<>?`, a.m.NodeID); n != 0 {
		t.Fatalf("%d seeded entries of another node", n)
	}
	b := newEnv(t)
	a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
	b.must("POST", "/nodes", map[string]string{"url": a.url, "key": a.tok}, nil)
	for _, e := range []*env{b, a, b} {
		if st := e.syncRun(); len(st.Parked) != 0 {
			t.Fatalf("parked on %s: %v", e.m.NodeID, st.Parked)
		}
	}
	for _, it := range items {
		w, ga, gb := want[it.ID], a.backlogItem(it.ID), b.backlogItem(it.ID)
		for _, g := range []store.BacklogItem{ga, gb} {
			if g.Status != w.Status || g.ClaimedBy != w.ClaimedBy || g.WorkItemID != w.WorkItemID || g.ClaimedAt != w.ClaimedAt || g.DoneAt != w.DoneAt || len(g.LostClaims) != 0 {
				t.Fatalf("%s after the upgrade: %+v, want %+v", it.Title, g, w)
			}
		}
		if a.claimHead(it.ID) != b.claimHead(it.ID) {
			t.Fatalf("%s: heads differ: A %s B %s", it.Title, a.claimHead(it.ID), b.claimHead(it.ID))
		}
	}
	for _, c := range []struct{ id, log string }{
		{open.ID, ""},
		{claimed.ID, claimed.ID + "-claim>claim"},
		{done.ID, done.ID + "-claim>claim " + done.ID + "-done>done"},
		{marked.ID, marked.ID + "-done>done"},
		{cancelled.ID, cancelled.ID + "-cancel>cancel"},
	} {
		for _, e := range []*env{a, b} {
			var got string
			if err := e.m.DB.QueryRowContext(ctx, `SELECT COALESCE(group_concat(id||'>'||kind, ' '),'') FROM (SELECT * FROM backlog_claim WHERE item_id=? AND node_id=? ORDER BY hlc)`, c.id, a.m.NodeID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != c.log {
				t.Fatalf("log of %s on %s: %q, want %q", c.id, e.m.NodeID, got, c.log)
			}
		}
	}
	// the seeded claim finishes like any other: done on both, on the same head
	a.must("POST", "/work/"+cw.WorkItem.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	if st := b.syncRun(); len(st.Parked) != 0 {
		t.Fatalf("parked: %v", st.Parked)
	}
	if got := b.backlogItem(claimed.ID); got.Status != "done" || got.ClaimedBy != ann.ID || got.WorkItemID != cw.WorkItem.ID {
		t.Fatalf("seeded claim finished, on B: %+v", got)
	}
	if a.claimHead(claimed.ID) != b.claimHead(claimed.ID) {
		t.Fatalf("heads after done: A %s B %s", a.claimHead(claimed.ID), b.claimHead(claimed.ID))
	}
}

func ptr[T any](v T) *T { return &v }
