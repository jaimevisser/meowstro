package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Two-node tests of the shared-table oplog (docs/sync.md stage 2). Where an edit must be concurrent both servers are
// stopped first (no nudge or poll can deliver anything), then restarted and pulled explicitly.

type canvasDoc struct {
	Items []struct {
		ID   string
		X    float64
		Data map[string]any
	}
	Edges []struct{ ID, FromItem, ToItem string }
}

func (e *env) canvas(pid string) canvasDoc {
	e.t.Helper()
	var cv canvasDoc
	e.must("GET", "/projects/"+pid+"/canvas", nil, &cv)
	return cv
}

func (e *env) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.m.DB.QueryRowContext(context.Background(), q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) sql(q string, args ...any) {
	e.t.Helper()
	if _, err := e.m.DB.ExecContext(context.Background(), q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) projectJSON(id string) (store.Project, int) {
	var p store.Project
	c := e.do("GET", "/projects/"+id, nil, &p)
	return p, c
}

// after makes sure the next write on any node gets a later hlc than everything so far.
func tick() { time.Sleep(3 * time.Millisecond) }

func syncBoth(a, b *env) { a.syncRun(); b.syncRun(); a.syncRun() }

func TestOpsSharedTablesPropagate(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "shared"}, &p)
	a.must("PATCH", "/projects/"+p.ID, map[string]any{"context": "hello"}, nil)
	var n1, n2 store.CanvasItem
	a.must("POST", "/projects/"+p.ID+"/canvas/items", map[string]any{"type": "note", "x": 10, "y": 20, "w": 200, "h": 100, "data": map[string]string{"text": "first"}}, &n1)
	a.must("POST", "/projects/"+p.ID+"/canvas/items", map[string]any{"type": "note", "w": 100, "h": 100}, &n2)
	a.must("POST", "/projects/"+p.ID+"/canvas/edges", map[string]any{"from_item": n1.ID, "to_item": n2.ID, "label": "next"}, nil)
	a.must("PUT", "/settings/general-context", map[string]string{"text": "be nice"}, nil)

	st := b.syncRun()
	if st.Peers[0].Ops.OKAt == 0 || st.Peers[0].Ops.Error != "" || st.Peers[0].Ops.Behind != 0 || st.Peers[0].Ops.NeedsResync || len(st.Parked) != 0 {
		t.Fatalf("status: %+v", st)
	}
	bp, code := b.projectJSON(p.ID)
	if code != 200 || bp.Name != "shared" || bp.Context != "hello" {
		t.Fatalf("project on B: %d %+v", code, bp)
	}
	cv := b.canvas(p.ID)
	if len(cv.Items) != 2 || len(cv.Edges) != 1 || b.count(`SELECT COUNT(*) FROM canvas_edge WHERE from_item=? AND to_item=? AND label=?`, n1.ID, n2.ID, "next") != 1 {
		t.Fatalf("canvas on B: %+v", cv)
	}
	if v, _ := b.m.DB.GetSetting(context.Background(), "general_context"); v != "be nice" {
		t.Fatalf("shared setting on B: %q", v)
	}
	if v, _ := b.m.DB.GetSetting(context.Background(), "node_id"); v != b.m.NodeID {
		t.Fatal("a node-local setting was overwritten")
	}
	// B's apply wrote nothing into B's own oplog: no echo
	if n := b.count(`SELECT COUNT(*) FROM oplog WHERE origin=? AND tbl<>'project_replica'`, b.m.NodeID); n != 0 { // (B's own repo replica row is its own)
		t.Fatalf("B wrote %d own ops while applying", n)
	}
	// edits and deletes follow
	tick()
	a.must("PATCH", "/canvas/items/"+n1.ID, map[string]any{"x": 99.5}, nil)
	a.must("DELETE", "/canvas/items/"+n2.ID, nil, nil)
	b.syncRun()
	cv = b.canvas(p.ID)
	if len(cv.Items) != 1 || cv.Items[0].X != 99.5 || len(cv.Edges) != 0 {
		t.Fatalf("after edit+delete: %+v", cv)
	}
	a.must("DELETE", "/projects/"+p.ID, nil, nil)
	b.syncRun()
	if _, code := b.projectJSON(p.ID); code != 404 {
		t.Fatalf("deleted project still on B: %d", code)
	}
	if n := b.count(`SELECT COUNT(*) FROM canvas_item`); n != 0 {
		t.Fatalf("%d canvas items survived the project delete", n)
	}
}

func TestOpsConcurrentEditsConverge(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "p"}, &p)
	var note store.CanvasItem
	a.must("POST", "/projects/"+p.ID+"/canvas/items", map[string]any{"type": "note", "data": map[string]string{"text": "v0"}}, &note)
	syncBoth(a, b)
	a.stop()
	b.stop()
	// different columns: both survive
	// (written through SQL: the capture triggers cover every write path, and a stopped node has no HTTP)
	a.sql(`UPDATE project SET name='renamed-by-a' WHERE id=?`, p.ID)
	b.sql(`UPDATE project SET context='ctx-by-b' WHERE id=?`, p.ID)
	// the same column (a canvas note's text): the later write wins on both nodes
	a.sql(`UPDATE canvas_item SET data='{"text":"from A"}' WHERE id=?`, note.ID)
	tick()
	b.sql(`UPDATE canvas_item SET data='{"text":"from B"}' WHERE id=?`, note.ID)
	a.start()
	b.start()
	syncBoth(a, b)
	for name, e := range map[string]*env{"a": a, "b": b} {
		pr, _ := e.projectJSON(p.ID)
		if pr.Name != "renamed-by-a" || pr.Context != "ctx-by-b" {
			t.Fatalf("%s project: %+v", name, pr)
		}
		cv := e.canvas(p.ID)
		if len(cv.Items) != 1 || cv.Items[0].Data["text"] != "from B" {
			t.Fatalf("%s note: %+v", name, cv.Items)
		}
	}
}

func TestOpsDeleteBeatsConcurrentEdit(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "p"}, &p)
	var note store.CanvasItem
	a.must("POST", "/projects/"+p.ID+"/canvas/items", map[string]any{"type": "note"}, &note)
	syncBoth(a, b)
	a.stop()
	b.stop()
	a.sql(`DELETE FROM canvas_item WHERE id=?`, note.ID)
	tick()
	b.sql(`UPDATE canvas_item SET x=5 WHERE id=?`, note.ID) // later than the delete
	a.start()
	b.start()
	syncBoth(a, b)
	for name, e := range map[string]*env{"a": a, "b": b} {
		if n := e.count(`SELECT COUNT(*) FROM canvas_item WHERE id=?`, note.ID); n != 0 {
			t.Fatalf("%s still has the deleted note", name)
		}
	}
}

func TestOpsOfflineNodeCatchesUp(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "p"}, &p)
	syncBoth(a, b)
	b.stop()
	// 520 writes while B is away: more than one 500-op page
	for i := 0; i < 520; i++ {
		if _, err := a.m.DB.CreateCanvasItem(context.Background(), store.CanvasItem{ProjectID: p.ID, Type: "note", X: float64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	a.must("PATCH", "/projects/"+p.ID, map[string]any{"context": "while you were out"}, nil)
	b.start()
	st := b.syncRun()
	if n := b.count(`SELECT COUNT(*) FROM canvas_item`); n != 520 {
		t.Fatalf("B has %d items, want 520", n)
	}
	if pr, _ := b.projectJSON(p.ID); pr.Context != "while you were out" {
		t.Fatalf("context %q", pr.Context)
	}
	if st.Peers[0].Ops.Behind != 0 || st.Peers[0].Ops.Error != "" {
		t.Fatalf("status %+v", st.Peers[0].Ops)
	}
	// a second run has nothing to do and changes nothing
	b.syncRun()
	if n := b.count(`SELECT COUNT(*) FROM canvas_item`); n != 520 {
		t.Fatalf("replay changed the count: %d", n)
	}
}

// Chain A - B - C with A and C unpaired: C gets A's ops through B (cursor per origin).
func TestOpsRelayThroughMiddleNode(t *testing.T) {
	t.Parallel()
	a, bm, c := newEnv(t), newEnv(t), newEnv(t)
	pair := func(x, y *env) {
		x.must("POST", "/nodes", map[string]string{"url": y.url, "key": y.tok}, nil)
		y.must("POST", "/nodes", map[string]string{"url": x.url, "key": x.tok}, nil)
	}
	pair(a, bm)
	pair(bm, c)
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "relayed"}, &p)
	bm.syncRun()
	c.syncRun()
	if pr, code := c.projectJSON(p.ID); code != 200 || pr.Name != "relayed" {
		t.Fatalf("C: %d %+v", code, pr)
	}
	// and back: C's edit reaches A through B
	tick()
	c.must("PATCH", "/projects/"+p.ID, map[string]any{"context": "from c"}, nil)
	bm.syncRun()
	a.syncRun()
	if pr, _ := a.projectJSON(p.ID); pr.Context != "from c" {
		t.Fatalf("A: %+v", pr)
	}
}

func TestOpsClockSkewQuarantined(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	a.m.DB.Exec(`UPDATE sync_state SET ms=?`, store.Now()+3600000) // A's clock runs an hour ahead
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "from the future"}, &p)
	st := b.syncRun()
	if !strings.Contains(st.Peers[0].Ops.Error, "ahead") {
		t.Fatalf("no skew error: %+v", st.Peers[0].Ops)
	}
	if _, code := b.projectJSON(p.ID); code != 404 {
		t.Fatalf("a skewed op was applied: %d", code)
	}
}

// Decision 6: no secret enters the oplog or reaches a peer.
func TestOpsSecretsDoNotSync(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	ctx := context.Background()
	c, err := a.m.DB.CreateGitCredential(ctx, store.GitCredential{Kind: "github", Label: "l", Host: "github.com", Username: "octo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.m.DB.PutGitCredentialSecret(ctx, c.ID, a.m.NodeID, []byte("TOKEN-CIPHERTEXT-123")); err != nil {
		t.Fatal(err)
	}
	a.m.DB.SetSetting(ctx, "copilot_models", "SETTING-SECRET-456")
	syncBoth(a, b)
	if n := b.count(`SELECT COUNT(*) FROM git_credential WHERE id=?`, c.ID); n != 1 {
		t.Fatal("the credential row (no secret) should sync")
	}
	for name, e := range map[string]*env{"a": a, "b": b} {
		if n := e.count(`SELECT COUNT(*) FROM git_credential_secret WHERE credential_id=? AND node_id<>?`, c.ID, a.m.NodeID); n != 0 {
			t.Fatalf("%s: secret rows for another node", name)
		}
		for _, needle := range []string{"TOKEN-CIPHERTEXT", "SETTING-SECRET", "ciphertext"} {
			if n := e.count(`SELECT COUNT(*) FROM oplog WHERE cols LIKE ?`, "%"+needle+"%"); n != 0 {
				t.Fatalf("%s: %q is in the oplog", name, needle)
			}
		}
	}
	if n := b.count(`SELECT COUNT(*) FROM git_credential_secret`); n != 0 {
		t.Fatal("B received a credential secret")
	}
	if v, err := b.m.DB.GetSetting(ctx, "copilot_models"); err == nil {
		t.Fatalf("a node-local setting reached B: %q", v)
	}
}

func TestMeshOpsEndpoint(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var p store.Project
	a.must("POST", "/projects", map[string]any{"name": "p"}, &p)
	var cur struct {
		Origins map[string]struct {
			MinSeq int64 `json:"min_seq"`
			MaxSeq int64 `json:"max_seq"`
		} `json:"origins"`
	}
	a.must("GET", "/mesh/cursors", nil, &cur)
	r := cur.Origins[a.m.NodeID]
	if r.MaxSeq < 1 || r.MinSeq != 1 {
		t.Fatalf("cursors: %+v", cur)
	}
	var out struct {
		Ops  []store.Op
		Next int64
		More bool
	}
	q := fmt.Sprintf("/mesh/ops?origin=%s&after=0&limit=1&peer=%s", a.m.NodeID, b.m.NodeID)
	a.must("GET", q, nil, &out)
	if len(out.Ops) != 1 || out.Next != 1 || !out.More && r.MaxSeq > 1 || out.Ops[0].Table == "" || out.Ops[0].HLC == "" {
		t.Fatalf("ops: %+v", out)
	}
	a.must("GET", fmt.Sprintf("/mesh/ops?origin=%s&after=%d", a.m.NodeID, r.MaxSeq), nil, &out)
	if len(out.Ops) != 0 || out.More || out.Next != r.MaxSeq {
		t.Fatalf("past the end: %+v", out)
	}
	if code := a.do("GET", "/mesh/ops?origin=x", nil, nil); code != 400 {
		t.Fatalf("missing after: %d", code)
	}
	// the ack of the paging call is stored (compaction horizon)
	if n := a.count(`SELECT COUNT(*) FROM sync_ack WHERE peer_id=? AND origin=? AND seq=0`, b.m.NodeID, a.m.NodeID); n != 1 {
		t.Fatal("ack not recorded")
	}
	req, _ := http.NewRequest("GET", a.url+"/api/v1/mesh/ops?origin=x&after=0", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 401 {
		t.Fatalf("unauthenticated: %v %v", err, resp)
	}
}
