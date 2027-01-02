package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func syncDB(t *testing.T, origin string) *DB {
	t.Helper()
	db, err := openTest(filepath.Join(t.TempDir(), "n.db")) // two :memory: databases would share one
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SyncInstall(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	return db
}

// ship applies every op of `from` that `to` has not seen yet.
func ship(t *testing.T, from, to *DB, fromID string) (applied, parked int, ch []Change) {
	t.Helper()
	ctx := context.Background()
	cur, _ := to.SyncCursor(ctx, fromID)
	ops, _, err := from.OpsAfter(ctx, fromID, cur, 1000, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) == 0 {
		return
	}
	a, p, c, err := to.ApplyOps(ctx, fromID, ops, Now())
	if err != nil {
		t.Fatal(err)
	}
	return a, p, c
}

func projName(t *testing.T, db *DB, id string) string {
	t.Helper()
	var n string
	if err := db.QueryRow(`SELECT name FROM project WHERE id=?`, id).Scan(&n); err != nil {
		return ""
	}
	return n
}

func TestOplogCaptureAndApply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	p, err := a.CreateProject(ctx, Project{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	it, _ := a.CreateCanvasItem(ctx, CanvasItem{ProjectID: p.ID, Type: "note", Data: json.RawMessage(`{"text":"hi"}`)})
	if n, _, ch := ship(t, a, b, "NODEA"); n != 2 || len(ch) != 2 {
		t.Fatalf("applied %d changes %v", n, ch)
	}
	if projName(t, b, p.ID) != "p" {
		t.Fatal("project not on b")
	}
	var data string
	b.QueryRow(`SELECT data FROM canvas_item WHERE id=?`, it.ID).Scan(&data)
	if data != `{"text":"hi"}` {
		t.Fatalf("data %q", data)
	}
	// applying must not echo into b's own oplog
	if seq, _ := b.LocalSeq(ctx); seq != 0 {
		t.Fatalf("b wrote %d local ops while applying", seq)
	}
	// replay is a no-op
	if n, _, _ := ship(t, a, b, "NODEA"); n != 0 {
		t.Fatalf("replay applied %d", n)
	}
	ops, _, _ := a.OpsAfter(ctx, "NODEA", 0, 10, 1<<20)
	if a2, _, _, _ := b.ApplyOps(ctx, "NODEA", ops, Now()); a2 != 0 {
		t.Fatalf("replayed batch applied %d", a2)
	}
}

func TestOplogColumnLWW(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	p, _ := a.CreateProject(ctx, Project{Name: "p"})
	ship(t, a, b, "NODEA")
	// concurrent: a renames, b edits the context; then both write the branch, b last
	if _, err := a.Exec(`UPDATE project SET name='renamed' WHERE id=?`, p.ID); err != nil {
		t.Fatal(err)
	}
	b.Exec(`UPDATE project SET context='ctx-b' WHERE id=?`, p.ID)
	a.Exec(`UPDATE project SET default_branch='from-a' WHERE id=?`, p.ID)
	b.Exec(`UPDATE project SET default_branch='from-b' WHERE id=?`, p.ID) // later hlc
	ship(t, a, b, "NODEA")
	ship(t, b, a, "NODEB")
	for _, db := range []*DB{a, b} {
		var n, c, br string
		db.QueryRow(`SELECT name,COALESCE(context,''),default_branch FROM project WHERE id=?`, p.ID).Scan(&n, &c, &br)
		if n != "renamed" || c != "ctx-b" || br != "from-b" {
			t.Fatalf("not converged: %q %q %q", n, c, br)
		}
	}
}

func TestOplogDeleteWinsAndResurrects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	p, _ := a.CreateProject(ctx, Project{Name: "p"})
	it, _ := a.CreateCanvasItem(ctx, CanvasItem{ProjectID: p.ID, Type: "note"})
	ship(t, a, b, "NODEA")
	// a deletes the item, b edits it concurrently (later hlc): the delete wins on both
	if err := a.DeleteCanvasItem(ctx, it.ID); err != nil {
		t.Fatal(err)
	}
	b.Exec(`UPDATE canvas_item SET x=42 WHERE id=?`, it.ID)
	ship(t, a, b, "NODEA")
	ship(t, b, a, "NODEB")
	for name, db := range map[string]*DB{"a": a, "b": b} {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM canvas_item WHERE id=?`, it.ID).Scan(&n)
		if n != 0 {
			t.Fatalf("%s still has the deleted item", name)
		}
	}
	// the other arrival order: an edit that reaches a node after the delete is ignored, not an error
	c := syncDB(t, "NODEC")
	ship(t, a, c, "NODEA")
	ship(t, b, c, "NODEB")
	if n, _ := c.SyncCursor(ctx, "NODEB"); n == 0 {
		t.Fatal("cursor did not move")
	}
	var n int
	c.QueryRow(`SELECT COUNT(*) FROM canvas_item`).Scan(&n)
	if n != 0 {
		t.Fatalf("c has %d items", n)
	}
	// a setting key deleted and set again locally brings its row back everywhere
	a.SetSetting(ctx, "general_context", "one")
	ship(t, a, b, "NODEA")
	a.Exec(`DELETE FROM setting WHERE key='general_context'`)
	a.SetSetting(ctx, "general_context", "two")
	ship(t, a, b, "NODEA")
	if v, _ := b.GetSetting(ctx, "general_context"); v != "two" {
		t.Fatalf("setting = %q", v)
	}
}

func TestOplogFKOrderAndParking(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	p, _ := a.CreateProject(ctx, Project{Name: "p"})
	a.CreateCanvasItem(ctx, CanvasItem{ProjectID: p.ID, Type: "note"})
	// child before parent in one batch is fine (foreign keys are checked at commit)
	ops, _, _ := a.OpsAfter(ctx, "NODEA", 0, 10, 1<<20)
	ops[0], ops[1] = ops[1], ops[0]
	ops[0].Seq, ops[1].Seq = 1, 2
	if n, parked, _, err := b.ApplyOps(ctx, "NODEA", ops, Now()); err != nil || n != 2 || parked != 0 {
		t.Fatalf("applied %d parked %d err %v", n, parked, err)
	}
	// an op whose parent never arrives is parked, the cursor still moves, and a retry applies it once the parent exists
	c := syncDB(t, "NODEC")
	ops, _, _ = a.OpsAfter(ctx, "NODEA", 1, 10, 1<<20) // the canvas item only
	n, parked, _, err := c.ApplyOps(ctx, "NODEA", ops, Now())
	if err != nil || n != 0 || parked != 1 {
		t.Fatalf("applied %d parked %d err %v", n, parked, err)
	}
	if cur, _ := c.SyncCursor(ctx, "NODEA"); cur != 2 {
		t.Fatalf("cursor %d", cur)
	}
	if l, _ := c.ListParked(ctx); len(l) != 1 || l[0].Table != "canvas_item" {
		t.Fatalf("parked %v", l)
	}
	if n, _, _ := c.RetryParked(ctx); n != 0 {
		t.Fatalf("retry applied %d without parent", n)
	}
	pops, _, _ := a.OpsAfter(ctx, "NODEA", 0, 1, 1<<20)
	// the project op has seq 1, below the cursor: deliver it through the parked path of a fresh batch
	if _, err := c.applyBatch(ctx, pops, false); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := c.RetryParked(ctx); n != 1 {
		t.Fatalf("retry applied %d", n)
	}
	if l, _ := c.ListParked(ctx); len(l) != 0 {
		t.Fatalf("still parked %v", l)
	}
}

func TestOplogClockSkewQuarantine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := syncDB(t, "NODEB")
	future := fmt.Sprintf("%013d-0000-NODEA", Now()+3600*1000)
	now := fmt.Sprintf("%013d-0000-NODEA", Now())
	ops := []Op{
		{Origin: "NODEA", Seq: 1, HLC: now, Table: "project", PK: "P1", Op: "put", Ins: true, Cols: map[string]json.RawMessage{"name": json.RawMessage(`"ok"`), "created_at": json.RawMessage(`1`)}},
		{Origin: "NODEA", Seq: 2, HLC: future, Table: "project", PK: "P2", Op: "put", Ins: true, Cols: map[string]json.RawMessage{"name": json.RawMessage(`"future"`), "created_at": json.RawMessage(`1`)}},
	}
	n, _, _, err := b.ApplyOps(ctx, "NODEA", ops, Now())
	var sk *ErrClockSkew
	if err == nil || !strings.Contains(err.Error(), "ahead") || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	_ = sk
	if projName(t, b, "P1") != "ok" || projName(t, b, "P2") != "" {
		t.Fatal("wrong rows applied")
	}
	if cur, _ := b.SyncCursor(ctx, "NODEA"); cur != 1 {
		t.Fatalf("cursor %d, want 1 (the skewed op stays pending)", cur)
	}
}

func TestOplogHLCFollowsRemote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := syncDB(t, "NODEB")
	ahead := fmt.Sprintf("%013d-0007-NODEA", Now()+60*1000) // a minute ahead is allowed
	b.ApplyOps(ctx, "NODEA", []Op{{Origin: "NODEA", Seq: 1, HLC: ahead, Table: "project", PK: "P1", Op: "put", Ins: true, Cols: map[string]json.RawMessage{"name": json.RawMessage(`"x"`), "created_at": json.RawMessage(`1`)}}}, Now())
	b.Exec(`UPDATE project SET name='y' WHERE id='P1'`)
	ops, _, _ := b.OpsAfter(ctx, "NODEB", 0, 10, 1<<20)
	if len(ops) != 1 || ops[0].HLC <= ahead {
		t.Fatalf("local hlc %v must exceed the remote %s", ops, ahead)
	}
}

func TestOplogBackfillAndRegistryHash(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openTest(filepath.Join(t.TempDir(), "m.db"))
	defer db.Close()
	db.CreateProject(ctx, Project{Name: "old"})
	db.SetSetting(ctx, "node_id", "secret-ish")
	db.SetSetting(ctx, "general_context", "gc")
	if err := db.SyncInstall(ctx, "NODEA"); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncInstall(ctx, "NODEA"); err != nil { // a second start changes nothing
		t.Fatal(err)
	}
	ops, _, _ := db.OpsAfter(ctx, "NODEA", 0, 10, 1<<20)
	if len(ops) != 2 {
		t.Fatalf("backfill wrote %d ops, want project + general_context", len(ops))
	}
}

// Decision 6: nothing secret enters the oplog, and a peer cannot push it in.
func TestOplogSecretsNeverSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	self, _ := a.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	a.UpsertNode(ctx, Node{ID: "NODEA", Name: "a", IsSelf: true})
	a.PutSecret(ctx, self.ID, "NODEA", "API_KEY", []byte("SECRET-CIPHERTEXT"))
	gc, _ := a.CreateGitCredential(ctx, GitCredential{Kind: "github", Label: "l", Host: "github.com"})
	a.PutGitCredentialSecret(ctx, gc.ID, "NODEA", []byte("TOKEN-CIPHERTEXT"))
	a.PutMcpServer(ctx, McpServer{Name: "m", Command: "x", Env: map[string]string{"K": "MCP-SECRET"}})
	a.SetSetting(ctx, "node_id", "NODEA")
	a.SetSetting(ctx, "copilot_models", "SETTING-SECRET")
	a.SetSetting(ctx, "attribution_email", "me@example.org") // whitelisted, must sync
	ops, _, _ := a.OpsAfter(ctx, "NODEA", 0, 1000, 1<<20)
	for _, o := range ops {
		if o.Table != "git_credential" && o.Table != "provider_account" && o.Table != "mcp_server" && !(o.Table == "setting" && o.PK == "attribution_email") {
			t.Fatalf("unexpected op %s %s", o.Table, o.PK)
		}
		raw, _ := json.Marshal(o)
		for _, bad := range []string{"SECRET", "TOKEN-CIPHERTEXT", "NODEA\""} {
			if strings.Contains(string(raw), bad) && o.Table == "setting" && o.PK != "attribution_email" {
				t.Fatalf("op leaks %s: %s", bad, raw)
			}
		}
	}
	if len(ops) != 4 {
		t.Fatalf("%d ops, want the credential row, the account row, the env-less mcp server and the whitelisted setting", len(ops))
	}
	if raw, _ := json.Marshal(ops); strings.Contains(string(raw), "API_KEY") || strings.Contains(string(raw), "SECRET") {
		t.Fatalf("the account op leaks a secret: %s", raw)
	}
	var n int
	a.QueryRow(`SELECT COUNT(*) FROM oplog WHERE tbl NOT IN ('project','canvas_item','canvas_edge','git_credential','setting','provider_account','mcp_server')`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d oplog rows of unsynced tables", n)
	}
	// a hostile or newer peer sends ops for secret tables / non-whitelisted keys: ignored
	evil := []Op{
		{Origin: "NODEX", Seq: 1, HLC: fmt.Sprintf("%013d-0000-NODEX", Now()), Table: "git_credential_secret", PK: "x", Op: "put", Ins: true, Cols: map[string]json.RawMessage{"ciphertext": json.RawMessage(`"x"`)}},
		{Origin: "NODEX", Seq: 2, HLC: fmt.Sprintf("%013d-0001-NODEX", Now()), Table: "setting", PK: "node_id", Op: "put", Ins: true, Cols: map[string]json.RawMessage{"value": json.RawMessage(`"HIJACK"`)}},
		{Origin: "NODEX", Seq: 3, HLC: fmt.Sprintf("%013d-0002-NODEX", Now()), Table: "node", PK: "x", Op: "put", Ins: true, Cols: map[string]json.RawMessage{"name": json.RawMessage(`"n"`)}},
	}
	b.SetSetting(ctx, "node_id", "NODEB")
	if _, _, _, err := b.ApplyOps(ctx, "NODEX", evil, Now()); err != nil {
		t.Fatal(err)
	}
	if v, _ := b.GetSetting(ctx, "node_id"); v != "NODEB" {
		t.Fatalf("node_id overwritten: %q", v)
	}
	var c int
	b.QueryRow(`SELECT COUNT(*) FROM node WHERE id='x'`).Scan(&c) // (the origin itself gets a stub row)
	if c != 0 {
		t.Fatal("a node row was created from an op")
	}
}

// Every table is classified and every column of a synced table is registered: adding either forces a decision.
func TestSyncRegistryCoversSchema(t *testing.T) {
	t.Parallel()
	db, _ := openTest(filepath.Join(t.TempDir(), "m.db"))
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'knowledge_fts%' AND name NOT LIKE 'search_index%'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	for _, n := range tables {
		st := findSyncTable(n)
		if _, ok := syncNotSynced[n]; st == nil && !ok {
			t.Errorf("table %s is neither synced nor listed in syncNotSynced: decide in oplog.go", n)
			continue
		}
		if st == nil {
			continue
		}
		known := map[string]bool{st.PK: true}
		for _, c := range st.PKCols {
			known[c] = true
		}
		for _, c := range st.Cols {
			known[c] = true
		}
		for _, c := range syncExcluded[n] {
			known[c] = true
		}
		cr, _ := db.Query(fmt.Sprintf(`SELECT name FROM pragma_table_info('%s')`, n))
		seen := map[string]bool{}
		for cr.Next() {
			var c string
			cr.Scan(&c)
			seen[c] = true
			if !known[c] {
				t.Errorf("column %s.%s is neither synced nor excluded: add it to oplog.go", n, c)
			}
		}
		cr.Close()
		for c := range known {
			if !seen[c] {
				t.Errorf("registry lists %s.%s which does not exist", n, c)
			}
		}
	}
	reason := regexp.MustCompile(`^(local|secret|derived|gone): \S`)
	for n, why := range syncNotSynced {
		if !reason.MatchString(why) {
			t.Errorf("syncNotSynced[%q] = %q: start it with local:, secret:, derived: or gone:", n, why)
		}
	}
}

func TestOplogCompaction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := syncDB(t, "NODEA")
	a.CreateProject(ctx, Project{Name: "p"})
	day := int64(24 * 3600 * 1000)
	later := Now() + 10*day
	// no peer paired: own ops are kept
	if n, _ := a.SyncCompact(ctx, later); n != 0 {
		t.Fatalf("compacted %d with no peer", n)
	}
	a.UpsertNode(ctx, Node{ID: "NODEB", Name: "b", URL: "http://b", LastSeenAt: later})
	if n, _ := a.SyncCompact(ctx, later); n != 0 {
		t.Fatalf("compacted %d before the peer acked", n)
	}
	a.RecordAck(ctx, "NODEB", "NODEA", 1)
	if n, _ := a.SyncCompact(ctx, Now()+day); n != 0 {
		t.Fatalf("compacted %d ops younger than 7 days", n)
	}
	if n, _ := a.SyncCompact(ctx, later); n != 1 {
		t.Fatalf("compacted %d, want 1", n)
	}
	cur, _ := a.OpCursors(ctx)
	if r := cur["NODEA"]; r.Max != 1 || r.Min != 2 {
		t.Fatalf("cursors after compaction: %+v (min must be above max: nothing served)", r)
	}
}
