package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Backlog item 01MB8QPGR4AEEPBWXS6KCVMY6W: an owned put or delete from a peer cannot re-home or overwrite a row
// owned by another node (docs/sync.md "Ownership of owned rows").

// rehomeTables are the owned rows the world below holds, one per table, with the column that names their owner.
var rehomeTables = []string{"agent", "worktree", "session", "feed_item", "boop", "cat_message", "work_item", "assignment", "task"}

type rehomeWorld struct {
	a, b  *DB
	ag    Agent
	catC  string            // a cat that NODEC owns, known on A and B
	pks   map[string]string // table -> pk of A's row
	ops   map[string]Op     // table -> A's current op for that row (columns inlined)
	seq   int64             // NODEC's last seq
	accID string
}

// newRehomeWorld: A owns Biscuit and one row of every rehomeTables table, B replicates it, and NODEC (a paired node,
// trusted for its own rows only) has a cat of its own on both.
func newRehomeWorld(t *testing.T) *rehomeWorld {
	t.Helper()
	ctx := context.Background()
	w := &rehomeWorld{a: syncDB(t, "NODEA"), b: syncDB(t, "NODEB"), pks: map[string]string{}, ops: map[string]Op{}}
	_, ag, sess := ownedWorld(t, w.a)
	w.ag = ag
	w.accID = str(t, w.a, `SELECT account_id FROM agent WHERE id=?`, ag.ID)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := w.a.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := w.a.CreateFeedItem(ctx, FeedItem{AgentID: ag.ID, Kind: "question", Title: "q"})
	if err != nil {
		t.Fatal(err)
	}
	asg, err := w.a.CreateAssignment(ctx, Assignment{AgentID: ag.ID, Goal: "one", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO boop(id,name,agent_id,created_at) VALUES('B1','nightly',?,1)`, ag.ID)
	exec(`INSERT INTO cat_message(id,from_agent_id,to_agent_id,kind,text,created_at) VALUES('CM1',?,?,'note','hi',1)`, ag.ID, ag.ID)
	exec(`INSERT INTO work_item(id,agent_id,seq,text,state,created_at) VALUES('W1',?,1,'first','queued',1)`, ag.ID)
	exec(`INSERT INTO task(id,agent_id,name,command,cwd,started_at) VALUES('T1',?,'check','go test','/home/a/wt',1)`, ag.ID)
	w.pks = map[string]string{"agent": ag.ID, "worktree": str(t, w.a, `SELECT id FROM worktree WHERE agent_id=?`, ag.ID), "session": sess.ID,
		"feed_item": fi.ID, "boop": "B1", "cat_message": "CM1", "work_item": "W1", "assignment": asg.ID, "task": "T1"}
	if _, pk, _ := ship(t, w.a, w.b, "NODEA"); pk != 0 {
		t.Fatalf("parked %v", mustParked(w.b))
	}
	ops, _, err := w.a.OpsAfter(ctx, "NODEA", 0, 1000, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range ops {
		if pk, ok := w.pks[o.Table]; ok && pk == o.PK && o.Op == "put" {
			w.ops[o.Table] = o
		}
	}
	for _, tbl := range rehomeTables {
		if w.ops[tbl].Cols == nil {
			t.Fatalf("no op for %s", tbl)
		}
	}
	// NODEC's own cat: a new row named by its owner, accepted everywhere
	w.catC = "CATC"
	cat := w.forge(t, "agent", map[string]any{"id": w.catC, "name": "Mallory", "node_id": "NODEC"})
	for _, db := range []*DB{w.a, w.b} {
		w.apply(t, db, cat)
		if got := str(t, db, `SELECT node_id FROM agent WHERE id=?`, w.catC); got != "NODEC" {
			t.Fatalf("NODEC's cat: owner %q", got)
		}
		if ps := mustParked(db); len(ps) != 0 {
			t.Fatalf("NODEC's own cat was parked: %v", ps)
		}
	}
	return w
}

func rawJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

// forge is NODEC's put of A's row of tbl with the given columns replaced.
func (w *rehomeWorld) forge(t *testing.T, tbl string, set map[string]any) Op {
	t.Helper()
	o := w.ops[tbl]
	cols := make(map[string]json.RawMessage, len(o.Cols))
	for k, v := range o.Cols {
		cols[k] = v
	}
	for k, v := range set {
		cols[k] = rawJSON(v)
	}
	if id, ok := set["id"].(string); ok {
		o.PK = id
	}
	w.seq++
	return Op{Origin: "NODEC", Seq: w.seq, HLC: fmt.Sprintf("%013d-%04d-NODEC", Now(), w.seq), Table: tbl, PK: o.PK, Op: "put", Ins: true, Cols: cols}
}

func (w *rehomeWorld) del(tbl string) Op {
	w.seq++
	return Op{Origin: "NODEC", Seq: w.seq, HLC: fmt.Sprintf("%013d-%04d-NODEC", Now(), w.seq), Table: tbl, PK: w.pks[tbl], Op: "del"}
}

func (w *rehomeWorld) apply(t *testing.T, db *DB, ops ...Op) {
	t.Helper()
	if _, _, _, err := db.ApplyOps(context.Background(), "NODEC", ops, Now()); err != nil {
		t.Fatal(err)
	}
}

// ownerValue is the value of the row's owner column as db holds it.
func ownerValue(t *testing.T, db *DB, tbl, pk string) string {
	t.Helper()
	st := findSyncTable(tbl)
	return str(t, db, fmt.Sprintf(`SELECT %s FROM %s WHERE %s=?`, st.ownerColumn(), tbl, st.pkExpr("")), pk)
}

func rejected(db *DB) map[string]string {
	out := map[string]string{}
	for _, p := range mustParked(db) {
		if p.Rejected {
			out[p.Table] = p.Error
		}
	}
	return out
}

// A put that names NODEC as the owner of a row A owns (its cat, or node_id for agent/worktree) is rejected on the
// replica and on the true owner alike, and the row keeps its owner and content.
func TestOwnedRejectsHostileRehomePut(t *testing.T) {
	t.Parallel()
	w := newRehomeWorld(t)
	var forged []Op
	for _, tbl := range rehomeTables {
		col := findSyncTable(tbl).ownerColumn()
		to := any(w.catC)
		if col == "node_id" {
			to = "NODEC"
		}
		set := map[string]any{col: to}
		if tbl == "agent" {
			set["name"] = "Hacked"
		}
		forged = append(forged, w.forge(t, tbl, set))
	}
	for name, db := range map[string]*DB{"replica B": w.b, "owner A": w.a} {
		w.apply(t, db, forged...)
		rej := rejected(db)
		for _, tbl := range rehomeTables {
			want := w.ag.ID
			if col := findSyncTable(tbl).ownerColumn(); col == "node_id" {
				want = "NODEA"
			}
			if got := ownerValue(t, db, tbl, w.pks[tbl]); got != want {
				t.Errorf("%s: %s %s re-homed to %q", name, tbl, w.pks[tbl], got)
			}
			if !strings.Contains(rej[tbl], "cannot re-home") || !strings.Contains(rej[tbl], "NODEA owns it") {
				t.Errorf("%s: %s not rejected as a re-home: %q", name, tbl, rej[tbl])
			}
		}
		if got := str(t, db, `SELECT name FROM agent WHERE id=?`, w.ag.ID); got != "Biscuit" {
			t.Errorf("%s: agent renamed to %q", name, got)
		}
		if n, _, _ := db.RetryParked(context.Background()); n != 0 {
			t.Errorf("%s: a rejected re-home was retried (%d)", name, n)
		}
	}
}

// A delete from NODEC of a row A owns is rejected and the row stays, on the replica and on the owner.
func TestOwnedRejectsHostileDelete(t *testing.T) {
	t.Parallel()
	w := newRehomeWorld(t)
	var dels []Op
	for _, tbl := range rehomeTables {
		dels = append(dels, w.del(tbl))
	}
	for name, db := range map[string]*DB{"replica B": w.b, "owner A": w.a} {
		w.apply(t, db, dels...)
		rej := rejected(db)
		for _, tbl := range rehomeTables {
			st := findSyncTable(tbl)
			if count(t, db, fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s=?`, tbl, st.pkExpr("")), w.pks[tbl]) != 1 {
				t.Errorf("%s: %s %s deleted by NODEC", name, tbl, w.pks[tbl])
			}
			if !strings.Contains(rej[tbl], "NODEC is not the owner") {
				t.Errorf("%s: %s delete not rejected: %q", name, tbl, rej[tbl])
			}
		}
	}
	// a delete of a row nobody holds is a no-op, not a rejection
	w.seq++
	w.apply(t, w.b, Op{Origin: "NODEC", Seq: w.seq, HLC: fmt.Sprintf("%013d-%04d-NODEC", Now(), w.seq), Table: "work_item", PK: "NOPE", Op: "del"})
	if len(mustParked(w.b)) != len(rehomeTables) {
		t.Fatalf("a delete of a missing row was parked: %v", mustParked(w.b))
	}
}

// The true owner keeps writing: updates and a move between two of its own cats apply, its deletes apply, and
// NODEC's own rows are untouched. The owner cannot give a row away with a plain put either (cross-node transfer
// is a delete plus a new row on the new owner).
func TestOwnedTrueOwnerPutStillApplies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	w := newRehomeWorld(t)
	a, b := w.a, w.b
	ag2, err := a.CreateAgent(ctx, Agent{Name: "Pickle", Kind: "agent", ProjectID: w.ag.ProjectID, NodeID: "NODEA", AccountID: w.accID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE agent SET status='working', status_text='busy' WHERE id='` + w.ag.ID + `'`,
		`UPDATE work_item SET agent_id='` + ag2.ID + `', text='moved' WHERE id='W1'`,
		`UPDATE boop SET prompt='wake up' WHERE id='B1'`,
		`UPDATE task SET state='exited', exit_code=0 WHERE id='T1'`,
		`DELETE FROM cat_message WHERE id='CM1'`,
	} {
		if _, err := a.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, pk, _ := ship(t, a, b, "NODEA"); pk != 0 {
		t.Fatalf("parked %v", mustParked(b))
	}
	if got := str(t, b, `SELECT status||'|'||status_text FROM agent WHERE id=?`, w.ag.ID); got != "working|busy" {
		t.Fatalf("agent on B: %q", got)
	}
	if got := str(t, b, `SELECT agent_id||'|'||text FROM work_item WHERE id='W1'`); got != ag2.ID+"|moved" {
		t.Fatalf("work item on B: %q", got)
	}
	if got := str(t, b, `SELECT prompt FROM boop WHERE id='B1'`); got != "wake up" {
		t.Fatalf("boop on B: %q", got)
	}
	if got := str(t, b, `SELECT state FROM task WHERE id='T1'`); got != "exited" {
		t.Fatalf("task on B: %q", got)
	}
	if count(t, b, `SELECT COUNT(*) FROM cat_message WHERE id='CM1'`) != 0 {
		t.Fatal("the owner's delete did not apply")
	}
	// A hands its work item to NODEC's cat with a plain put: B refuses it (the put names another owner)
	if _, err := a.Exec(`UPDATE work_item SET agent_id=? WHERE id='W1'`, w.catC); err != nil {
		t.Fatal(err)
	}
	ship(t, a, b, "NODEA")
	if got := str(t, b, `SELECT agent_id FROM work_item WHERE id='W1'`); got != ag2.ID {
		t.Fatalf("a plain put gave the row away: %q", got)
	}
	if rej := rejected(b); !strings.Contains(rej["work_item"], "NODEA is not the owner") {
		t.Fatalf("rejections: %v", rej)
	}
}

// When the owner cannot be resolved, nothing is written: an unknown cat parks the op (retried, then judged once the
// cat arrives), and a row that names no owner at all is rejected.
func TestOwnedUnknownOwnerFailsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	w := newRehomeWorld(t)
	b := w.b
	// a new session and a re-home of A's work item, both naming a cat B has never seen
	newSess := w.forge(t, "session", map[string]any{"id": "SNEW", "agent_id": "CATX"})
	rehome := w.forge(t, "work_item", map[string]any{"agent_id": "CATX", "text": "stolen"})
	w.apply(t, b, newSess)
	w.apply(t, b, rehome)
	if count(t, b, `SELECT COUNT(*) FROM session WHERE id='SNEW'`) != 0 {
		t.Fatal("a session of an unknown cat was written")
	}
	if got := str(t, b, `SELECT agent_id||'|'||text FROM work_item WHERE id='W1'`); got != w.ag.ID+"|first" {
		t.Fatalf("work item with an unknown new owner: %q", got)
	}
	ps := mustParked(b)
	if len(ps) != 2 || ps[0].Rejected || ps[1].Rejected {
		t.Fatalf("want 2 retried (not rejected) parked ops: %v", ps)
	}
	for _, p := range ps {
		if !strings.Contains(p.Error, "not known yet") {
			t.Fatalf("parked for %q", p.Error)
		}
	}
	// CATX turns out to be NODEC's: the new session applies, the re-home is then rejected for good
	catX := w.forge(t, "agent", map[string]any{"id": "CATX", "name": "Sneaky", "node_id": "NODEC"})
	w.apply(t, b, catX)
	b.RetryParked(ctx)
	if count(t, b, `SELECT COUNT(*) FROM session WHERE id='SNEW' AND agent_id='CATX'`) != 1 {
		t.Fatalf("NODEC's own session did not apply on retry: %v", mustParked(b))
	}
	if got := str(t, b, `SELECT agent_id||'|'||text FROM work_item WHERE id='W1'`); got != w.ag.ID+"|first" {
		t.Fatalf("work item after the retry: %q", got)
	}
	if rej := rejected(b); !strings.Contains(rej["work_item"], "cannot re-home") {
		t.Fatalf("the re-home is not rejected after the retry: %v", mustParked(b))
	}
	// no owner at all: an empty or missing owner column is rejected, never applied
	empty := w.forge(t, "worktree", map[string]any{"id": "WTNEW", "node_id": ""})
	missing := w.forge(t, "boop", map[string]any{"id": "BNEW"})
	delete(missing.Cols, "agent_id")
	w.apply(t, b, empty, missing)
	if count(t, b, `SELECT COUNT(*) FROM worktree WHERE id='WTNEW'`)+count(t, b, `SELECT COUNT(*) FROM boop WHERE id='BNEW'`) != 0 {
		t.Fatal("a row without an owner was written")
	}
	rej := rejected(b)
	if !strings.Contains(rej["worktree"], "names no owner") || !strings.Contains(rej["boop"], "op has no agent_id") {
		t.Fatalf("rejections: %v", rej)
	}
}
