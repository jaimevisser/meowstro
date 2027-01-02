package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// ownedWorld sets up node A with a project, an account, an agent, a worktree, a replica row, a session and messages.
func ownedWorld(t *testing.T, a *DB) (proj Project, ag Agent, sess Session) {
	t.Helper()
	ctx := context.Background()
	a.UpsertNode(ctx, Node{ID: "NODEA", Name: "a", IsSelf: true, LastSeenAt: Now()})
	acc, err := a.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	proj, _ = a.CreateProject(ctx, Project{Name: "p"})
	ag, err = a.CreateAgent(ctx, Agent{Name: "Biscuit", Kind: "agent", ProjectID: proj.ID, NodeID: "NODEA", AccountID: acc.ID, Status: "idle",
		Settings: json.RawMessage(`{"scratch_dir":"/home/a/secret/path","max_children":2}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateWorktree(ctx, Worktree{ProjectID: proj.ID, AgentID: ag.ID, NodeID: "NODEA", Path: "/home/a/wt", Branch: "b", BaseRef: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetReplica(ctx, proj.ID, "NODEA", "/home/a/repos/p.git", true); err != nil {
		t.Fatal(err)
	}
	sess, err = a.CreateSession(ctx, ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func TestOwnedCaptureIsPointerAndPrunesOlderOps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := syncDB(t, "NODEA")
	_, ag, _ := ownedWorld(t, a)
	for i := 0; i < 5; i++ {
		a.SetAgentStatus(ctx, ag.ID, "working", fmt.Sprintf("turn %d", i))
	}
	var n int
	a.QueryRow(`SELECT COUNT(*) FROM oplog WHERE tbl='agent' AND pk=?`, ag.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("%d agent ops, want 1 (older ones are replaced)", n)
	}
	var cols *string
	a.QueryRow(`SELECT cols FROM oplog WHERE tbl='agent' AND pk=?`, ag.ID).Scan(&cols)
	if cols != nil {
		t.Fatalf("pointer op carries columns: %s", *cols)
	}
	a.QueryRow(`SELECT COUNT(*) FROM crdt_clock WHERE tbl IN ('agent','session','message')`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d clock rows for owned tables", n)
	}
	// serving inlines the current row, redacted
	ops, _, _ := a.OpsAfter(ctx, "NODEA", 0, 1000, 1<<20)
	raw, _ := json.Marshal(ops)
	for _, bad := range []string{"/home/a/wt", "/home/a/repos", "secret/path"} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("a path leaves the node: %s in %s", bad, raw)
		}
	}
	if !strings.Contains(string(raw), "turn 4") || !strings.Contains(string(raw), "max_children") {
		t.Fatalf("the op does not carry the current row: %s", raw)
	}
}

func TestOwnedReplicatesAndTranscriptMatches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	proj, ag, sess := ownedWorld(t, a)
	for i := 0; i < 3; i++ {
		a.AddMessage(ctx, sess.ID, "assistant", map[string]any{"text": fmt.Sprintf("m%d", i)})
	}
	a.PutAttachment(ctx, "image/png", []byte("PNGDATA"))
	fi, _ := a.CreateFeedItem(ctx, FeedItem{AgentID: ag.ID, Kind: "question", Title: "q"})
	// the shared half (project, account) comes in the same pull
	if ap, pk, _ := ship(t, a, b, "NODEA"); pk != 0 {
		t.Fatalf("applied %d, parked %d: %v", ap, pk, mustParked(b))
	}
	var seqs, status, wtPath, repoPath, scratch, owner string
	b.QueryRow(`SELECT group_concat(seq) FROM message WHERE session_id=? ORDER BY seq`, sess.ID).Scan(&seqs)
	if seqs != "1,2,3" {
		t.Fatalf("transcript seqs %q", seqs)
	}
	b.QueryRow(`SELECT status FROM agent WHERE id=?`, ag.ID).Scan(&status)
	b.QueryRow(`SELECT path FROM worktree WHERE agent_id=?`, ag.ID).Scan(&wtPath)
	b.QueryRow(`SELECT repo_path FROM project_replica WHERE project_id=?`, proj.ID).Scan(&repoPath)
	b.QueryRow(`SELECT COALESCE(json_extract(settings,'$.scratch_dir'),'') FROM agent WHERE id=?`, ag.ID).Scan(&scratch)
	b.QueryRow(`SELECT node_id FROM agent WHERE id=?`, ag.ID).Scan(&owner)
	if status != "idle" || wtPath != "" || repoPath != "" || scratch != "" || owner != "NODEA" {
		t.Fatalf("status=%q wt=%q repo=%q scratch=%q owner=%q", status, wtPath, repoPath, scratch, owner)
	}
	var state string
	var size int
	var dlen int
	b.QueryRow(`SELECT blob_state,size,length(data) FROM attachment`).Scan(&state, &size, &dlen)
	if state != "remote" || size != 7 || dlen != 0 {
		t.Fatalf("attachment state=%q size=%d data=%d", state, size, dlen)
	}
	var fiTitle string
	if b.QueryRow(`SELECT title FROM feed_item WHERE id=?`, fi.ID).Scan(&fiTitle) != nil || fiTitle != "q" {
		t.Fatal("feed item missing on the replica")
	}
	// the replica did not create ops of its own for what it applied
	if n, _ := b.LocalSeq(ctx); n != 0 {
		t.Fatalf("applying remote rows wrote %d local ops", n)
	}
	// a later change is a pointer op again and the replay is a no-op
	a.SetAgentStatus(ctx, ag.ID, "working", "x")
	ship(t, a, b, "NODEA")
	b.QueryRow(`SELECT status FROM agent WHERE id=?`, ag.ID).Scan(&status)
	if status != "working" {
		t.Fatalf("status %q", status)
	}
	if ap, _, _ := ship(t, a, b, "NODEA"); ap != 0 {
		t.Fatalf("replay applied %d", ap)
	}
	// delete propagates (cascades the messages)
	if _, err := a.Exec(`DELETE FROM agent WHERE id=?`, ag.ID); err != nil {
		// feed_item has no cascade: remove it first
		a.Exec(`DELETE FROM feed_item WHERE agent_id=?`, ag.ID)
		a.Exec(`DELETE FROM worktree WHERE agent_id=?`, ag.ID)
		if _, err := a.Exec(`DELETE FROM agent WHERE id=?`, ag.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, pk, _ := ship(t, a, b, "NODEA"); pk != 0 {
		t.Fatalf("parked %v", mustParked(b))
	}
	var c int
	b.QueryRow(`SELECT COUNT(*) FROM agent WHERE id=?`, ag.ID).Scan(&c)
	if c != 0 {
		t.Fatal("agent delete did not propagate")
	}
}

func mustParked(db *DB) []ParkedOp {
	p, _ := db.ListParked(context.Background())
	return p
}

func TestOwnedRejectsOpsFromANonOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	_, ag, sess := ownedWorld(t, a)
	ship(t, a, b, "NODEA")
	// C forges a message and an agent update for A's agent
	forged := []Op{
		{Origin: "NODEC", Seq: 1, HLC: fmt.Sprintf("%013d-0000-NODEC", Now()), Table: "message", PK: "FORGED", Op: "put", Ins: true, Cols: map[string]json.RawMessage{
			"session_id": json.RawMessage(`"` + sess.ID + `"`), "seq": json.RawMessage(`99`), "role": json.RawMessage(`"user"`), "content": json.RawMessage(`"{}"`), "created_at": json.RawMessage(`1`)}},
		{Origin: "NODEC", Seq: 2, HLC: fmt.Sprintf("%013d-0001-NODEC", Now()), Table: "agent", PK: ag.ID, Op: "put", Ins: true, Cols: map[string]json.RawMessage{
			"name": json.RawMessage(`"Hacked"`), "kind": json.RawMessage(`"agent"`), "avatar_seed": json.RawMessage(`"x"`), "node_id": json.RawMessage(`"NODEA"`), "account_id": json.RawMessage(`"x"`), "status": json.RawMessage(`"idle"`),
			"status_text": json.RawMessage(`""`), "epoch": json.RawMessage(`0`), "failover": json.RawMessage(`0`), "settings": json.RawMessage(`"{}"`), "created_at": json.RawMessage(`1`)}},
		{Origin: "NODEC", Seq: 3, HLC: fmt.Sprintf("%013d-0002-NODEC", Now()), Table: "agent", PK: ag.ID, Op: "del"},
	}
	if _, _, _, err := b.ApplyOps(ctx, "NODEC", forged, Now()); err != nil {
		t.Fatal(err)
	}
	var name string
	var n int
	b.QueryRow(`SELECT name FROM agent WHERE id=?`, ag.ID).Scan(&name)
	b.QueryRow(`SELECT COUNT(*) FROM message WHERE id='FORGED'`).Scan(&n)
	if name != "Biscuit" || n != 0 {
		t.Fatalf("a forged op was applied: name=%q forged messages=%d", name, n)
	}
	rej := 0
	for _, p := range mustParked(b) {
		if p.Rejected {
			rej++
		}
	}
	if rej != 3 {
		t.Fatalf("%d rejected ops listed, want 3: %v", rej, mustParked(b))
	}
	if ap, _, _ := b.RetryParked(ctx); ap != 0 {
		t.Fatalf("a rejected op was retried (%d)", ap)
	}
}

func TestOwnedOrderingAcrossOriginsParksAndRecovers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	_, ag, sess := ownedWorld(t, a)
	_ = ag
	a.AddMessage(ctx, sess.ID, "user", "hi")
	// ship only the tail (messages) first: its session is not here yet -> owner unknown -> parked
	ops, _, _ := a.OpsAfter(ctx, "NODEA", 0, 1000, 1<<20)
	var tail []Op
	for _, o := range ops {
		if o.Table == "message" {
			tail = append(tail, o)
		}
	}
	if _, pk, _, _ := b.ApplyOps(ctx, "NODEA", tail, Now()); pk != 1 {
		t.Fatalf("parked %d, want 1", pk)
	}
	// the full history arrives later (cursor already past the tail op; the earlier ones are applied by a resend)
	var head []Op
	for _, o := range ops {
		if o.Table != "message" {
			head = append(head, o)
		}
	}
	if _, err := b.Exec(`UPDATE sync_cursor SET last_seq=0 WHERE origin='NODEA'`); err != nil {
		t.Fatal(err)
	}
	if _, pk, _, _ := b.ApplyOps(ctx, "NODEA", head, Now()); pk != 0 {
		t.Fatalf("parked %v", mustParked(b))
	}
	if n, _, _ := b.RetryParked(ctx); n != 1 {
		t.Fatalf("retry applied %d, want 1", n)
	}
	var c int
	b.QueryRow(`SELECT COUNT(*) FROM message`).Scan(&c)
	if c != 1 {
		t.Fatalf("%d messages", c)
	}
}

func TestOwnedHistoryDays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	_, _, sess := ownedWorld(t, a)
	a.AddMessage(ctx, sess.ID, "user", "new")
	a.AddMessage(ctx, sess.ID, "user", "old")
	a.Exec(`UPDATE message SET created_at=? WHERE seq=2`, Now()-40*24*3600*1000)
	b.SetSetting(ctx, "sync.history_days", "30")
	ship(t, a, b, "NODEA")
	var c int
	b.QueryRow(`SELECT COUNT(*) FROM message`).Scan(&c)
	if c != 1 {
		t.Fatalf("%d messages kept, want only the recent one", c)
	}
	if ps := mustParked(b); len(ps) != 0 {
		t.Fatalf("parked %v", ps)
	}
}

func TestOwnedBackfillAddsNewTablesOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a := syncDB(t, "NODEA")
	ownedWorld(t, a)
	n1, _ := a.LocalSeq(ctx)
	if err := a.SyncInstall(ctx, "NODEA"); err != nil { // a restart: no second backfill
		t.Fatal(err)
	}
	if n2, _ := a.LocalSeq(ctx); n1 != n2 {
		t.Fatalf("a restart wrote ops: %d -> %d", n1, n2)
	}
	// a pre-stage-3 node: rows exist, sync_backfill only knows the shared tables
	a.Exec(`DELETE FROM sync_backfill WHERE tbl IN ('agent','message','session')`)
	if err := a.SyncInstall(ctx, "NODEA"); err != nil {
		t.Fatal(err)
	}
	var c int
	a.QueryRow(`SELECT COUNT(*) FROM oplog WHERE tbl='agent'`).Scan(&c)
	if c != 1 {
		t.Fatalf("agent ops %d after backfill", c)
	}
}

func TestBlobFillVerifiesSHA(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	id, _ := a.PutAttachment(ctx, "image/png", []byte("real bytes"))
	ship(t, a, b, "NODEA")
	if err := b.FillBlob(ctx, id, []byte("forged bytes")); err != ErrBlobMismatch {
		t.Fatalf("forged blob accepted: %v", err)
	}
	var st string
	b.QueryRow(`SELECT blob_state FROM attachment WHERE id=?`, id).Scan(&st)
	if st != "remote" {
		t.Fatalf("state %q", st)
	}
	if err := b.FillBlob(ctx, id, []byte("real bytes")); err != nil {
		t.Fatal(err)
	}
	at, _ := b.GetAttachment(ctx, id)
	if at.Remote || string(at.Data) != "real bytes" {
		t.Fatalf("%+v", at)
	}
	// the bytes are served by sha afterwards, and a remote row is not
	if d, _, err := b.BlobBySHA(ctx, at.SHA256); err != nil || string(d) != "real bytes" {
		t.Fatalf("serve: %v", err)
	}
}

// A relays what it owns through B to C (A and C are not paired): B serves A's ops from its own replica rows.
func TestOwnedRelaysThroughAReplica(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, c := syncDB(t, "NODEA"), syncDB(t, "NODEB"), syncDB(t, "NODEC")
	_, ag, sess := ownedWorld(t, a)
	a.AddMessage(ctx, sess.ID, "user", "relay me")
	ship(t, a, b, "NODEA")
	if _, pk, _ := ship(t, b, c, "NODEA"); pk != 0 {
		t.Fatalf("parked on C: %v", mustParked(c))
	}
	var n int
	c.QueryRow(`SELECT COUNT(*) FROM message m JOIN session s ON s.id=m.session_id WHERE s.agent_id=?`, ag.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("C has %d messages", n)
	}
	var owner, path string
	c.QueryRow(`SELECT node_id FROM agent WHERE id=?`, ag.ID).Scan(&owner)
	c.QueryRow(`SELECT path FROM worktree WHERE agent_id=?`, ag.ID).Scan(&path)
	if owner != "NODEA" || path != "" {
		t.Fatalf("owner %q path %q", owner, path)
	}
}

// Decision 6: nothing secret leaves the node, also not through a free-form column.
func TestSyncStripsSecretsFromSharedRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := syncDB(t, "NODEA"), syncDB(t, "NODEB")
	acc, _ := a.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true", Env: json.RawMessage(`{"ANTHROPIC_API_KEY":"sk-SECRET-1","MEOWSTRO_QUOTA_5H":"5"}`)})
	urls := map[string]string{
		"https://user:ghp_SECRET2@github.com/o/r.git":     "https://github.com/o/r.git",
		"https://github.com/o/r.git?token=SECRET3":        "https://github.com/o/r.git",
		"git@github.com:o/plain.git":                      "git@github.com:o/plain.git",
		"https://github.com/o/at.git":                     "https://github.com/o/at.git",
		"https://x-access-token:SECRET4@host.io:8443/a/b": "https://host.io:8443/a/b",
	}
	n := 0
	want := map[string]string{} // project name -> expected url on the peer
	for u, w := range urls {
		n++
		name := fmt.Sprintf("p%d", n)
		if _, err := a.CreateProject(ctx, Project{Name: name, UpstreamKind: "git", UpstreamURL: u}); err != nil {
			t.Fatal(err)
		}
		want[name] = w
	}
	// an edit of the URL later is redacted too
	p, _ := a.CreateProject(ctx, Project{Name: "edited", UpstreamKind: "git", UpstreamURL: "https://github.com/o/x.git"})
	a.Exec(`UPDATE project SET upstream_url='https://u:SECRET5@github.com/o/x.git' WHERE id=?`, p.ID)
	want["edited"] = "https://github.com/o/x.git"
	ops, _, _ := a.OpsAfter(ctx, "NODEA", 0, 1000, 1<<20)
	raw, _ := json.Marshal(ops)
	for _, bad := range []string{"SECRET", "sk-"} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("a secret is in the ops (%s): %s", bad, raw)
		}
	}
	if !strings.Contains(string(raw), `"provider_account"`) || strings.Contains(string(raw), "ANTHROPIC") || strings.Contains(string(raw), "MEOWSTRO_QUOTA") {
		t.Fatalf("account op: %s", raw)
	}
	ship(t, a, b, "NODEA")
	for name, w := range want {
		var got string
		b.QueryRow(`SELECT upstream_url FROM project WHERE name=?`, name).Scan(&got)
		if got != w {
			t.Errorf("%s: peer has %q, want %q", name, got, w)
		}
	}
	var env string
	b.QueryRow(`SELECT env FROM provider_account WHERE id=?`, acc.ID).Scan(&env)
	if env != "{}" {
		t.Fatalf("peer account env %q", env)
	}
	// a hostile peer sending credentials in a URL: stripped on receive
	evil := []Op{{Origin: "NODEX", Seq: 1, HLC: fmt.Sprintf("%013d-0000-NODEX", Now()), Table: "project", PK: "EVIL", Op: "put", Ins: true, Cols: map[string]json.RawMessage{
		"name": json.RawMessage(`"evil"`), "upstream_kind": json.RawMessage(`"git"`), "upstream_url": json.RawMessage(`"https://u:SECRET6@h.io/r.git?t=SECRET7"`),
		"default_branch": json.RawMessage(`""`), "context": json.RawMessage(`""`), "settings": json.RawMessage(`"{}"`), "created_at": json.RawMessage(`1`)}}}
	if _, _, _, err := b.ApplyOps(ctx, "NODEX", evil, Now()); err != nil {
		t.Fatal(err)
	}
	var got string
	b.QueryRow(`SELECT upstream_url FROM project WHERE id='EVIL'`).Scan(&got)
	if got != "https://h.io/r.git" {
		t.Fatalf("received url %q", got)
	}
}
