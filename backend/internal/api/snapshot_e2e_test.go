package api_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// compact simulates the oplog compaction of e: every own op is dropped and the horizon moves to the head, so a
// peer that has not seen them can only catch up through a snapshot.
func (e *env) compact() {
	e.t.Helper()
	e.sql(`INSERT OR REPLACE INTO oplog_horizon(origin,seq) SELECT origin,seq FROM sync_state`)
	e.sql(`DELETE FROM oplog WHERE origin=(SELECT origin FROM sync_state)`)
}

func pairLate(x, y *env) {
	x.must("POST", "/nodes", map[string]string{"url": y.url, "key": y.tok}, nil)
	y.must("POST", "/nodes", map[string]string{"url": x.url, "key": x.tok}, nil)
}

// A node that pairs after the peer compacted its oplog gets everything: shared rows, tombstones, a cat with its
// whole history. No secret travels.
func TestSnapshotLateJoinerGetsAllData(t *testing.T) {
	a, c := newEnv(t), newEnv(t)
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake", "env": map[string]string{"TOKEN": "SNAP-SECRET-789"}}, &acc)
	var p, gone store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &p)
	a.must("POST", "/projects", map[string]any{"name": "doomed"}, &gone)
	for i := 0; i < 520; i++ {
		if _, err := a.m.DB.CreateCanvasItem(context.Background(), store.CanvasItem{ProjectID: p.ID, Type: "note", X: float64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	a.must("PATCH", "/projects/"+p.ID, map[string]any{"context": "old news"}, nil)
	a.must("DELETE", "/projects/"+gone.ID, nil, nil)
	cat := a.spawnCat(p.ID, acc.ID, "Biscuit", "say hello snapshot")
	a.compact()

	pairLate(a, c)
	st := c.syncRun()
	if st.Peers[0].Ops.NeedsResync || st.Peers[0].Ops.Error != "" || st.Peers[0].Ops.Behind != 0 || len(st.Parked) != 0 {
		t.Fatalf("status: %+v parked %+v", st.Peers[0].Ops, st.Parked)
	}
	if pr, code := c.projectJSON(p.ID); code != 200 || pr.Context != "old news" {
		t.Fatalf("project: %d %+v", code, pr)
	}
	if _, code := c.projectJSON(gone.ID); code != 404 {
		t.Fatalf("the deleted project reached the joiner: %d", code)
	}
	if n := c.count(`SELECT COUNT(*) FROM canvas_item`); n != 520 {
		t.Fatalf("%d canvas items, want 520", n)
	}
	var got store.Agent
	c.must("GET", "/agents/"+cat.ID, nil, &got)
	if !got.Replica || got.NodeID != a.m.NodeID || got.Name != "Biscuit" {
		t.Fatalf("replica: %+v", got)
	}
	if ga, gc := strings.Join(a.messageIDs(cat.ID), ","), strings.Join(c.messageIDs(cat.ID), ","); ga == "" || ga != gc {
		t.Fatalf("transcripts differ:\nA %s\nC %s", ga, gc)
	}
	if n := c.count(`SELECT COUNT(*) FROM provider_account WHERE id=?`, acc.ID); n != 1 {
		t.Fatal("the account row should sync")
	}
	if n := c.count(`SELECT COUNT(*) FROM provider_account WHERE env LIKE '%SNAP-SECRET%'`); n != 0 {
		t.Fatal("an account env reached the joiner")
	}
	if n := c.count(`SELECT COUNT(*) FROM sync_snapshot`); n != 0 {
		t.Fatal("the snapshot state is not cleaned up")
	}
	// the node continues with ops from where the snapshot ended
	a.must("PATCH", "/projects/"+p.ID, map[string]any{"context": "after the snapshot"}, nil)
	c.syncRun()
	if pr, _ := c.projectJSON(p.ID); pr.Context != "after the snapshot" {
		t.Fatalf("ops after the snapshot: %+v", pr)
	}
}

// A paired node that was away longer than the horizon catches up: new rows, edits, deleted rows and deleted
// cats; its own rows survive.
func TestSnapshotNodeBehindTheHorizonCatchesUp(t *testing.T) {
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var p, doomed store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &p)
	a.must("POST", "/projects", map[string]any{"name": "doomed"}, &doomed)
	oldCat := a.spawnCat(p.ID, acc.ID, "Old", "say old")
	var mine store.Project
	b.must("POST", "/projects", map[string]any{"name": "from-b"}, &mine)
	syncBoth(a, b)
	if b.count(`SELECT COUNT(*) FROM agent WHERE id=?`, oldCat.ID) != 1 {
		t.Fatal("setup: B should hold the old cat")
	}
	b.stop()

	tick()
	a.must("PATCH", "/projects/"+p.ID, map[string]any{"context": "while you were out"}, nil)
	a.must("DELETE", "/projects/"+doomed.ID, nil, nil)
	a.sql(`DELETE FROM agent WHERE id=?`, oldCat.ID) // (the API only archives a cat)
	newCat := a.spawnCat(p.ID, acc.ID, "New", "say new")
	for i := 0; i < 5; i++ {
		a.m.DB.CreateCanvasItem(context.Background(), store.CanvasItem{ProjectID: p.ID, Type: "note", X: float64(i)})
	}
	a.compact()

	b.start()
	if st := b.syncRun(); st.Peers[0].Ops.NeedsResync || st.Peers[0].Ops.Error != "" {
		t.Fatalf("status: %+v", st.Peers[0].Ops)
	}
	if pr, _ := b.projectJSON(p.ID); pr.Context != "while you were out" {
		t.Fatalf("context %q", pr.Context)
	}
	if _, code := b.projectJSON(doomed.ID); code != 404 {
		t.Fatalf("deleted project still on B: %d", code)
	}
	if n := b.count(`SELECT COUNT(*) FROM agent WHERE id=?`, oldCat.ID); n != 0 {
		t.Fatal("the deleted cat is still on B")
	}
	if b.count(`SELECT COUNT(*) FROM agent WHERE id=?`, newCat.ID) != 1 || strings.Join(a.messageIDs(newCat.ID), ",") != strings.Join(b.messageIDs(newCat.ID), ",") {
		t.Fatal("the new cat did not arrive")
	}
	if n := b.count(`SELECT COUNT(*) FROM canvas_item WHERE project_id=?`, p.ID); n != 5 {
		t.Fatalf("%d canvas items", n)
	}
	if _, code := b.projectJSON(mine.ID); code != 200 {
		t.Fatal("B lost its own project")
	}
	// replaying changes nothing and A still gets B's row
	b.syncRun()
	a.syncRun()
	if _, code := a.projectJSON(mine.ID); code != 200 {
		t.Fatal("B's project did not reach A")
	}
}
