package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

// Sync slice 0 (docs/design/sync-node-local-state.md): composite keys in LWW mode, the AfterApply hook, and the
// applying guard of app triggers. No real table uses composite LWW keys yet, so the tests register test-only
// tables for their duration (these tests stay serial, and Go runs parallel tests only after every serial one, so swapping the global registry is safe here).

const compositeDDL = `
CREATE TABLE zz_pair (a TEXT NOT NULL, b TEXT NOT NULL, v TEXT, w INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (a, b));
CREATE TABLE zz_edge (a TEXT NOT NULL, b TEXT NOT NULL, PRIMARY KEY (a, b));`

// withTestTables adds test tables to the registry until the test ends; call it before opening any DB.
func withTestTables(t *testing.T, tables ...syncTable) {
	t.Helper()
	saved := syncTables
	syncTables = append(append([]syncTable{}, saved...), tables...)
	t.Cleanup(func() { syncTables = saved })
}

var (
	zzPair = syncTable{Name: "zz_pair", PK: "a", PKCols: []string{"a", "b"}, Cols: []string{"v", "w"}}
	zzEdge = syncTable{Name: "zz_edge", PK: "a", PKCols: []string{"a", "b"}}
)

// compositeDB opens a node whose schema has the test tables (they must exist before the triggers are generated).
func compositeDB(t *testing.T, origin string) *DB {
	t.Helper()
	db, err := openTest(filepath.Join(t.TempDir(), "n.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(compositeDDL); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncInstall(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	return db
}

type pairRow struct {
	V string
	W int
}

func pairs(t *testing.T, db *DB) map[string]pairRow {
	t.Helper()
	rows, err := db.Query(`SELECT a||'/'||b, COALESCE(v,''), w FROM zz_pair`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]pairRow{}
	for rows.Next() {
		var k string
		var r pairRow
		rows.Scan(&k, &r.V, &r.W)
		out[k] = r
	}
	return out
}

func edges(t *testing.T, db *DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT a||'/'||b FROM zz_edge ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		rows.Scan(&k)
		out = append(out, k)
	}
	return out
}

func mustExec(t *testing.T, db *DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func TestOplogCompositeKeyLWW(t *testing.T) {
	withTestTables(t, zzPair, zzEdge)
	a, b := compositeDB(t, "NODEA"), compositeDB(t, "NODEB")

	// insert: the op's pk is "a/b" and the row arrives with both key columns
	mustExec(t, a, `INSERT INTO zz_pair(a,b,v,w) VALUES('x','y','one',1)`)
	mustExec(t, a, `INSERT INTO zz_pair(a,b,v) VALUES('x','z','two')`)
	if n, p, ch := ship(t, a, b, "NODEA"); n != 2 || p != 0 || len(ch) != 2 || ch[0].PK != "x/y" || ch[0].Kind != "ins" {
		t.Fatalf("applied %d parked %d changes %+v", n, p, ch)
	}
	if got := pairs(t, b); !reflect.DeepEqual(got, map[string]pairRow{"x/y": {"one", 1}, "x/z": {"two", 0}}) {
		t.Fatalf("b has %v", got)
	}

	// edit: per-column LWW on a composite row; concurrent edits of different columns both survive,
	// the same column converges on the later hlc
	mustExec(t, a, `UPDATE zz_pair SET v='a-edit' WHERE a='x' AND b='y'`)
	mustExec(t, b, `UPDATE zz_pair SET w=7 WHERE a='x' AND b='y'`)
	mustExec(t, a, `UPDATE zz_pair SET v='a-late' WHERE a='x' AND b='z'`)
	mustExec(t, b, `UPDATE zz_pair SET v='b-later' WHERE a='x' AND b='z'`)
	ship(t, a, b, "NODEA")
	ship(t, b, a, "NODEB")
	want := map[string]pairRow{"x/y": {"a-edit", 7}, "x/z": {"b-later", 0}}
	for name, db := range map[string]*DB{"a": a, "b": b} {
		if got := pairs(t, db); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s not converged: %v", name, got)
		}
	}

	// delete wins over a concurrent edit (later hlc), on both nodes
	mustExec(t, a, `DELETE FROM zz_pair WHERE a='x' AND b='y'`)
	mustExec(t, b, `UPDATE zz_pair SET v='lost' WHERE a='x' AND b='y'`)
	ship(t, a, b, "NODEA")
	ship(t, b, a, "NODEB")
	for name, db := range map[string]*DB{"a": a, "b": b} {
		if _, ok := pairs(t, db)["x/y"]; ok {
			t.Fatalf("%s still has the deleted row", name)
		}
	}

	// resurrect: a newer insert of the same key brings the row back everywhere
	mustExec(t, b, `INSERT INTO zz_pair(a,b,v,w) VALUES('x','y','again',3)`)
	ship(t, b, a, "NODEB")
	ship(t, a, b, "NODEA")
	want = map[string]pairRow{"x/y": {"again", 3}, "x/z": {"b-later", 0}}
	for name, db := range map[string]*DB{"a": a, "b": b} {
		if got := pairs(t, db); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s after resurrect: %v", name, got)
		}
	}

	// a key change moves the row: a delete of the old pk plus an insert of the new one
	mustExec(t, a, `UPDATE zz_pair SET b='q', v='moved' WHERE a='x' AND b='z'`)
	ship(t, a, b, "NODEA")
	want = map[string]pairRow{"x/y": {"again", 3}, "x/q": {"moved", 0}}
	if got := pairs(t, b); !reflect.DeepEqual(got, want) {
		t.Fatalf("b after key change: %v", got)
	}

	// replay changes nothing
	ops, _, _ := a.OpsAfter(context.Background(), "NODEA", 0, 1000, 1<<20)
	if n, _, _, _ := b.ApplyOps(context.Background(), "NODEA", ops, Now()); n != 0 {
		t.Fatalf("replay applied %d", n)
	}

	// a late joiner gets the same state from a snapshot (clocks and tombstones included)
	c := compositeDB(t, "NODEC")
	for _, tbl := range []string{"zz_pair", SnapTombstones} {
		rows, _, _, err := b.SnapshotPage(context.Background(), tbl, "", 100, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if _, failed, err := c.ApplySnapshot(context.Background(), "NODEB", tbl, rows, Now()); err != nil || len(failed) > 0 {
			t.Fatalf("snapshot %s: %v failed %d", tbl, err, len(failed))
		}
	}
	if got := pairs(t, c); !reflect.DeepEqual(got, want) {
		t.Fatalf("c from snapshot: %v", got)
	}
}

// A composite table without value columns (a set of edges): insert, delete, re-insert.
func TestOplogCompositeKeyOnlyTable(t *testing.T) {
	withTestTables(t, zzPair, zzEdge)
	a, b := compositeDB(t, "NODEA"), compositeDB(t, "NODEB")
	mustExec(t, a, `INSERT INTO zz_edge(a,b) VALUES('i1','i2'),('i2','i3')`)
	ship(t, a, b, "NODEA")
	if got := edges(t, b); !reflect.DeepEqual(got, []string{"i1/i2", "i2/i3"}) {
		t.Fatalf("b edges %v", got)
	}
	mustExec(t, b, `DELETE FROM zz_edge WHERE a='i1' AND b='i2'`)
	ship(t, b, a, "NODEB")
	if got := edges(t, a); !reflect.DeepEqual(got, []string{"i2/i3"}) {
		t.Fatalf("a edges after delete %v", got)
	}
	mustExec(t, a, `INSERT INTO zz_edge(a,b) VALUES('i1','i2')`)
	ship(t, a, b, "NODEA")
	if got := edges(t, b); !reflect.DeepEqual(got, []string{"i1/i2", "i2/i3"}) {
		t.Fatalf("b edges after re-insert %v", got)
	}
}

// An insert whose key columns do not join to its pk (or contain the separator) is refused, not stored.
func TestOplogCompositeKeyMismatchParks(t *testing.T) {
	withTestTables(t, zzPair, zzEdge)
	b := compositeDB(t, "NODEB")
	hlc := func(n int) string { return "0000000000010-000" + string(rune('0'+n)) + "-NODEA" }
	ops := []Op{
		{Origin: "NODEA", Seq: 1, HLC: hlc(1), Table: "zz_edge", PK: "p/q", Op: "put", Ins: true, Cols: cols(`{"a":"p","b":"other"}`)},
		{Origin: "NODEA", Seq: 2, HLC: hlc(2), Table: "zz_edge", PK: "p/q/r", Op: "put", Ins: true, Cols: cols(`{"a":"p/q","b":"r"}`)},
		{Origin: "NODEA", Seq: 3, HLC: hlc(3), Table: "zz_edge", PK: "p/q", Op: "put", Ins: true, Cols: cols(`{"a":"p"}`)},
	}
	n, parked, _, err := b.ApplyOps(context.Background(), "NODEA", ops, Now())
	if err != nil || n != 0 || parked != 3 {
		t.Fatalf("applied %d parked %d err %v", n, parked, err)
	}
	if got := edges(t, b); len(got) != 0 {
		t.Fatalf("stored %v", got)
	}
}

func cols(s string) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		panic(err)
	}
	return m
}

func TestOplogAfterApplyOncePerPage(t *testing.T) {
	var calls [][]string
	pair := zzPair
	pair.AfterApply = func(ctx context.Context, c *sql.Conn, pks []string) error {
		var applying int
		if err := c.QueryRowContext(ctx, `SELECT applying FROM sync_state`).Scan(&applying); err != nil || applying != 1 {
			t.Errorf("hook ran with applying=%d err %v", applying, err)
		}
		calls = append(calls, append([]string{}, pks...))
		return nil
	}
	withTestTables(t, pair, zzEdge)
	a, b := compositeDB(t, "NODEA"), compositeDB(t, "NODEB")

	// one page: two inserts, an edit of the first and an edge (another table, no hook)
	mustExec(t, a, `INSERT INTO zz_pair(a,b,v) VALUES('k','1','x')`)
	mustExec(t, a, `INSERT INTO zz_pair(a,b,v) VALUES('k','2','y')`)
	mustExec(t, a, `UPDATE zz_pair SET v='x2' WHERE a='k' AND b='1'`)
	mustExec(t, a, `INSERT INTO zz_edge(a,b) VALUES('e','f')`)
	ship(t, a, b, "NODEA")
	if !reflect.DeepEqual(calls, [][]string{{"k/1", "k/2"}}) {
		t.Fatalf("calls %v", calls)
	}

	// a replayed page changes nothing, so the hook is not called
	ops, _, _ := a.OpsAfter(context.Background(), "NODEA", 0, 1000, 1<<20)
	b.ApplyOps(context.Background(), "NODEA", ops, Now())
	if len(calls) != 1 {
		t.Fatalf("replay called the hook: %v", calls)
	}

	// a delete is reported too (the row is gone when the hook runs)
	mustExec(t, a, `DELETE FROM zz_pair WHERE a='k' AND b='2'`)
	ship(t, a, b, "NODEA")
	if !reflect.DeepEqual(calls[1:], [][]string{{"k/2"}}) {
		t.Fatalf("delete calls %v", calls[1:])
	}

	// a snapshot page calls it once as well
	calls = nil
	c := compositeDB(t, "NODEC")
	rows, _, _, err := a.SnapshotPage(context.Background(), "zz_pair", "", 100, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ApplySnapshot(context.Background(), "NODEA", "zz_pair", rows, Now()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, [][]string{{"k/1"}}) {
		t.Fatalf("snapshot calls %v", calls)
	}
}

// A hook error rolls the page back: nothing applied, the cursor does not move past the failing op.
func TestOplogAfterApplyErrorRollsBack(t *testing.T) {
	pair := zzPair
	pair.AfterApply = func(ctx context.Context, c *sql.Conn, pks []string) error { return sql.ErrTxDone }
	withTestTables(t, pair, zzEdge)
	a, b := compositeDB(t, "NODEA"), compositeDB(t, "NODEB")
	mustExec(t, a, `INSERT INTO zz_pair(a,b,v) VALUES('k','1','x')`)
	_, parked, _ := ship(t, a, b, "NODEA")
	if parked != 1 || len(pairs(t, b)) != 0 {
		t.Fatalf("parked %d rows %v", parked, pairs(t, b))
	}
}

// App triggers stay silent while the applier writes a peer's rows; local writes still fire them.
func TestAppTriggersSilentWhileApplying(t *testing.T) {
	db, n, acct, p := setup(t)
	ctx := context.Background()
	ann, bob := pv(t, db, n, acct, "Ann", p.ID), pv(t, db, n, acct, "Bob", p.ID)
	item, err := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "guarded", Intent: "do", CreatedBy: "user"})
	if err != nil {
		t.Fatal(err)
	}
	_, w, err := db.ClaimBacklog(ctx, item.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	status := func() (s string, wid sql.NullString) {
		t.Helper()
		var by sql.NullString
		if err := db.QueryRow(`SELECT status,work_item_id,claimed_by FROM backlog_item WHERE id=?`, item.ID).Scan(&s, &wid, &by); err != nil {
			t.Fatal(err)
		}
		if by.String != ann.ID {
			t.Fatalf("claimed_by changed to %q while applying", by.String)
		}
		return
	}
	setApplying := func(v int) { mustExec(t, db, `UPDATE sync_state SET applying=?`, v) }

	setApplying(1)
	mustExec(t, db, `UPDATE work_item SET agent_id=? WHERE id=?`, bob.ID, w.ID) // backlog_work_moved
	mustExec(t, db, `UPDATE work_item SET state='done' WHERE id=?`, w.ID)
	if s, _ := status(); s != "claimed" {
		t.Fatalf("backlog_work_done fired while applying: %s", s)
	}
	mustExec(t, db, `UPDATE work_item SET state='cancelled' WHERE id=?`, w.ID)
	if s, _ := status(); s != "claimed" {
		t.Fatalf("backlog_work_cancelled fired while applying: %s", s)
	}
	mustExec(t, db, `DELETE FROM work_item WHERE id=?`, w.ID)
	if s, wid := status(); s != "claimed" || wid.String != w.ID {
		t.Fatalf("backlog_work_deleted fired while applying: %s %v", s, wid)
	}
	setApplying(0)

	// the same local writes fire them
	item2, _ := db.AddBacklog(ctx, BacklogItem{ProjectID: p.ID, Text: "local", Intent: "do", CreatedBy: "user"})
	_, w2, err := db.ClaimBacklog(ctx, item2.ID, ann.ID)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE work_item SET state='done' WHERE id=?`, w2.ID)
	var s string
	db.QueryRow(`SELECT status FROM backlog_item WHERE id=?`, item2.ID).Scan(&s)
	if s != "done" {
		t.Fatalf("local done did not fire the trigger: %s", s)
	}
}
