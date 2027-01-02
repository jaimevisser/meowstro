package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) (*DB, Node, Account, Project) {
	t.Helper()
	db, err := openTest(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	n := Node{ID: NewID(), Name: "test", IsSelf: true, LastSeenAt: Now()}
	if err := db.UpsertNode(ctx, n); err != nil {
		t.Fatal(err)
	}
	a, err := db.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "fake · test", Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := db.CreateProject(ctx, Project{Name: "proj"})
	if err != nil {
		t.Fatal(err)
	}
	return db, n, a, p
}

func TestAgentMessagesFeed(t *testing.T) {
	t.Parallel()
	db, n, a, p := setup(t)
	ctx := context.Background()
	ag, err := db.CreateAgent(ctx, Agent{Name: "Biscuit", Kind: "agent", ProjectID: p.ID, NodeID: n.ID, AccountID: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.GetAgent(ctx, ag.ID)
	if err != nil || got.NodeName != "test" || got.AccountLabel != "fake · test" || len(got.ProjectIDs) != 1 {
		t.Fatalf("agent %+v err %v", got, err)
	}
	s1, _ := db.CreateSession(ctx, ag.ID)
	m1, err := db.AddMessage(ctx, s1.ID, "user", []map[string]string{{"type": "text", "text": "hi"}})
	if err != nil || m1.Seq != 1 || m1.AgentID != ag.ID {
		t.Fatalf("m1 %+v %v", m1, err)
	}
	s2, _ := db.CreateSession(ctx, ag.ID)
	m2, _ := db.AddMessage(ctx, s2.ID, "assistant", []map[string]string{{"type": "text", "text": "yo"}})
	if m2.Seq != 2 {
		t.Fatalf("seq across sessions = %d", m2.Seq)
	}
	msgs, _ := db.ListMessages(ctx, ag.ID, 1, 0)
	if len(msgs) != 1 || msgs[0].Seq != 2 {
		t.Fatalf("after_seq: %+v", msgs)
	}
	f, err := db.CreateFeedItem(ctx, FeedItem{AgentID: ag.ID, Kind: "question", Title: "ok?"})
	if err != nil || f.AgentName != "Biscuit" || f.State != "open" {
		t.Fatalf("feed %+v %v", f, err)
	}
	if err := db.ResolveFeed(ctx, f.ID, "answered", "yes"); err != nil {
		t.Fatal(err)
	}
	if err := db.ResolveFeed(ctx, f.ID, "answered", "again"); err != ErrNotFound {
		t.Fatalf("double resolve should fail, got %v", err)
	}
	open, _ := db.ListFeed(ctx, "open")
	if len(open) != 0 {
		t.Fatal("feed not resolved")
	}
}

func TestCanvasTasksSearchUsage(t *testing.T) {
	t.Parallel()
	db, n, a, p := setup(t)
	ctx := context.Background()
	it, _ := db.CreateCanvasItem(ctx, CanvasItem{ProjectID: p.ID, Type: "note", W: 10, H: 10})
	it2, _ := db.CreateCanvasItem(ctx, CanvasItem{ProjectID: p.ID, Type: "note"})
	if _, err := db.CreateCanvasEdge(ctx, CanvasEdge{ProjectID: p.ID, From: it.ID, To: it2.ID}); err != nil {
		t.Fatal(err)
	}
	items, edges, _ := db.Canvas(ctx, p.ID)
	if len(items) != 2 || len(edges) != 1 {
		t.Fatal("canvas", len(items), len(edges))
	}
	db.DeleteCanvasItem(ctx, it.ID)
	_, edges, _ = db.Canvas(ctx, p.ID)
	if len(edges) != 0 {
		t.Fatal("edge should cascade")
	}
	ag, _ := db.CreateAgent(ctx, Agent{Name: "A", Kind: "agent", ProjectID: p.ID, NodeID: n.ID, AccountID: a.ID})
	tk, _ := db.CreateTask(ctx, Task{AgentID: ag.ID, Name: "t", Command: "echo", Cwd: "/"})
	db.AppendTaskOutput(ctx, tk.ID, []byte("hello "))
	db.AppendTaskOutput(ctx, tk.ID, []byte("world"))
	out, cur, _ := db.TaskOutput(ctx, tk.ID, 0)
	if string(out) != "hello world" || cur != 2 {
		t.Fatalf("%q %d", out, cur)
	}
	out, _, _ = db.TaskOutput(ctx, tk.ID, 1)
	if string(out) != "world" {
		t.Fatal(string(out))
	}
	code := 3
	db.FinishTask(ctx, tk.ID, "failed", &code)
	got, _ := db.GetTask(ctx, tk.ID)
	if got.State != "failed" || got.ExitCode == nil || *got.ExitCode != 3 {
		t.Fatalf("%+v", got)
	}
	db.Index(ctx, "agent", ag.ID, "Biscuit", "writes the sqlite store")
	hits, err := db.Search(ctx, "sqli", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("search %v %v", hits, err)
	}
	db.PutUsage(ctx, a.ID, "5h", 62, 100, 0)
	u, _ := db.ListUsage(ctx)
	if len(u) != 1 || len(u[0].Windows) != 1 || u[0].Windows[0].Percent != 62 {
		t.Fatalf("%+v", u)
	}
	e1, _ := db.AddEvent(ctx, "x", "", "", map[string]int{"a": 1})
	e2, _ := db.AddEvent(ctx, "y", "", "", nil)
	evs, _ := db.ListEvents(ctx, e1.ID, 10)
	if len(evs) != 1 || evs[0].ID != e2.ID {
		t.Fatal("events")
	}
}

func TestCatMessages(t *testing.T) {
	t.Parallel()
	db, n, acc, p := setup(t)
	ctx := context.Background()
	mk := func(name, kind string) Agent {
		a, err := db.CreateAgent(ctx, Agent{Name: name, Kind: kind, ProjectID: p.ID, NodeID: n.ID, AccountID: acc.ID, Status: "idle"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	pv, kid, other := mk("Boss", "purrvisor"), mk("Kid", "agent"), mk("Other", "agent")
	var ids []string
	for _, c := range []struct {
		from, to Agent
		kind     string
	}{{pv, kid, "prompt"}, {kid, pv, "question"}, {pv, other, "prompt"}} {
		m, err := db.AddCatMessage(ctx, CatMessage{From: CatRef{ID: c.from.ID}, To: CatRef{ID: c.to.ID}, Kind: c.kind, Text: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if m.From.Name != c.from.Name || m.To.Kind != c.to.Kind {
			t.Fatalf("refs not resolved: %+v", m)
		}
		ids = append(ids, m.ID)
	}
	got, _ := db.ListCatMessages(ctx, pv.ID, "", "", "", 10)
	if len(got) != 3 || got[0].ID != ids[2] {
		t.Fatalf("newest first, both directions: %+v", got)
	}
	got, _ = db.ListCatMessages(ctx, pv.ID, kid.ID, "", "", 10)
	if len(got) != 2 {
		t.Fatalf("with: %+v", got)
	}
	got, _ = db.ListCatMessages(ctx, pv.ID, "", "prompt", ids[2], 10)
	if len(got) != 1 || got[0].ID != ids[0] {
		t.Fatalf("kind+before: %+v", got)
	}
	// archived cats still resolve
	db.EndAgent(ctx, pv.ID)
	got, _ = db.ListCatMessages(ctx, kid.ID, "", "", "", 10)
	if len(got) != 2 || got[0].From.Name != "Boss" && got[1].From.Name != "Boss" {
		t.Fatalf("ended cat: %+v", got)
	}
}

func TestCatPairsAndCC(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := openTest(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n := Node{ID: NewID(), Name: "test", IsSelf: true, LastSeenAt: Now()}
	db.UpsertNode(ctx, n)
	acc, _ := db.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "fake", Command: "true"})
	mk := func(name string) Agent {
		a, err := db.CreateAgent(ctx, Agent{Name: name, Kind: "agent", NodeID: n.ID, AccountID: acc.ID, Status: "idle"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	x, y, z := mk("X"), mk("Y"), mk("Z")

	// counts per pair, symmetric; an outside input to x resets its pairs except the one with the sender
	for i := 0; i < 3; i++ {
		db.BumpCatPair(ctx, x.ID, y.ID)
		db.BumpCatPair(ctx, y.ID, x.ID)
	}
	db.BumpCatPair(ctx, x.ID, z.ID)
	if p, _ := db.GetCatPair(ctx, y.ID, x.ID); p.Count != 6 {
		t.Fatalf("pair count %d", p.Count)
	}
	db.ResetCatPairs(ctx, x.ID, y.ID) // x got a message from y: only the pair with z resets
	if p, _ := db.GetCatPair(ctx, x.ID, y.ID); p.Count != 6 {
		t.Fatalf("pair with the sender must not reset: %d", p.Count)
	}
	if p, _ := db.GetCatPair(ctx, x.ID, z.ID); p.Count != 0 {
		t.Fatalf("other pair must reset: %d", p.Count)
	}
	db.ResetCatPairs(ctx, x.ID, "")
	if p, _ := db.GetCatPair(ctx, x.ID, y.ID); p.Count != 0 {
		t.Fatalf("user input must reset: %d", p.Count)
	}

	// a pause survives a restart, is found by its Hairball, and is not reset by outside input
	feed, _ := db.CreateFeedItem(ctx, FeedItem{AgentID: x.ID, Kind: "question", Title: "loop", Options: []byte("[]")})
	db.BumpCatPair(ctx, x.ID, y.ID)
	db.PauseCatPair(ctx, x.ID, y.ID, feed.ID)
	db.ResetCatPairs(ctx, x.ID, "")
	db.Close()
	db, err = openTest(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, _ := db.GetCatPair(ctx, y.ID, x.ID)
	if !p.Paused || p.FeedID != feed.ID || p.Count != 1 {
		t.Fatalf("pause not persisted: %+v", p)
	}
	if bp, ok := db.CatPairByFeed(ctx, feed.ID); !ok || bp.A != p.A {
		t.Fatalf("pair by feed: %+v %v", bp, ok)
	}
	db.ResumeCatPair(ctx, x.ID, y.ID)
	if p, _ := db.GetCatPair(ctx, x.ID, y.ID); p.Paused || p.Count != 0 {
		t.Fatalf("resume: %+v", p)
	}

	// supervisor copies: listed for the cc agent, with cc refs
	cm, err := db.AddCatMessageCC(ctx, CatMessage{From: CatRef{ID: x.ID}, To: CatRef{ID: y.ID}, Kind: "note", Text: "hi"}, []string{z.ID})
	if err != nil || len(cm.CC) != 1 || cm.CC[0].ID != z.ID {
		t.Fatalf("cc: %+v %v", cm, err)
	}
	got, _ := db.ListCatMessages(ctx, z.ID, "", "", "", 10)
	if len(got) != 1 || got[0].ID != cm.ID || len(got[0].CC) != 1 {
		t.Fatalf("cc agent list: %+v", got)
	}
	got, _ = db.ListCatMessages(ctx, z.ID, x.ID, "", "", 10)
	if len(got) != 1 {
		t.Fatalf("with filter matches either end: %+v", got)
	}
	got, _ = db.ListCatMessages(ctx, x.ID, "", "", "", 10)
	if len(got) != 1 || got[0].CC == nil {
		t.Fatalf("cc must be an array: %+v", got)
	}
}

func TestMigrationTurnsPendingWakeupsIntoOnceBoops(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := openTest(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n := Node{ID: NewID(), Name: "n", IsSelf: true, LastSeenAt: Now()}
	db.UpsertNode(ctx, n)
	acc, _ := db.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	p, _ := db.CreateProject(ctx, Project{Name: "p"})
	ag, err := db.CreateAgent(ctx, Agent{Name: "A", Kind: "purrvisor", ProjectID: p.ID, NodeID: n.ID, AccountID: acc.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	// go back to schema version 8: the wakeup table exists again, with a pending, an overdue and a done row
	for _, q := range []string{
		`CREATE TABLE wakeup (id TEXT PRIMARY KEY, agent_id TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE, at INTEGER NOT NULL, note TEXT NOT NULL, done INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL DEFAULT 'once')`,
		`INSERT INTO wakeup(id,agent_id,at,note,done) VALUES('W1','` + ag.ID + `',4102444800000,'check CI',0)`,
		`INSERT INTO wakeup(id,agent_id,at,note,done) VALUES('W2','` + ag.ID + `',1000,'overdue',0)`,
		`INSERT INTO wakeup(id,agent_id,at,note,done) VALUES('W3','` + ag.ID + `',2000,'already fired',1)`,
		`DROP TABLE forward_request`, // 202701012100_forward_request ran at Open and runs again (its index goes with it)
		`DROP TABLE node_unpaired`,   // 202701011800_node_unpaired ran at Open and runs again
		`ALTER TABLE attachment DROP COLUMN orig_size`,
		`ALTER TABLE attachment DROP COLUMN orig_height`,
		`ALTER TABLE attachment DROP COLUMN orig_width`,
		`ALTER TABLE attachment DROP COLUMN height`,
		`ALTER TABLE attachment DROP COLUMN width`,
		`DROP TRIGGER backlog_item_claim_gone`, // 202701011700_backlog_claim_gone ran at Open and runs again
		`DROP TABLE backlog_claim_gone`,
		`DROP TRIGGER backlog_work_done`, // 202701011600_backlog_claim ran at Open and runs again (claim_head goes with backlog_item)
		`DROP TRIGGER backlog_work_cancelled`,
		`DROP TRIGGER backlog_work_deleted`,
		`DROP VIEW backlog_claim_newid`,
		`DROP TABLE backlog_claim`,
		`DROP TABLE deploy_request`, // 202701011200_deploy_requests ran at Open and runs again
		`DROP TABLE deploy`,
		`ALTER TABLE message DROP COLUMN delivery`, // 0036 ran at Open and runs again
		`ALTER TABLE message DROP COLUMN delivered_at`,
		`DROP TABLE vault_access`,       // 0035 ran at Open and runs again (its columns go with vault_secret)
		`DROP TABLE vault_secret_value`, // 0033 ran at Open and runs again
		`DROP TABLE vault_secret`,
		`DROP TABLE job_output`, // 0032 ran at Open and runs again
		`DROP TABLE job`,
		`DROP INDEX task_retry_of`,
		`ALTER TABLE task DROP COLUMN retry_of`,
		`ALTER TABLE task DROP COLUMN reason`,
		`ALTER TABLE task DROP COLUMN remote_seq`,
		`ALTER TABLE task DROP COLUMN snapshot_dirty`,
		`ALTER TABLE task DROP COLUMN base_head`,
		`ALTER TABLE task DROP COLUMN snapshot`,
		`ALTER TABLE task DROP COLUMN placement`,
		`ALTER TABLE task DROP COLUMN node_id`,
		`ALTER TABLE task DROP COLUMN heavy`, // 0030 ran at Open and runs again
		`ALTER TABLE task DROP COLUMN queued_at`,
		`DROP TABLE secret_version`, // 0023 ran at Open and runs again
		`DROP TABLE secret_envelope`,
		`DROP TABLE node_key`,              // 0022 ran at Open and runs again
		`DROP TABLE sync_snapshot`,         // 0021 ran at Open and runs again
		`DROP TRIGGER attachment_set_size`, // 0020 ran at Open and runs again
		`ALTER TABLE attachment DROP COLUMN size`,
		`ALTER TABLE attachment DROP COLUMN blob_state`,
		`DROP TABLE issue_link`, // 0034 ran at Open and runs again
		`DROP TABLE issue_sync`,
		`DROP TABLE backlog_dep`, // 0031 ran at Open and runs again (its triggers go with work_item)
		`DROP TABLE backlog_item`,
		`DROP TABLE work_queue`, // 0028 ran at Open and runs again
		`DROP TABLE work_item`,
		`DROP TABLE assignment_review`, // 0026 ran at Open and runs again
		`ALTER TABLE assignment DROP COLUMN submission_seq`,
		`ALTER TABLE assignment DROP COLUMN requirements`,
		`ALTER TABLE assignment DROP COLUMN deliverables`,
		`ALTER TABLE assignment DROP COLUMN constraints`,
		`ALTER TABLE assignment DROP COLUMN escalated_at`, // 0025 ran at Open and runs again
		`ALTER TABLE assignment DROP COLUMN unverified_reports`,
		`DROP INDEX task_assignment`, // 0024 ran at Open and runs again
		`ALTER TABLE task DROP COLUMN dirty_end`,
		`ALTER TABLE task DROP COLUMN dirty_start`,
		`ALTER TABLE task DROP COLUMN head_end`,
		`ALTER TABLE task DROP COLUMN head_start`,
		`ALTER TABLE task DROP COLUMN assignment_id`,
		`DROP INDEX assignment_one_active`,
		`DROP TABLE assignment`,
		`DROP TABLE sync_backfill`,
		`DROP TABLE oplog_horizon`,
		`DROP TABLE sync_state`, // 0019 ran at Open and runs again
		`DROP TABLE oplog`,
		`DROP TABLE crdt_clock`,
		`DROP TABLE sync_cursor`,
		`DROP TABLE sync_ack`,
		`DROP TABLE sync_parked`,
		`DROP TABLE sync_peer`,     // 0018 ran at Open and runs again
		`DROP TABLE knowledge_fts`, // 0017 ran at Open and runs again
		`DROP TABLE knowledge_entry`,
		`ALTER TABLE agent_project DROP COLUMN pos`,         // 0016 ran at Open and runs again
		`ALTER TABLE project DROP COLUMN git_credential_id`, // 0015 ran at Open and runs again
		`DROP TABLE git_credential_secret`,
		`DROP TABLE git_credential`,
		`DROP TABLE mcp_server`,                          // 0014 ran at Open and runs again
		`DROP TABLE turn_usage`,                          // 0010 ran at Open and runs again
		`ALTER TABLE session DROP COLUMN credits_nano`,   // 0012 ran at Open and runs again
		`ALTER TABLE session DROP COLUMN context_window`, // 0013 ran at Open and runs again
		`ALTER TABLE session DROP COLUMN context_tokens`,
		`DROP INDEX message_role_created`, // 0011 ran at Open and runs again
		`DROP TABLE schema_migrations`,    // a positional-era database: carried over as 0001..0008
		`PRAGMA user_version = 8`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	db, err = openTest(path) // runs 0009
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bs, _ := db.ListBoops(ctx)
	if len(bs) != 2 {
		t.Fatalf("boops: %+v", bs)
	}
	by := map[string]Boop{}
	for _, b := range bs {
		by[b.ID] = b
	}
	w1, w2 := by["W1"], by["W2"]
	if w1.Name != "Wake-up" || w1.Source != "schedule" || w1.Prompt != "check CI" || !w1.Enabled || w1.NextFireAt != 4102444800000 || w1.AgentID != ag.ID ||
		string(w1.Config) != `{"kind":"once","at":4102444800000}` {
		t.Fatalf("W1 %+v", w1)
	}
	if !w2.Enabled || w2.NextFireAt <= 0 || w2.NextFireAt > 1000 {
		t.Fatalf("an overdue wake-up must be due right away: %+v", w2)
	}
	if due, _ := db.DueBoops(ctx, Now()); len(due) != 1 || due[0].ID != "W2" {
		t.Fatalf("due after migration: %+v", due)
	}
	if _, err := db.Exec(`SELECT 1 FROM wakeup`); err == nil {
		t.Fatal("the wakeup table must be gone")
	}
}

// A turn without a context size (a compact reports none) keeps the session's known context instead of zeroing it.
func TestTurnUsageKeepsContextWhenUnknown(t *testing.T) {
	t.Parallel()
	db, n, acc, _ := setup(t)
	ctx := context.Background()
	a, err := db.CreateAgent(ctx, Agent{Name: "c", Kind: "agent", NodeID: n.ID, AccountID: acc.ID})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := db.CreateSession(ctx, a.ID)
	if err := db.RecordTurnUsage(ctx, TurnUsage{AgentID: a.ID, SessionID: s.ID, Input: 5}, 90000); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordTurnUsage(ctx, TurnUsage{AgentID: a.ID, SessionID: s.ID}, 0); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetAgent(ctx, a.ID)
	if got.ContextTokens != 90000 || got.TokensTotal != 5 {
		t.Fatalf("context must survive a 0 turn, usage still recorded: %+v", got)
	}
}

func TestTurnUsagePrune(t *testing.T) {
	t.Parallel()
	db, n, acc, _ := setup(t)
	ctx := context.Background()
	a, err := db.CreateAgent(ctx, Agent{Name: "c", Kind: "agent", NodeID: n.ID, AccountID: acc.ID})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := db.CreateSession(ctx, a.ID)
	if err := db.RecordTurnUsage(ctx, TurnUsage{AgentID: a.ID, SessionID: s.ID, Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4}, 8); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetAgent(ctx, a.ID)
	if got.ContextTokens != 8 || got.TokensTotal != 10 {
		t.Fatalf("%+v", got)
	}
	if n, _ := db.PruneTurnUsage(ctx, Now()-1000); n != 0 {
		t.Fatalf("pruned fresh row: %d", n)
	}
	if n, _ := db.PruneTurnUsage(ctx, Now()+1000); n != 1 {
		t.Fatalf("pruned %d", n)
	}
}

// A task has one replacement: repeated, stale and post-reopen attempts get the same row back; nothing new is written.
func TestCreateRetryTaskIsDurableAndSingle(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := openTest(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n := Node{ID: NewID(), Name: "n", IsSelf: true, LastSeenAt: Now()}
	db.UpsertNode(ctx, n)
	acc, _ := db.CreateAccount(ctx, Account{Provider: "fake", Protocol: "fake", Label: "f", Command: "true"})
	ag, err := db.CreateAgent(ctx, Agent{Name: "A", Kind: "agent", NodeID: n.ID, AccountID: acc.ID, Status: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	old, _ := db.CreateTask(ctx, Task{AgentID: ag.ID, Name: "o", Command: "c", NodeID: n.ID, Placement: "pinned"})
	stale, _ := db.GetTask(ctx, old.ID) // a caller that read the old task before anybody retried it
	repl := Task{AgentID: ag.ID, Name: "o", Command: "c", NodeID: n.ID, Placement: "pinned"}
	first, created, err := db.CreateRetryTask(ctx, old.ID, repl)
	if err != nil || !created || first.RetryOf != old.ID {
		t.Fatalf("first: %+v %v %v", first, created, err)
	}
	again, created, err := db.CreateRetryTask(ctx, stale.ID, repl) // the stale caller proceeds
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("stale caller: %+v %v %v", again, created, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openTest(path) // reopened store: the link persisted
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	again, created, err = db.CreateRetryTask(ctx, old.ID, repl)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("after reopen: %+v %v %v", again, created, err)
	}
	var rows int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task WHERE retry_of=?`, old.ID).Scan(&rows)
	if o, _ := db.GetTask(ctx, old.ID); rows != 1 || !strings.Contains(o.Reason, first.ID) {
		t.Fatalf("%d replacements, old reason %q", rows, o.Reason)
	}
	// the index itself refuses a second row even if the transaction logic were bypassed
	if _, err := db.ExecContext(ctx, `INSERT INTO task(id,agent_id,name,command,cwd,state,wake_on,started_at,retry_of) VALUES('dup',?,'x','c','','running','{}',1,?)`, ag.ID, old.ID); err == nil {
		t.Fatal("a second replacement row was accepted")
	}
	if cur, err := db.RetryReplacement(ctx, old.ID); err != nil || cur.ID != first.ID {
		t.Fatalf("RetryReplacement: %+v %v", cur, err)
	}
}

func TestWeightedTokens(t *testing.T) {
	t.Parallel()
	db, n, acc, _ := setup(t)
	ctx := context.Background()
	a, err := db.CreateAgent(ctx, Agent{Name: "c", Kind: "agent", NodeID: n.ID, AccountID: acc.ID})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := db.CreateSession(ctx, a.ID)
	if err := db.RecordTurnUsage(ctx, TurnUsage{AgentID: a.ID, SessionID: s.ID, Input: 100, Output: 10, CacheRead: 1000, CacheWrite: 80}, 0); err != nil {
		t.Fatal(err)
	}
	got, _ := db.GetAgent(ctx, a.ID)
	// 100 + 5*10 + 0.1*1000 + 1.25*80 = 350
	if got.WeightedTokens != 350 {
		t.Fatalf("weighted_tokens %d, want 350", got.WeightedTokens)
	}
}
