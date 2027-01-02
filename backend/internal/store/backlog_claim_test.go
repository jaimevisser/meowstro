package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
)

// Slice 2 of docs/design/sync-node-local-state.md: the backlog claim log and its materialiser.

func entry(id, parent, kind, agent, node, hlc string) ClaimEntry {
	return ClaimEntry{ID: id, ParentID: parent, Kind: kind, AgentID: agent, WorkItemID: "w-" + id, NodeID: node, HLC: hlc, At: 1}
}

func pathIDs(p []ClaimEntry) string {
	s := ""
	for _, e := range p {
		s += e.ID + ","
	}
	return s
}

// permute calls f with every ordering of es.
func permute(es []ClaimEntry, f func([]ClaimEntry)) {
	var rec func(int)
	rec = func(k int) {
		if k == len(es) {
			f(append([]ClaimEntry{}, es...))
			return
		}
		for i := k; i < len(es); i++ {
			es[k], es[i] = es[i], es[k]
			rec(k + 1)
			es[k], es[i] = es[i], es[k]
		}
	}
	rec(0)
}

func TestResolveClaimsIsOrderFree(t *testing.T) {
	t.Parallel()
	// A and B claim from the same (empty) head; B's loser releases its claim and A's claim is finished; a cancel
	// from C loses to A's claim too; an entry whose parent never arrived hangs off nothing.
	es := []ClaimEntry{
		entry("ca", "", "claim", "ann", "A", "0000000000010-0000-A"),
		entry("cb", "", "claim", "bob", "B", "0000000000012-0000-B"),
		entry("xc", "", "cancel", "", "C", "0000000000011-0000-C"),
		entry("rb", "cb", "release", "bob", "B", "0000000000020-0000-B"),
		entry("cb2", "rb", "claim", "bob", "B", "0000000000021-0000-B"),
		entry("da", "ca", "done", "ann", "A", "0000000000030-0000-A"),
		entry("orph", "missing", "claim", "bob", "B", "0000000000001-0000-B"),
	}
	want, cb2 := "ca,da,", es[4]
	permute(es, func(p []ClaimEntry) {
		path := ResolveClaims(p)
		if got := pathIDs(path); got != want {
			t.Fatalf("path %s, want %s (order %s)", got, want, pathIDs(p))
		}
		s := stateOfPath(path)
		if s.Status != "done" || s.ClaimedBy != "ann" || s.WorkItem != "w-ca" || s.Head != "da" {
			t.Fatalf("state %+v", s)
		}
		lost := lostClaimEntries(p, path)
		if pathIDs(lost) != "orph,cb,cb2," {
			t.Fatalf("lost %s", pathIDs(lost))
		}
		if w, ok := winnerOver(p, path, cb2); !ok || w.ID != "ca" {
			t.Fatalf("winner over cb2: %+v %v", w, ok)
		}
	})
	// equal hlcs: the lower node id wins
	tie := []ClaimEntry{entry("x", "", "claim", "bob", "B", "0000000000010-0000-Z"), entry("y", "", "claim", "ann", "A", "0000000000010-0000-Z")}
	if got := pathIDs(ResolveClaims(tie)); got != "y," {
		t.Fatalf("tie: %s", got)
	}
	// a release follows its own claim, so it can never overtake a later claim; an open head is open
	seq := []ClaimEntry{entry("c1", "", "claim", "ann", "A", "0000000000010-0000-A"), entry("r1", "c1", "release", "ann", "A", "0000000000011-0000-A"),
		entry("c2", "r1", "claim", "bob", "B", "0000000000005-0000-B")}
	if s := stateOfPath(ResolveClaims(seq)); s.Status != "claimed" || s.ClaimedBy != "bob" {
		t.Fatalf("lineage: %+v", s)
	}
	if s := stateOfPath(ResolveClaims(seq[:2])); s.Status != "open" || s.ClaimedBy != "" || s.Head != "r1" {
		t.Fatalf("released: %+v", s)
	}
}

// claimWorld: a project with an item, Ann (a Purrvisor on A) and Bob (one on B), known to both nodes.
func claimWorld(t *testing.T) (a, b *DB, item BacklogItem, ann, bob Agent) {
	t.Helper()
	ctx := context.Background()
	a, b = syncDB(t, "NODEA"), syncDB(t, "NODEB")
	a.UpsertNode(ctx, Node{ID: "NODEA", Name: "a", IsSelf: true, LastSeenAt: Now()})
	b.UpsertNode(ctx, Node{ID: "NODEB", Name: "b", IsSelf: true, LastSeenAt: Now()})
	acc, err := a.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	proj, _ := a.CreateProject(ctx, Project{Name: "p"})
	if ann, err = a.CreateAgent(ctx, Agent{Name: "Ann", Kind: "purrvisor", ProjectID: proj.ID, NodeID: "NODEA", AccountID: acc.ID, Status: "idle"}); err != nil {
		t.Fatal(err)
	}
	if item, err = a.AddBacklog(ctx, BacklogItem{ProjectID: proj.ID, Title: "the job", Intent: "do", CreatedBy: "user"}); err != nil {
		t.Fatal(err)
	}
	if _, pk, _ := ship(t, a, b, "NODEA"); pk != 0 {
		t.Fatalf("parked %v", mustParked(b))
	}
	if bob, err = b.CreateAgent(ctx, Agent{Name: "Bob", Kind: "purrvisor", ProjectID: proj.ID, NodeID: "NODEB", AccountID: acc.ID, Status: "idle"}); err != nil {
		t.Fatal(err)
	}
	if _, pk, _ := ship(t, b, a, "NODEB"); pk != 0 {
		t.Fatalf("parked %v", mustParked(a))
	}
	return
}

type claimRow struct {
	Status, ClaimedBy, WorkItem, Head string
	ClaimedAt, DoneAt                 int64
}

func claimColsOf(t *testing.T, db *DB, id string) claimRow {
	t.Helper()
	var c claimRow
	if err := db.QueryRow(`SELECT status,COALESCE(claimed_by,''),COALESCE(work_item_id,''),COALESCE(claim_head,''),claimed_at,done_at FROM backlog_item WHERE id=?`, id).
		Scan(&c.Status, &c.ClaimedBy, &c.WorkItem, &c.Head, &c.ClaimedAt, &c.DoneAt); err != nil {
		t.Fatal(err)
	}
	return c
}

// rematerialise checks that the columns a local write (trigger or Go) left are exactly what the log says.
func rematerialise(t *testing.T, db *DB, id string) claimRow {
	t.Helper()
	before := claimColsOf(t, db, id)
	if err := db.MaterialiseAllClaims(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := claimColsOf(t, db, id); after != before {
		t.Fatalf("local write left %+v, the log says %+v", before, after)
	}
	return before
}

func TestClaimLogLocalWritesMatchTheMaterialiser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, item, ann, _ := claimWorld(t)
	_, w, err := a.ClaimBacklog(ctx, item.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c := rematerialise(t, a, item.ID); c.Status != "claimed" || c.ClaimedBy != ann.ID || c.WorkItem != w.ID || c.ClaimedAt == 0 {
		t.Fatalf("claimed: %+v", c)
	}
	// the work item is cancelled: the trigger appends a release and reopens the item
	if _, _, err := a.CancelWorkNoHold(ctx, w.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if c := rematerialise(t, a, item.ID); c.Status != "open" || c.ClaimedBy != "" || c.WorkItem != "" || c.ClaimedAt != 0 {
		t.Fatalf("released: %+v", c)
	}
	// claimed again and finished: the trigger appends done
	_, w2, err := a.ClaimBacklog(ctx, item.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Exec(`UPDATE work_item SET state='done' WHERE id=?`, w2.ID); err != nil {
		t.Fatal(err)
	}
	if c := rematerialise(t, a, item.ID); c.Status != "done" || c.ClaimedBy != ann.ID || c.WorkItem != w2.ID || c.DoneAt == 0 {
		t.Fatalf("done: %+v", c)
	}
	log, _ := a.ClaimLog(ctx, item.ID)
	if got := pathIDs(ResolveClaims(log)); len(log) != 4 || got == "" {
		t.Fatalf("log: %+v", log)
	}
	kinds := ""
	for _, e := range ResolveClaims(log) {
		kinds += e.Kind + ","
		if e.NodeID != "NODEA" || len(e.ID) != 26 {
			t.Fatalf("entry %+v", e)
		}
	}
	if kinds != "claim,release,claim,done," {
		t.Fatalf("lineage %s", kinds)
	}
	// a user status on an item that is not claimed is a log entry too
	other, _ := a.AddBacklog(ctx, BacklogItem{ProjectID: item.ProjectID, Title: "other", Intent: "do", CreatedBy: "user"})
	if _, err := a.UpdateBacklog(ctx, other.ID, func(b *BacklogItem) error { b.Status = "cancelled"; return nil }); err != nil {
		t.Fatal(err)
	}
	if c := rematerialise(t, a, other.ID); c.Status != "cancelled" {
		t.Fatalf("cancelled: %+v", c)
	}
	if ok, err := a.SetBacklogStatusIf(ctx, other.ID, "cancelled", "open"); err != nil || !ok {
		t.Fatalf("reopen: %v %v", ok, err)
	}
	if c := rematerialise(t, a, other.ID); c.Status != "open" || c.Head == "" {
		t.Fatalf("reopened: %+v", c)
	}
}

func TestClaimPartitionEarliestWins(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, item, ann, bob := claimWorld(t)
	// both claim while they cannot see each other; Ann first
	_, wa, err := a.ClaimBacklog(ctx, item.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, wb, err := b.ClaimBacklog(ctx, item.ID, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	// the loser releases its claim before it hears of the winner: that release is on the losing branch
	if _, _, err := b.ReleaseBacklog(ctx, item.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, wb, err = b.ClaimBacklog(ctx, item.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, pk, _ := ship(t, a, b, "NODEA"); pk != 0 {
		t.Fatalf("parked on B: %v", mustParked(b))
	}
	if _, pk, _ := ship(t, b, a, "NODEB"); pk != 0 {
		t.Fatalf("parked on A: %v", mustParked(a))
	}
	ca, cb := claimColsOf(t, a, item.ID), claimColsOf(t, b, item.ID)
	if ca != cb || ca.Status != "claimed" || ca.ClaimedBy != ann.ID || ca.WorkItem != wa.ID {
		t.Fatalf("heads differ or wrong winner:\nA %+v\nB %+v", ca, cb)
	}
	// B marked its two lost claims; A marks nothing (they are not its claims)
	if n := count(t, b, `SELECT COUNT(*) FROM backlog_claim WHERE lost=1`); n != 2 {
		t.Fatalf("B marked %d lost claims", n)
	}
	if n := count(t, a, `SELECT COUNT(*) FROM backlog_claim WHERE lost<>0`); n != 0 {
		t.Fatalf("A marked %d", n)
	}
	// both show the same lost claims
	ia, _ := a.GetBacklog(ctx, item.ID)
	ib, _ := b.GetBacklog(ctx, item.ID)
	if len(ia.LostClaims) != 2 || fmt.Sprint(ia.LostClaims) != fmt.Sprint(ib.LostClaims) || ia.LostClaims[0].AgentID != bob.ID || ia.LostClaims[0].AgentName != "Bob" {
		t.Fatalf("lost claims: A %+v B %+v", ia.LostClaims, ib.LostClaims)
	}
	// B handles them: its queued work item is cancelled without the hold, no release is appended, the item stays Ann's
	ids, _ := b.LostClaimsToHandle(ctx)
	var outcomes []string
	for _, id := range ids {
		p, ok, err := b.HandleLostClaim(ctx, id)
		if err != nil || !ok {
			t.Fatalf("handle: %v %v", ok, err)
		}
		if p.WinnerAgentID != ann.ID || p.WinnerNodeID != "NODEA" || p.WinnerAgentName != "Ann" {
			t.Fatalf("winner: %+v", p)
		}
		outcomes = append(outcomes, p.Outcome)
	}
	if fmt.Sprint(outcomes) != "[gone cancelled]" {
		t.Fatalf("outcomes %v", outcomes)
	}
	w, _ := b.GetWorkItem(ctx, wb.ID)
	if w.State != "cancelled" || w.BlockedReason != "claim lost to Ann on node NODEA" || w.BacklogID != "" {
		t.Fatalf("loser item %+v", w)
	}
	if _, hold, _ := b.WorkFlags(ctx, bob.ID); hold {
		t.Fatal("the loser's queue is on hold")
	}
	if c := claimColsOf(t, b, item.ID); c != ca {
		t.Fatalf("cancelling the loser changed the item: %+v", c)
	}
	if ids, _ := b.LostClaimsToHandle(ctx); len(ids) != 0 {
		t.Fatal("handled twice")
	}
}

func TestClaimArrivalOrderAndReplayGiveTheSameHead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, item, ann, bob := claimWorld(t)
	_, wa, _ := a.ClaimBacklog(ctx, item.ID, ann.ID)
	b.ClaimBacklog(ctx, item.ID, bob.ID)
	a.Exec(`UPDATE work_item SET state='done' WHERE id=?`, wa.ID)
	opsOf := func(db *DB, origin string) []Op {
		ops, _, err := db.OpsAfter(ctx, origin, 0, 1000, 1<<22)
		if err != nil {
			t.Fatal(err)
		}
		return ops
	}
	fromA, fromB := opsOf(a, "NODEA"), opsOf(b, "NODEB")
	reversed := func(ops []Op) []Op {
		out := make([]Op, len(ops))
		for i, o := range ops {
			out[len(ops)-1-i] = o
		}
		return out
	}
	heads := map[string]claimRow{}
	for name, order := range map[string][][]Op{"ab": {fromA, fromB}, "ba": {fromB, fromA}, "ab-reversed": {reversed(fromA), reversed(fromB)}} {
		db, err := openTest(filepath.Join(t.TempDir(), name+".db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.SyncInstall(ctx, "NODEC"); err != nil {
			t.Fatal(err)
		}
		for _, ops := range order {
			if _, _, _, err := db.ApplyOps(ctx, ops[0].Origin, ops, Now()); err != nil {
				t.Fatal(err)
			}
		}
		db.RetryParked(ctx)
		if p := mustParked(db); len(p) != 0 {
			t.Fatalf("%s: parked %v", name, p)
		}
		heads[name] = claimColsOf(t, db, item.ID)
		// replay: materialising again changes nothing
		heads[name+"-replay"] = rematerialise(t, db, item.ID)
	}
	want := claimColsOf(t, a, item.ID)
	if want.Status != "done" || want.ClaimedBy != ann.ID {
		t.Fatalf("A: %+v", want)
	}
	for name, h := range heads {
		if h != want {
			t.Fatalf("%s: %+v, want %+v", name, h, want)
		}
	}
}

func TestClaimLogRejectsForgedEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, item, ann, _ := claimWorld(t)
	_, _, err := a.ClaimBacklog(ctx, item.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	ship(t, a, b, "NODEA")
	log, _ := a.ClaimLog(ctx, item.ID)
	real := log[0]
	hlc := func(n int, node string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`"%013d-%04d-%s"`, 1, n, node)) // earlier than any real claim: it would win
	}
	row := func(id, node, agent, kind string, h json.RawMessage) map[string]json.RawMessage {
		return map[string]json.RawMessage{"id": json.RawMessage(`"` + id + `"`), "item_id": json.RawMessage(`"` + item.ID + `"`), "parent_id": json.RawMessage(`null`),
			"kind": json.RawMessage(`"` + kind + `"`), "agent_id": json.RawMessage(`"` + agent + `"`), "work_item_id": json.RawMessage(`"W"`), "node_id": json.RawMessage(`"` + node + `"`),
			"hlc": h, "at": json.RawMessage(`1`)}
	}
	forged := []Op{
		// C claims for Ann, who runs on A
		{Origin: "NODEC", Seq: 1, HLC: fmt.Sprintf("%013d-0000-NODEC", Now()), Table: "backlog_claim", PK: "F1", Op: "put", Ins: true, Cols: row("F1", "NODEC", ann.ID, "claim", hlc(1, "NODEC"))},
		// C writes an entry in A's name
		{Origin: "NODEC", Seq: 2, HLC: fmt.Sprintf("%013d-0001-NODEC", Now()), Table: "backlog_claim", PK: "F2", Op: "put", Ins: true, Cols: row("F2", "NODEA", ann.ID, "claim", hlc(2, "NODEA"))},
		// C rewrites A's real entry as its own cancel
		{Origin: "NODEC", Seq: 3, HLC: fmt.Sprintf("%013d-0002-NODEC", Now()), Table: "backlog_claim", PK: real.ID, Op: "put", Ins: true, Cols: row(real.ID, "NODEC", "", "cancel", hlc(3, "NODEC"))},
		// a cancel (any node may cancel) with an hlc C did not issue
		{Origin: "NODEC", Seq: 4, HLC: fmt.Sprintf("%013d-0003-NODEC", Now()), Table: "backlog_claim", PK: "F4", Op: "put", Ins: true, Cols: row("F4", "NODEC", "", "cancel", hlc(4, "NODEA"))},
		// C finishes Ann's claim
		{Origin: "NODEC", Seq: 5, HLC: fmt.Sprintf("%013d-0004-NODEC", Now()), Table: "backlog_claim", PK: "F5", Op: "put", Ins: true, Cols: row("F5", "NODEC", ann.ID, "done", hlc(5, "NODEC"))},
	}
	forged[4].Cols["parent_id"] = json.RawMessage(`"` + real.ID + `"`)
	before := claimColsOf(t, b, item.ID)
	if _, _, _, err := b.ApplyOps(ctx, "NODEC", forged, Now()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, b, `SELECT COUNT(*) FROM backlog_claim WHERE id LIKE 'F%' OR node_id='NODEC'`); n != 0 {
		t.Fatalf("%d forged entries stored", n)
	}
	if after := claimColsOf(t, b, item.ID); after != before || after.ClaimedBy != ann.ID {
		t.Fatalf("forged entries changed the item: %+v -> %+v", before, after)
	}
	rej := 0
	for _, p := range mustParked(b) {
		if p.Rejected {
			rej++
		}
	}
	if rej != 5 {
		t.Fatalf("%d rejected, want 5: %+v", rej, mustParked(b))
	}
}

func TestClaimLogSeededByTheMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := openTest(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SyncInstall(ctx, "NODEA"); err != nil {
		t.Fatal(err)
	}
	proj, _ := db.CreateProject(ctx, Project{Name: "p"})
	// back to the schema before 202701011600: claim columns written directly
	for _, q := range []string{
		`DROP TRIGGER backlog_item_claim_gone`, `DROP TABLE backlog_claim_gone`,
		`DELETE FROM schema_migrations WHERE name='202701011700_backlog_claim_gone.sql'`,
		`DROP TRIGGER backlog_work_done`, `DROP TRIGGER backlog_work_cancelled`, `DROP TRIGGER backlog_work_deleted`,
		`DROP VIEW backlog_claim_newid`, `DROP TABLE backlog_claim`, `ALTER TABLE backlog_item DROP COLUMN claim_head`,
		`CREATE TRIGGER backlog_work_done AFTER UPDATE OF state ON work_item BEGIN SELECT 1; END`,
		`CREATE TRIGGER backlog_work_cancelled AFTER UPDATE OF state ON work_item BEGIN SELECT 1; END`,
		`CREATE TRIGGER backlog_work_deleted AFTER DELETE ON work_item BEGIN SELECT 1; END`,
		`CREATE TRIGGER backlog_work_moved AFTER UPDATE OF agent_id ON work_item BEGIN SELECT 1; END`,
		`DELETE FROM schema_migrations WHERE name='202701011600_backlog_claim.sql'`,
		`INSERT INTO backlog_item(id,project_id,text,status,created_at) VALUES('OPEN','` + proj.ID + `','o','open',1)`,
		`INSERT INTO backlog_item(id,project_id,text,status,claimed_by,work_item_id,claimed_at,created_at) VALUES('CLAIMED','` + proj.ID + `','c','claimed','ANN','W1',1000,1)`,
		`INSERT INTO backlog_item(id,project_id,text,status,claimed_by,work_item_id,claimed_at,done_at,created_at) VALUES('DONE','` + proj.ID + `','d','done','ANN','W2',1000,2000,1)`,
		`INSERT INTO backlog_item(id,project_id,text,status,done_at,created_at) VALUES('MARKED','` + proj.ID + `','m','done',3000,1)`,
		`INSERT INTO backlog_item(id,project_id,text,status,created_at) VALUES('CANCELLED','` + proj.ID + `','x','cancelled',5)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	want := map[string]claimRow{}
	for _, id := range []string{"OPEN", "CLAIMED", "DONE", "MARKED", "CANCELLED"} {
		c := claimColsOf2(t, db, id)
		want[id] = c
	}
	db.Close()
	if db, err = openTest(path); err != nil { // runs 202701011600
		t.Fatal(err)
	}
	defer db.Close()
	for id, w := range want {
		got := claimColsOf(t, db, id)
		head := got.Head
		got.Head = ""
		if got != w {
			t.Fatalf("%s after the migration: %+v, want %+v", id, got, w)
		}
		if (head == "") != (id == "OPEN") {
			t.Fatalf("%s head %q", id, head)
		}
	}
	// the seeded log materialises to the same columns, with this node's id and hlcs from the timestamps
	rematerialise(t, db, "DONE")
	for _, id := range []string{"CLAIMED", "DONE", "MARKED", "CANCELLED"} {
		if got := claimColsOf(t, db, id); got.Status != want[id].Status || got.ClaimedBy != want[id].ClaimedBy || got.WorkItem != want[id].WorkItem {
			t.Fatalf("%s rematerialised: %+v", id, got)
		}
	}
	if s := str(t, db, `SELECT group_concat(id||'>'||kind||'@'||hlc, ' ') FROM (SELECT * FROM backlog_claim WHERE item_id='DONE' ORDER BY hlc)`); s != "DONE-claim>claim@0000000001000-0000-NODEA DONE-done>done@0000000002000-0001-NODEA" {
		t.Fatalf("seeded log: %s", s)
	}
}

// claimColsOf2 reads the claim columns of a database from before claim_head existed.
func claimColsOf2(t *testing.T, db *DB, id string) claimRow {
	t.Helper()
	var c claimRow
	if err := db.QueryRow(`SELECT status,COALESCE(claimed_by,''),COALESCE(work_item_id,''),claimed_at,done_at FROM backlog_item WHERE id=?`, id).
		Scan(&c.Status, &c.ClaimedBy, &c.WorkItem, &c.ClaimedAt, &c.DoneAt); err != nil {
		t.Fatal(err)
	}
	return c
}

// TestClaimOfADeletedItem: A deletes the item while B claims it. On A, B's entry is dropped (the delete wins), not
// parked; an entry that arrives before the delete is known fails and is retried, then dropped. On B the delete
// records B's live claim (backlog_claim_gone), which HandleGoneClaim settles once: the queued work item is cancelled
// without the hold, naming the deleting node.
func TestClaimOfADeletedItem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, item, _, bob := claimWorld(t)
	if err := a.DeleteBacklog(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	_, wb, err := b.ClaimBacklog(ctx, item.ID, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A without its tombstone (as a node that never saw the item's delete): the entry's item is missing, so it parks
	var tomb string
	a.QueryRow(`SELECT hlc FROM crdt_clock WHERE tbl='backlog_item' AND pk=? AND col='_deleted'`, item.ID).Scan(&tomb)
	if tomb == "" {
		t.Fatal("no tombstone for a local delete")
	}
	a.Exec(`DELETE FROM crdt_clock WHERE tbl='backlog_item' AND pk=?`, item.ID)
	if _, pk, _ := ship(t, b, a, "NODEB"); pk == 0 {
		t.Fatal("an entry for an unknown item did not park")
	}
	a.Exec(`INSERT INTO crdt_clock(tbl,pk,col,hlc) VALUES('backlog_item',?,'_deleted',?)`, item.ID, tomb)
	if n, _, err := a.RetryParked(ctx); err != nil || n == 0 {
		t.Fatalf("retry: %d %v", n, err)
	}
	if p := mustParked(a); len(p) != 0 {
		t.Fatalf("still parked: %+v", p)
	}
	if n := count(t, a, `SELECT COUNT(*) FROM backlog_claim WHERE item_id=?`, item.ID); n != 0 {
		t.Fatalf("%d entries of a deleted item on A", n)
	}
	// B hears of the delete: its claim is recorded before the cascade takes the log
	if _, pk, _ := ship(t, a, b, "NODEA"); pk != 0 {
		t.Fatalf("parked on B: %v", mustParked(b))
	}
	if n := count(t, b, `SELECT COUNT(*) FROM backlog_claim WHERE item_id=?`, item.ID); n != 0 {
		t.Fatalf("%d entries left on B", n)
	}
	ids, _ := b.GoneClaimsToHandle(ctx)
	if len(ids) != 1 {
		t.Fatalf("gone claims %v", ids)
	}
	p, ok, err := b.HandleGoneClaim(ctx, ids[0])
	if err != nil || !ok || !p.ItemDeleted || p.Outcome != "cancelled" || p.WinnerNodeID != "NODEA" || p.AgentID != bob.ID || p.WorkItemID != wb.ID || p.Title != "the job" {
		t.Fatalf("handled: %+v %v %v", p, ok, err)
	}
	w, _ := b.GetWorkItem(ctx, wb.ID)
	if w.State != "cancelled" || w.BlockedReason != GoneClaimReason(nodeLabel(t, b, "NODEA")) || w.BacklogID != "" {
		t.Fatalf("work item %+v", w)
	}
	if _, hold, _ := b.WorkFlags(ctx, bob.ID); hold {
		t.Fatal("the claimer's queue is on hold")
	}
	if _, ok, _ := b.HandleGoneClaim(ctx, ids[0]); ok {
		t.Fatal("handled twice")
	}
	if ids, _ := b.GoneClaimsToHandle(ctx); len(ids) != 0 {
		t.Fatalf("left: %v", ids)
	}
}

func nodeLabel(t *testing.T, db *DB, id string) string {
	t.Helper()
	var n string
	if db.QueryRow(`SELECT name FROM node WHERE id=?`, id).Scan(&n) != nil || n == "" {
		return id
	}
	return n
}
