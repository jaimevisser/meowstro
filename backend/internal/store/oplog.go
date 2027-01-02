package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Shared-table sync (docs/sync.md stage 2): SQLite triggers append every write to a synced table to `oplog`
// with a hybrid logical clock; remote ops are applied per column, last writer wins.

// syncTable is one table in the oplog registry. Columns are listed explicitly (not read from the schema) so a new
// column forces a decision: TestSyncRegistryCoversSchema fails until it is added here or to the exclusions.
type syncTable struct {
	Name   string
	PK     string
	Cols   []string // every synced column except the pk
	Filter string   // optional SQL condition on the row alias (%s), rows that do not match are not synced
	// Parent tables whose project_id says which project a change belongs to (for the change events).
	hasProject bool

	// Owned (pointer-mode) tables: ops carry no columns, the serving node inlines the current row and the receiver
	// upserts it, but only when the op's origin owns the row.
	Owned    bool
	PKCols   []string          // composite primary key (default: PK)
	Redact   map[string]string // column -> SQL expression (%s = row alias) sent instead of the value
	Defaults map[string]any    // insert-only columns a replica fills itself (not sent)
	OwnerCol string            // the row's own column that names the owner node
	OwnerSQL string            // or: a query (one ? = the OwnerArg column's value) returning the owner node id
	OwnerArg string
	NodeCols []string // columns that reference node(id): a stub node row is created when unknown
	HistCol  string   // timestamp column that sync.history_days applies to
	// Sweep: a late-joiner snapshot deletes the rows the serving owner no longer has (tables with OwnerCol always
	// are; with OwnerSQL=ownerOfAgent this opts in, matched through agent.node_id).
	Sweep bool
	// AppendOnly (owned): rows are deleted only by the cascade of a parent whose own delete op carries them, so no
	// delete op is captured (a cascade on one node would otherwise send deletes of rows other nodes own).
	AppendOnly bool
	// WholeRow (LWW, composite key): an update sends every column, not only the changed ones, so concurrent writes
	// are never mixed: the newest row wins as a whole.
	WholeRow bool
	// BeforePut runs in the apply transaction before a replica upserts a received row (cols = its decoded columns).
	// It clears a stale local row that would clash with a unique index the owner keeps (the clashing row's own later
	// op then restores it), or refuses the row: an error wrapping errNotOwner parks the op as rejected (never
	// retried), any other error fails it (retried). Not part of the registry hash.
	BeforePut func(ctx context.Context, c *sql.Conn, pk string, cols map[string]any) error
	// Rehome (owned) is the only way a put may change the owner of a row this node already holds (stored owner !=
	// op origin = the owner the put names). nil, the default for every table today, rejects such a put: a peer that
	// sends a row naming itself as owner cannot take it over. Cat move (docs/work-nodes.md#move-a-cat-between-nodes,
	// slice M0) will set it on `agent`, checking the epoch and an `agent_handover` row written by the old owner;
	// child rows never need it, they follow agent.node_id. Same error rule as BeforePut (from, to = old and new
	// owner). Not part of the registry hash.
	Rehome func(ctx context.Context, c *sql.Conn, o Op, from, to string) error

	// AfterApply runs inside the apply transaction, once per applied page (ApplyOps batch, parked retry or snapshot
	// page), after every op of the page and while sync_state.applying is still 1 (capture and guarded app triggers
	// stay silent). pks are the rows of this table the page changed (deduplicated, in first-change order; a deleted
	// row is included and no longer exists). An error rolls the page back like a failing op. Not part of the
	// registry hash: it changes no trigger.
	AfterApply func(ctx context.Context, c *sql.Conn, pks []string) error
}

func (t *syncTable) pkCols() []string {
	if len(t.PKCols) > 0 {
		return t.PKCols
	}
	return []string{t.PK}
}

// pkExpr is the SQL expression of the row's pk string ("a/b" for composite keys).
func (t *syncTable) pkExpr(alias string) string {
	cs := t.pkCols()
	parts := make([]string, len(cs))
	for i, c := range cs {
		if alias != "" {
			c = alias + "." + c
		}
		parts[i] = c
	}
	return strings.Join(parts, "||'/'||")
}

// SyncedSettingKeys are the `setting` rows that sync; every other key is node-local (node_id, node_name, model
// caches, ...). A received op for another key is ignored.
var SyncedSettingKeys = []string{"general_context", "attribution_email", "agent_defaults", "toy_defaults", PrimaryNodeKey}

// PrimaryNodeKey is the synced setting naming the node the app talks to first (GET /info primary_node_id).
const PrimaryNodeKey = "primary_node_id"

var syncTables = []syncTable{
	{Name: "project", PK: "id", Cols: []string{"name", "upstream_kind", "upstream_url", "default_branch", "context", "settings", "created_at", "git_credential_id"},
		Redact: map[string]string{"upstream_url": sqlStripURLSecrets("%s.upstream_url")}},
	{Name: "canvas_item", PK: "id", Cols: []string{"project_id", "type", "x", "y", "w", "h", "z", "data", "created_at", "updated_at"}, hasProject: true},
	{Name: "canvas_edge", PK: "id", Cols: []string{"project_id", "from_item", "to_item", "label"}, hasProject: true},
	{Name: "git_credential", PK: "id", Cols: []string{"kind", "label", "host", "username", "created_at"}},
	// the non-secret half of a vault secret; the value travels as a sealed envelope (kind vault_secret)
	{Name: "vault_secret", PK: "id", Cols: []string{"project_id", "name", "description", "expose", "mode", "kittens", "created_at", "updated_at"}, hasProject: true},
	{Name: "setting", PK: "key", Cols: []string{"value"}, Filter: "%s.key IN (" + quoteList(SyncedSettingKeys) + ")"},
	// the non-secret half of an account: replica agents point at it (the login stays in account_node, secrets never sync)
	{Name: "provider_account", PK: "id", Cols: []string{"provider", "protocol", "label", "credential_kind", "command", "created_at", "settings"}}, // env never syncs: it is free-form and may hold a secret (decision 6)

	// quota belongs to the provider account, so every node shows the newest sample; the per-account limit marker
	// (a setting) stays local
	{Name: "account_usage", PK: "account_id", PKCols: []string{"account_id", "window"}, Cols: []string{"used", "quota", "resets_at", "sampled_at"}, WholeRow: true},

	// the non-secret half of an MCP server; env and headers travel as sealed envelopes (stage 4b)
	{Name: "mcp_server", PK: "name", Cols: []string{"type", "command", "args", "url", "description", "updated_at"},
		Redact: map[string]string{"url": sqlStripURLSecrets("%s.url")}},

	// ---- owned, pointer mode (stage 3) ----
	{Name: "agent", PK: "id", Owned: true, OwnerCol: "node_id", NodeCols: []string{"node_id"}, hasProject: false,
		Cols:   []string{"name", "kind", "avatar_seed", "project_id", "parent_id", "node_id", "account_id", "status", "status_text", "epoch", "failover", "context", "settings", "created_at", "ended_at"},
		Redact: map[string]string{"settings": "json_remove(%s.settings,'$.scratch_dir')||''"}},
	{Name: "agent_project", PK: "agent_id", PKCols: []string{"agent_id", "project_id"}, Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id", Cols: []string{"pos"}},
	{Name: "worktree", PK: "id", Owned: true, OwnerCol: "node_id", NodeCols: []string{"node_id"},
		Cols:   []string{"project_id", "agent_id", "node_id", "path", "branch", "base_ref", "state", "created_at"},
		Redact: map[string]string{"path": "''"}},
	{Name: "project_replica", PK: "project_id", PKCols: []string{"project_id", "node_id"}, Owned: true, OwnerCol: "node_id", NodeCols: []string{"node_id"},
		Cols:   []string{"repo_path", "is_origin", "synced_at"},
		Redact: map[string]string{"repo_path": "''"}},
	{Name: "session", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id",
		Cols: []string{"agent_id", "provider_session_id", "started_at", "ended_at", "recap_pending", "context_tokens", "credits_nano", "context_window"}},
	{Name: "message", PK: "id", Owned: true, OwnerSQL: `SELECT a.node_id FROM session s JOIN agent a ON a.id=s.agent_id WHERE s.id=?`, OwnerArg: "session_id", HistCol: "created_at",
		Cols: []string{"session_id", "seq", "role", "content", "created_at", "from_agent_id"}},
	{Name: "turn_usage", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id", HistCol: "ts",
		Cols: []string{"agent_id", "session_id", "ts", "input", "output", "cache_read", "cache_write", "model", "credits"}},
	{Name: "cat_message", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "from_agent_id", HistCol: "created_at",
		Cols: []string{"from_agent_id", "to_agent_id", "kind", "text", "reply_to", "chat_message_id", "created_at"}},
	{Name: "cat_message_cc", PK: "message_id", PKCols: []string{"message_id", "agent_id"}, Owned: true,
		OwnerSQL: `SELECT a.node_id FROM cat_message m JOIN agent a ON a.id=m.from_agent_id WHERE m.id=?`, OwnerArg: "message_id"},
	{Name: "cat_pair", PK: "a_id", PKCols: []string{"a_id", "b_id"}, Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "a_id",
		Cols: []string{"count", "paused", "feed_id", "updated_at"}},
	{Name: "feed_item", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id",
		Cols: []string{"agent_id", "kind", "title", "body", "options", "diff_ref", "state", "answer", "created_at", "resolved_at"}},
	{Name: "feed_attachment", PK: "feed_item_id", PKCols: []string{"feed_item_id", "attachment_id"}, Owned: true,
		OwnerSQL: `SELECT a.node_id FROM feed_item f JOIN agent a ON a.id=f.agent_id WHERE f.id=?`, OwnerArg: "feed_item_id"},
	{Name: "boop", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id",
		Cols: []string{"name", "agent_id", "source", "config", "prompt", "enabled", "next_fire_at", "last_fired_at", "fire_count", "last_error", "created_at"}},
	// metadata only; the bytes are fetched by sha256 (/mesh/blob). The origin owns it.
	{Name: "attachment", PK: "id", Owned: true, Cols: []string{"mime", "sha256", "created_at", "size", "width", "height", "orig_width", "orig_height", "orig_size"},
		Defaults: map[string]any{"data": []byte{}, "blob_state": "remote"}},

	// ---- cat-owned state (docs/design/sync-node-local-state.md slice 1): the node that runs the cat owns it ----
	{Name: "work_queue", PK: "agent_id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id", Cols: []string{"paused", "hold"}},
	{Name: "assignment", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id",
		Cols: []string{"agent_id", "seq", "goal", "scope", "acceptance", "checks", "kind", "base_head", "state", "created_at", "closed_at", "ack_by", "ack_at", "ack_note",
			"reported_summary", "reported_at", "reported_head", "unverified_reports", "escalated_at", "constraints", "deliverables", "requirements", "submission_seq", "evidence"},
		BeforePut: displaceAssignment},
	{Name: "assignment_review", PK: "assignment_id", PKCols: []string{"assignment_id", "submission_seq", "requirement_id"}, Owned: true,
		OwnerSQL: `SELECT a.node_id FROM assignment s JOIN agent a ON a.id=s.agent_id WHERE s.id=?`, OwnerArg: "assignment_id",
		Cols: []string{"decision", "by", "note", "head", "at", "by_id"}},
	{Name: "work_item", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id", Sweep: true,
		Cols:      []string{"agent_id", "seq", "text", "intent", "state", "source_ref", "blocked_reason", "assignment_id", "receipt", "created_at", "started_at", "dispatched_at", "completed_at"},
		BeforePut: displaceActiveWork},
	// metadata only (task_output stays local). cwd is a path on the owner: sent as '' when it is the cat's worktree
	// root (what verification matches a check run against), else as '-'.
	{Name: "task", PK: "id", Owned: true, OwnerSQL: ownerOfAgent, OwnerArg: "agent_id", HistCol: "started_at", Sweep: true,
		Cols: []string{"agent_id", "worktree_id", "name", "command", "cwd", "state", "exit_code", "wake_on", "woke_at", "detached", "started_at", "ended_at",
			"assignment_id", "head_start", "head_end", "dirty_start", "dirty_end", "heavy", "queued_at", "node_id", "placement", "snapshot", "base_head", "snapshot_dirty", "reason", "retry_of"},
		Redact: map[string]string{"cwd": "CASE WHEN EXISTS(SELECT 1 FROM worktree w WHERE w.agent_id=%s.agent_id AND w.state='active' AND w.path=%s.cwd) THEN '' ELSE '-' END"}},
	// the status of an account's login on its node (spawn and handover checks, the Accounts page); the home, the
	// login itself and the secrets never leave the node
	{Name: "account_node", PK: "account_id", PKCols: []string{"account_id", "node_id"}, Owned: true, OwnerCol: "node_id", NodeCols: []string{"node_id"},
		Cols: []string{"home_path", "status"}, Redact: map[string]string{"home_path": "''"}},

	// ---- shared backlog (docs/design/sync-node-local-state.md slice 2) ----
	// content columns merge per column; the claim columns are node-local, materialised from backlog_claim
	{Name: "backlog_item", PK: "id", Cols: []string{"project_id", "text", "title", "intent", "assignee_agent_id", "priority", "labels", "rank", "created_by", "created_at"}, hasProject: true,
		AfterApply: claimAfterApply("backlog_item")},
	// a set of edges; a cycle two nodes close concurrently is broken when it is read (fillDeps)
	{Name: "backlog_dep", PK: "item_id", PKCols: []string{"item_id", "depends_on_id"}},
	// the claim log: append-only, each entry owned by the node that wrote it; checked on receipt (checkClaimEntry)
	{Name: "backlog_claim", PK: "id", Owned: true, OwnerCol: "node_id", AppendOnly: true,
		Cols:      []string{"item_id", "parent_id", "kind", "agent_id", "work_item_id", "node_id", "hlc", "at"},
		BeforePut: checkClaimEntry, AfterApply: claimAfterApply("backlog_claim")},
}

const ownerOfAgent = `SELECT node_id FROM agent WHERE id=?`

// syncExcluded lists the columns of synced tables that deliberately do not sync (none yet).
var syncExcluded = map[string][]string{"attachment": {"data", "blob_state"}, "message": {"delivery", "delivered_at"} /* node-local delivery state of the queue (0036) */, "provider_account": {"env"}, "mcp_server": {"env", "headers"},
	"task":          {"remote_seq"},                                                                  /* the owner's read cursor into a placed task's job output */
	"backlog_item":  {"status", "claimed_by", "work_item_id", "claimed_at", "done_at", "claim_head"}, /* materialised on each node from backlog_claim */
	"backlog_claim": {"lost"} /* node-local: whether this node handled its own lost claim */}

// syncNotSynced classifies every other table. Each reason starts with `local:` (stays on its node), `secret:`,
// `derived:` (rebuilt on each node) or `gone:` (dead table), so "not synced" is always a decision (checked by the
// drift test).
var syncNotSynced = map[string]string{
	"node":                  "local: holds pairing keys (receivers create stubs)",
	"node_key":              "local: pinned peer identities (4b)",
	"node_unpaired":         "local: node ids the user removed here (no background re-pin)",
	"account_secret":        "secret: travels only as an envelope sealed to each node (4b)",
	"git_credential_secret": "secret: travels only as an envelope sealed to each node (4b)",
	"vault_secret_value":    "secret: sealed per node, travels only as a vault_secret envelope (4b)",
	"secret_envelope":       "secret: ciphertext sealed to one peer (4b)",
	"secret_version":        "local: which sealed envelope versions this node has",
	"task_output":           "local: high-volume live buffer read by cursor on the task's node",
	"job":                   "local: worker side of a placed task (the origin mirrors it into task)",
	"job_output":            "local: worker side of a placed task (the origin mirrors it into task_output)",
	"issue_sync":            "local: the poller runs on the node that owns the project (shared in slice N1)",
	"issue_link":            "local: written by the poller (shared in slice N1)",
	"vault_access":          "local: the access log of the node the cat fetched on (owned in slice N4)",
	"deploy":                "local: a restart of this machine's app (owned in slice N3)",
	"deploy_request":        "local: belongs to deploy (owned in slice N3)",
	"backlog_claim_gone":    "local: this node's claims whose backlog item was deleted, until the claimer is told",
	"event":                 "local: per-node UI notification stream (decision 5)",
	"forward_request":       "local: idempotency keys and audit trail of writes other nodes forwarded here (mesh F2)",
	"sync_peer":             "local: sync bookkeeping",
	"sync_state":            "local: sync bookkeeping",
	"oplog":                 "local: sync bookkeeping",
	"oplog_horizon":         "local: sync bookkeeping",
	"crdt_clock":            "local: sync bookkeeping",
	"sync_cursor":           "local: sync bookkeeping",
	"sync_ack":              "local: sync bookkeeping",
	"sync_parked":           "local: sync bookkeeping",
	"sync_snapshot":         "local: sync bookkeeping",
	"sync_backfill":         "local: sync bookkeeping",
	"schema_migrations":     "local: which migration files this node's binary applied",
	"knowledge_entry":       "derived: index rebuilt from the memory repo",
	"wakeup":                "gone: replaced by boops",
}

func quoteList(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = "'" + s + "'"
	}
	return strings.Join(q, ",")
}

func findSyncTable(name string) *syncTable {
	for i := range syncTables {
		if syncTables[i].Name == name {
			return &syncTables[i]
		}
	}
	return nil
}

func (t *syncTable) has(col string) bool {
	for _, c := range t.Cols {
		if c == col {
			return true
		}
	}
	return false
}

func (t *syncTable) filter(alias string) string {
	if t.Filter == "" {
		return "1"
	}
	return strings.ReplaceAll(t.Filter, "%s", alias)
}

// allowsPK: the row may sync at all (the setting whitelist).
func (t *syncTable) allowsPK(pk string) bool {
	if t.Name != "setting" {
		return true
	}
	for _, k := range SyncedSettingKeys {
		if k == pk {
			return true
		}
	}
	return false
}

const nowMS = `CAST(unixepoch('subsec')*1000 AS INTEGER)`

// hlcBump advances the local hybrid logical clock and the op sequence (SET reads the old values).
const hlcBump = `UPDATE sync_state SET ms=MAX(ms,` + nowMS + `), ctr=CASE WHEN ` + nowMS + `>ms THEN 0 ELSE ctr+1 END, seq=seq+1;`

const opInsertHead = `INSERT INTO oplog(origin,seq,hlc,tbl,pk,op,ins,cols) SELECT s.origin,s.seq,printf('%013d-%04d-%s',s.ms,s.ctr,s.origin),`

// val is the SQL expression of a column as sent to a peer (redacted where the registry says so).
func (t *syncTable) val(alias, col string) string {
	if r, ok := t.Redact[col]; ok {
		return strings.ReplaceAll(r, "%s", alias)
	}
	return alias + "." + col
}

// sqlStripURLSecrets drops credentials from a URL column: "user:token@" in the authority and any "?query" or "#fragment".
func sqlStripURLSecrets(col string) string {
	rest := "substr(" + col + ",instr(" + col + ",'://')+3)"
	// userinfo = an '@' before the first '/' of what follows "://"
	noUser := "CASE WHEN instr(" + col + ",'://')>0 AND instr(" + rest + ",'@')>0 AND (instr(" + rest + ",'/')=0 OR instr(" + rest + ",'@')<instr(" + rest + ",'/')) THEN " +
		"substr(" + col + ",1,instr(" + col + ",'://')+2)||substr(" + rest + ",instr(" + rest + ",'@')+1) ELSE " + col + " END"
	return "(SELECT CASE WHEN instr(u,'?')>0 THEN substr(u,1,instr(u,'?')-1) ELSE u END FROM (SELECT " + noUser + " u))"
}

// stripURLSecrets is the Go twin of sqlStripURLSecrets, applied to URLs received from a peer.
func stripURLSecrets(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if at := strings.Index(rest, "@"); at >= 0 {
			if sl := strings.Index(rest, "/"); sl < 0 || at < sl {
				u = u[:i+3] + rest[at+1:]
			}
		}
	}
	if q := strings.Index(u, "?"); q >= 0 {
		u = u[:q]
	}
	return u
}

func (t *syncTable) rowJSON(alias string) string {
	var parts []string
	for _, c := range t.pkCols() {
		parts = append(parts, "'"+c+"',"+alias+"."+c)
	}
	for _, c := range t.Cols {
		parts = append(parts, "'"+c+"',"+t.val(alias, c))
	}
	return "json_object(" + strings.Join(parts, ",") + ")"
}

func (t *syncTable) triggers() []string {
	if t.Owned {
		return t.ownedTriggers()
	}
	changed := make([]string, len(t.Cols))
	selects := make([]string, len(t.Cols))
	for i, c := range t.Cols {
		changed[i] = "OLD." + c + " IS NOT NEW." + c
		selects[i] = "SELECT '" + c + "' k, " + t.val("NEW", c) + " v"
		if !t.WholeRow {
			selects[i] += " WHERE OLD." + c + " IS NOT NEW." + c
		}
	}
	guard := "(SELECT applying FROM sync_state)=0"
	n := t.Name
	out := []string{
		fmt.Sprintf(`CREATE TRIGGER sync_%s_i AFTER INSERT ON %s WHEN %s AND %s BEGIN %s %s'%s',%s,'put',1,%s FROM sync_state s; END`,
			n, n, guard, t.filter("NEW"), hlcBump, opInsertHead, n, t.pkExpr("NEW"), t.rowJSON("NEW")),
		fmt.Sprintf(`CREATE TRIGGER sync_%s_d AFTER DELETE ON %s WHEN %s AND %s BEGIN %s %s'%s',%s,'del',0,NULL FROM sync_state s; END`,
			n, n, guard, t.filter("OLD"), hlcBump, opInsertHead, n, t.pkExpr("OLD")),
	}
	if len(t.PKCols) == 0 { // single-column key: the statements every existing node already has
		return append(out, fmt.Sprintf(`CREATE TRIGGER sync_%s_u AFTER UPDATE ON %s WHEN %s AND %s AND (%s) BEGIN %s %s'%s',%s,'put',0,(SELECT json_group_object(k,v) FROM (%s)) FROM sync_state s; END`,
			n, n, guard, t.filter("NEW"), strings.Join(changed, " OR "), hlcBump, opInsertHead, n, t.pkExpr("NEW"), strings.Join(selects, " UNION ALL ")))
	}
	// Composite key: an update that changes a key column moves the row to another pk, so it is sent as a delete of
	// the old pk and an insert of the new one (two ops, one hlc bump each); other updates send the changed columns.
	var keyChanged []string
	for _, c := range t.PKCols {
		keyChanged = append(keyChanged, "OLD."+c+" IS NOT NEW."+c)
	}
	moved := "(" + strings.Join(keyChanged, " OR ") + ")"
	// (a composite table's Filter is expected to hold for both versions; none has one today)
	out = append(out, fmt.Sprintf(`CREATE TRIGGER sync_%s_k AFTER UPDATE ON %s WHEN %s AND %s AND %s AND %s BEGIN `+
		`%s %s'%s',%s,'del',0,NULL FROM sync_state s; %s %s'%s',%s,'put',1,%s FROM sync_state s; END`,
		n, n, guard, moved, t.filter("OLD"), t.filter("NEW"),
		hlcBump, opInsertHead, n, t.pkExpr("OLD"), hlcBump, opInsertHead, n, t.pkExpr("NEW"), t.rowJSON("NEW")))
	if len(t.Cols) > 0 {
		out = append(out, fmt.Sprintf(`CREATE TRIGGER sync_%s_u AFTER UPDATE ON %s WHEN %s AND %s AND NOT %s AND (%s) BEGIN %s %s'%s',%s,'put',0,(SELECT json_group_object(k,v) FROM (%s)) FROM sync_state s; END`,
			n, n, guard, t.filter("NEW"), moved, strings.Join(changed, " OR "), hlcBump, opInsertHead, n, t.pkExpr("NEW"), strings.Join(selects, " UNION ALL ")))
	}
	return out
}

// clockTriggers record the winning hlc of every column of a *local* op (remote ops are recorded by the applier).
// Owned (pointer-mode) rows have no clocks.
func clockTriggers() []string {
	var owned []string
	for _, t := range syncTables {
		if t.Owned {
			owned = append(owned, t.Name)
		}
	}
	return []string{
		`CREATE TRIGGER sync_clock_put AFTER INSERT ON oplog WHEN NEW.origin=(SELECT origin FROM sync_state) AND NEW.op='put' AND NEW.cols IS NOT NULL BEGIN
		INSERT INTO crdt_clock(tbl,pk,col,hlc) SELECT NEW.tbl,NEW.pk,key,NEW.hlc FROM json_each(NEW.cols) WHERE true
			ON CONFLICT(tbl,pk,col) DO UPDATE SET hlc=excluded.hlc;
		DELETE FROM crdt_clock WHERE NEW.ins=1 AND tbl=NEW.tbl AND pk=NEW.pk AND col='_deleted';
		INSERT INTO crdt_clock(tbl,pk,col,hlc) SELECT NEW.tbl,NEW.pk,'_born',NEW.hlc WHERE NEW.ins=1
			ON CONFLICT(tbl,pk,col) DO UPDATE SET hlc=excluded.hlc;
	END`,
		`CREATE TRIGGER sync_clock_del AFTER INSERT ON oplog WHEN NEW.origin=(SELECT origin FROM sync_state) AND NEW.op='del' AND NEW.tbl NOT IN (` + quoteList(owned) + `) BEGIN
		DELETE FROM crdt_clock WHERE tbl=NEW.tbl AND pk=NEW.pk;
		INSERT INTO crdt_clock(tbl,pk,col,hlc) VALUES(NEW.tbl,NEW.pk,'_deleted',NEW.hlc);
	END`,
	}
}

func registryHash() string {
	h := sha256.New()
	for _, t := range syncTables {
		fmt.Fprint(h, t.Name, t.PK, t.Cols, t.Filter, t.hasProject, t.Owned, t.PKCols, t.Redact)
		if t.AppendOnly {
			fmt.Fprint(h, "append-only")
		}
		if t.WholeRow {
			fmt.Fprint(h, "whole-row")
		}
	}
	fmt.Fprint(h, hlcBump, "v2")
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// SyncInstall sets this node's origin, (re)generates the capture triggers when the registry changed and, once,
// records every existing row of the synced tables as a put (so a node that predates sync takes part).
func (db *DB) SyncInstall(ctx context.Context, origin string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	fail := func(err error) error { conn.ExecContext(ctx, "ROLLBACK"); return err }
	var hash string
	var backfilled int
	if err := conn.QueryRowContext(ctx, `SELECT schema_hash,backfilled FROM sync_state WHERE id=1`).Scan(&hash, &backfilled); err != nil {
		return fail(err)
	}
	if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET origin=? WHERE id=1`, origin); err != nil {
		return fail(err)
	}
	// claim log entries written before this node knew its id (no origin, no self node row) become its own
	if _, err := conn.ExecContext(ctx, `UPDATE backlog_claim SET node_id=?1, hlc=hlc||?1 WHERE node_id=''`, origin); err != nil {
		return fail(err)
	}
	want := registryHash()
	if hash != want {
		rows, err := conn.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='trigger' AND name LIKE 'sync\_%' ESCAPE '\'`)
		if err != nil {
			return fail(err)
		}
		var old []string
		for rows.Next() {
			var n string
			rows.Scan(&n)
			old = append(old, n)
		}
		rows.Close()
		for _, n := range old {
			if _, err := conn.ExecContext(ctx, `DROP TRIGGER `+n); err != nil {
				return fail(err)
			}
		}
		for _, t := range syncTables {
			for _, q := range t.triggers() {
				if _, err := conn.ExecContext(ctx, q); err != nil {
					return fail(fmt.Errorf("%s: %w", q, err))
				}
			}
		}
		for _, q := range clockTriggers() {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return fail(err)
			}
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET schema_hash=? WHERE id=1`, want); err != nil {
			return fail(err)
		}
	}
	_ = backfilled
	for _, t := range syncTables {
		var done int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sync_backfill WHERE tbl=?`, t.Name).Scan(&done); err != nil {
			return fail(err)
		}
		if done > 0 {
			continue
		}
		rows, err := conn.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s r WHERE %s ORDER BY 1`, t.pkExpr("r"), t.Name, t.filter("r")))
		if err != nil {
			return fail(err)
		}
		var pks []string
		for rows.Next() {
			var pk string
			rows.Scan(&pk)
			pks = append(pks, pk)
		}
		rows.Close()
		colsExpr := t.rowJSON("r")
		if t.Owned {
			colsExpr = "NULL"
		}
		ins := opInsertHead + fmt.Sprintf(`'%s',%s,'put',1,%s FROM %s r, sync_state s WHERE %s=?`, t.Name, t.pkExpr("r"), colsExpr, t.Name, t.pkExpr("r"))
		for _, pk := range pks {
			if _, err := conn.ExecContext(ctx, strings.TrimSuffix(hlcBump, ";")); err != nil {
				return fail(err)
			}
			if t.Owned { // one op per owned row
				if _, err := conn.ExecContext(ctx, `DELETE FROM oplog WHERE origin=(SELECT origin FROM sync_state) AND tbl=? AND pk=? AND seq<(SELECT seq FROM sync_state)`, t.Name, pk); err != nil {
					return fail(err)
				}
			}
			if _, err := conn.ExecContext(ctx, ins, pk); err != nil {
				return fail(err)
			}
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO sync_backfill(tbl) VALUES(?)`, t.Name); err != nil {
			return fail(err)
		}
	}
	if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET backfilled=1 WHERE id=1`); err != nil {
		return fail(err)
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return err
}

// ---------- ops ----------

// Op is one change of a synced row. Cols holds the changed columns (put) as raw JSON values.
type Op struct {
	Origin string                     `json:"origin"`
	Seq    int64                      `json:"seq"`
	HLC    string                     `json:"hlc"`
	Table  string                     `json:"table"`
	PK     string                     `json:"pk"`
	Op     string                     `json:"op"`
	Ins    bool                       `json:"ins,omitempty"`
	Cols   map[string]json.RawMessage `json:"cols"`
}

// OriginRange is the part of an origin's oplog this node holds.
type OriginRange struct {
	Min int64 `json:"min_seq"`
	Max int64 `json:"max_seq"`
}

// SyncOrigin is this node's id as recorded in sync_state ("" before SyncInstall).
func (db *DB) SyncOrigin(ctx context.Context) (string, error) {
	var o string
	err := db.QueryRowContext(ctx, `SELECT origin FROM sync_state WHERE id=1`).Scan(&o)
	return o, err
}

// LocalSeq is the sequence of the newest op this node wrote.
func (db *DB) LocalSeq(ctx context.Context) (int64, error) {
	var s int64
	err := db.QueryRowContext(ctx, `SELECT seq FROM sync_state WHERE id=1`).Scan(&s)
	return s, err
}

// OpCursors lists, per origin, the oplog range this node can serve.
func (db *DB) OpCursors(ctx context.Context) (map[string]OriginRange, error) {
	out := map[string]OriginRange{}
	rows, err := db.QueryContext(ctx, `SELECT g.origin,COALESCE(h.seq,0)+1,g.m FROM (SELECT origin,MAX(seq) m FROM oplog GROUP BY origin) g LEFT JOIN oplog_horizon h ON h.origin=g.origin`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var o string
		var r OriginRange
		if err := rows.Scan(&o, &r.Min, &r.Max); err != nil {
			rows.Close()
			return nil, err
		}
		out[o] = r
	}
	rows.Close()
	var self string
	var seq int64
	if err := db.QueryRowContext(ctx, `SELECT origin,seq FROM sync_state WHERE id=1`).Scan(&self, &seq); err != nil {
		return nil, err
	}
	if self != "" && seq > 0 {
		r, ok := out[self]
		if !ok {
			var h int64
			db.QueryRowContext(ctx, `SELECT seq FROM oplog_horizon WHERE origin=?`, self).Scan(&h)
			r = OriginRange{Min: h + 1}
		}
		r.Max = seq
		out[self] = r
	}
	return out, nil
}

// OpsAfter returns ops of an origin with seq > after, ascending, at most limit ops or maxBytes of JSON.
func (db *DB) OpsAfter(ctx context.Context, origin string, after int64, limit, maxBytes int) (ops []Op, more bool, err error) {
	rows, err := db.QueryContext(ctx, `SELECT origin,seq,hlc,tbl,pk,op,ins,cols FROM oplog WHERE origin=? AND seq>? ORDER BY seq LIMIT ?`, origin, after, limit+1)
	if err != nil {
		return nil, false, err
	}
	var raw []Op
	for rows.Next() {
		var o Op
		var ins int
		var cols sql.NullString
		if err := rows.Scan(&o.Origin, &o.Seq, &o.HLC, &o.Table, &o.PK, &o.Op, &ins, &cols); err != nil {
			rows.Close()
			return nil, false, err
		}
		o.Ins = ins == 1
		if cols.Valid {
			if err := json.Unmarshal([]byte(cols.String), &o.Cols); err != nil {
				rows.Close()
				return nil, false, err
			}
		}
		raw = append(raw, o)
	}
	rows.Close() // the pool has one connection: inline the rows of pointer-mode ops after this cursor is closed
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	size := 0
	for _, o := range raw {
		db.inlineOwned(ctx, &o)
		b, _ := json.Marshal(o)
		if len(ops) >= limit || (len(ops) > 0 && size+len(b) > maxBytes) {
			return ops, true, nil
		}
		size += len(b)
		ops = append(ops, o)
	}
	return ops, false, nil
}

// SyncCursor is the last op of an origin applied here.
func (db *DB) SyncCursor(ctx context.Context, origin string) (int64, error) {
	var s int64
	err := db.QueryRowContext(ctx, `SELECT last_seq FROM sync_cursor WHERE origin=?`, origin).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return s, err
}

// RecordAck remembers that a peer has every op of an origin up to seq (the compaction horizon).
func (db *DB) RecordAck(ctx context.Context, peer, origin string, seq int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sync_ack(peer_id,origin,seq,at) VALUES(?,?,?,?)
		ON CONFLICT(peer_id,origin) DO UPDATE SET seq=MAX(seq,excluded.seq), at=excluded.at`, peer, origin, seq, Now())
	return err
}

// Change is what applying an op did, for the UI events.
type Change struct {
	Table, PK, ProjectID string
	Kind                 string // ins | upd | del
	// AgentID: the cat an agent-owned row belongs to (work items, assignments, tasks, ...), read before a delete.
	AgentID string
}

// ErrClockSkew: a remote op is further ahead of this node's clock than MaxSkewMS.
type ErrClockSkew struct {
	Origin  string
	AheadMS int64
}

func (e *ErrClockSkew) Error() string {
	return fmt.Sprintf("op from %s is %d min ahead of this node's clock", e.Origin, e.AheadMS/60000)
}

// MaxSkewMS: remote ops with an hlc further ahead than this are quarantined (not applied, cursor not advanced).
const MaxSkewMS = 10 * 60 * 1000

func hlcParts(h string) (ms, ctr int64, ok bool) {
	if len(h) < 19 || h[13] != '-' || h[18] != '-' {
		return 0, 0, false
	}
	var err error
	if ms, err = strconv.ParseInt(h[:13], 10, 64); err != nil {
		return 0, 0, false
	}
	if ctr, err = strconv.ParseInt(h[14:18], 10, 64); err != nil {
		return 0, 0, false
	}
	return ms, ctr, true
}

// ApplyOps applies the ops of one origin (ascending, seq > cursor are applied, older ones are skipped), advances
// the cursor and returns what changed. The whole batch is one transaction; when it fails (a missing parent row, a
// unique clash) the ops are retried one by one and the failing ones parked. A skewed op stops the batch: the
// ops before it are applied and an *ErrClockSkew is returned.
func (db *DB) ApplyOps(ctx context.Context, origin string, ops []Op, nowMS int64) (applied, parked int, changes []Change, err error) {
	self, err := db.SyncOrigin(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	if origin == self || origin == "" {
		return 0, 0, nil, errors.New("not a remote origin")
	}
	cur, err := db.SyncCursor(ctx, origin)
	if err != nil {
		return 0, 0, nil, err
	}
	var todo []Op
	var skew error
	for _, o := range ops {
		if o.Origin != origin || o.Seq <= 0 {
			return 0, 0, nil, errors.New("op of another origin in the batch")
		}
		if o.Seq <= cur {
			continue
		}
		ms, _, ok := hlcParts(o.HLC)
		if !ok {
			return 0, 0, nil, fmt.Errorf("bad hlc %q", o.HLC)
		}
		if ms > nowMS+MaxSkewMS {
			skew = &ErrClockSkew{Origin: origin, AheadMS: ms - nowMS}
			break
		}
		todo = append(todo, o)
	}
	if len(todo) > 0 {
		sortForApply(todo)
		ch, e := db.applyBatch(ctx, todo, true)
		if e == nil {
			applied, changes = len(todo), ch
		} else {
			for _, o := range todo {
				ch, e := db.applyBatch(ctx, []Op{o}, true)
				if e != nil {
					if pe := db.park(ctx, o, e); pe != nil {
						return applied, parked, changes, pe
					}
					parked++
					continue
				}
				applied++
				changes = append(changes, ch...)
			}
		}
	}
	return applied, parked, changes, skew
}

func (db *DB) park(ctx context.Context, o Op, cause error) error {
	b, _ := json.Marshal(o)
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// relay still serves the op; the cursor moves past it
	if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO oplog(origin,seq,hlc,tbl,pk,op,ins,cols) VALUES(?,?,?,?,?,?,?,?)`,
		o.Origin, o.Seq, o.HLC, o.Table, o.PK, o.Op, boolInt(o.Ins), colsJSON(o.Cols)); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `INSERT OR REPLACE INTO sync_parked(origin,seq,tbl,pk,op,error,at) VALUES(?,?,?,?,?,?,?)`,
		o.Origin, o.Seq, o.Table, o.PK, string(b), cause.Error(), Now()); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO sync_cursor(origin,last_seq,updated_at) VALUES(?,?,?)
		ON CONFLICT(origin) DO UPDATE SET last_seq=MAX(last_seq,excluded.last_seq),updated_at=excluded.updated_at`, o.Origin, o.Seq, Now())
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func colsJSON(c map[string]json.RawMessage) any {
	if c == nil {
		return nil
	}
	b, _ := json.Marshal(c)
	return string(b)
}

// ParkedOp is a row of sync_parked.
type ParkedOp struct {
	Origin string `json:"origin"`
	Seq    int64  `json:"seq"`
	Table  string `json:"table"`
	PK     string `json:"pk"`
	Error  string `json:"error"`
	At     int64  `json:"at"`
	// Rejected: the origin does not own the row (a forged or misrouted op); kept for the record, never retried.
	Rejected bool `json:"rejected"`
}

// ListParked returns the parked ops, oldest first.
func (db *DB) ListParked(ctx context.Context) ([]ParkedOp, error) {
	rows, err := db.QueryContext(ctx, `SELECT origin,seq,tbl,pk,error,at,rejected FROM sync_parked ORDER BY at,origin,seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ParkedOp{}
	for rows.Next() {
		var p ParkedOp
		if err := rows.Scan(&p.Origin, &p.Seq, &p.Table, &p.PK, &p.Error, &p.At, &p.Rejected); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RetryParked tries the parked ops again (their parent rows may have arrived since).
func (db *DB) RetryParked(ctx context.Context) (applied int, changes []Change, err error) {
	rows, err := db.QueryContext(ctx, `SELECT op FROM sync_parked WHERE rejected=0 ORDER BY at,origin,seq`)
	if err != nil {
		return 0, nil, err
	}
	var ops []Op
	for rows.Next() {
		var s string
		var o Op
		if rows.Scan(&s) == nil && json.Unmarshal([]byte(s), &o) == nil {
			ops = append(ops, o)
		}
	}
	rows.Close()
	for _, o := range ops {
		ch, e := db.applyBatch(ctx, []Op{o}, false)
		if e != nil {
			db.ExecContext(ctx, `UPDATE sync_parked SET error=? WHERE origin=? AND seq=?`, e.Error(), o.Origin, o.Seq)
			continue
		}
		// an op the retry rejected (its owner is known now and is not the origin) stays parked, as rejected
		if res, err := db.ExecContext(ctx, `DELETE FROM sync_parked WHERE origin=? AND seq=? AND rejected=0`, o.Origin, o.Seq); err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
		}
		applied++
		changes = append(changes, ch...)
	}
	return applied, changes, nil
}

// applyBatch applies ops in one transaction (foreign keys checked at commit) and moves the cursor.
func (db *DB) applyBatch(ctx context.Context, ops []Op, moveCursor bool) ([]Change, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, err
	}
	var changes []Change
	err = func() error {
		for _, q := range []string{`PRAGMA defer_foreign_keys=ON`, `UPDATE sync_state SET applying=1`} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		if err := ensureNode(ctx, conn, ops[0].Origin); err != nil { // the node rows that owned rows point at
			return err
		}
		for _, o := range ops {
			ch, err := applyOp(ctx, conn, o)
			if err != nil {
				return fmt.Errorf("%s %s: %w", o.Table, o.PK, err)
			}
			if ch != nil {
				changes = append(changes, *ch)
			}
		}
		if err := runAfterApply(ctx, conn, changes); err != nil {
			return err
		}
		if moveCursor {
			last := ops[0]
			for _, o := range ops {
				if o.Seq > last.Seq {
					last = o
				}
			}
			if _, err := conn.ExecContext(ctx, `INSERT INTO sync_cursor(origin,last_seq,updated_at) VALUES(?,?,?)
				ON CONFLICT(origin) DO UPDATE SET last_seq=MAX(last_seq,excluded.last_seq),updated_at=excluded.updated_at`, last.Origin, last.Seq, Now()); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET applying=0`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, "COMMIT")
		return err
	}()
	if err != nil {
		conn.ExecContext(context.Background(), "ROLLBACK") // a failed COMMIT (deferred FK) leaves the transaction open
		return nil, err
	}
	return changes, nil
}

func clockOf(ctx context.Context, c *sql.Conn, tbl, pk, col string) (string, error) {
	var h string
	err := c.QueryRowContext(ctx, `SELECT hlc FROM crdt_clock WHERE tbl=? AND pk=? AND col=?`, tbl, pk, col).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return h, err
}

func setClock(ctx context.Context, c *sql.Conn, tbl, pk, col, hlc string) error {
	_, err := c.ExecContext(ctx, `INSERT INTO crdt_clock(tbl,pk,col,hlc) VALUES(?,?,?,?) ON CONFLICT(tbl,pk,col) DO UPDATE SET hlc=excluded.hlc`, tbl, pk, col, hlc)
	return err
}

// goValue turns a JSON column value into a bindable Go value.
func goValue(raw json.RawMessage) (any, error) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return s, nil // a JSON-typed column that arrived as an object: store its text
	}
	switch {
	case s == "null" || s == "":
		return nil, nil
	case s[0] == '"':
		var v string
		err := json.Unmarshal(raw, &v)
		return v, err
	case s == "true" || s == "false":
		return boolInt(s == "true"), nil
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err
}

func applyOp(ctx context.Context, c *sql.Conn, o Op) (*Change, error) {
	// the clock first: a node that has seen a remote hlc never issues a smaller one
	if ms, ctr, ok := hlcParts(o.HLC); ok {
		if _, err := c.ExecContext(ctx, `UPDATE sync_state SET ctr=CASE WHEN ?1>ms THEN ?2 WHEN ?1=ms THEN MAX(ctr,?2) ELSE ctr END, ms=MAX(ms,?1)`, ms, ctr); err != nil {
			return nil, err
		}
	}
	stored := colsJSON(o.Cols)
	if st := findSyncTable(o.Table); st != nil && st.Owned {
		stored = nil // pointer mode: whoever relays the op inlines its own copy of the row
	}
	if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO oplog(origin,seq,hlc,tbl,pk,op,ins,cols) VALUES(?,?,?,?,?,?,?,?)`,
		o.Origin, o.Seq, o.HLC, o.Table, o.PK, o.Op, boolInt(o.Ins), stored); err != nil {
		return nil, err
	}
	t := findSyncTable(o.Table)
	if t == nil || !t.allowsPK(o.PK) || o.PK == "" {
		return nil, nil // a table this node does not sync (a newer peer): kept for relay only
	}
	if t.Owned {
		return applyOwned(ctx, c, t, o)
	}
	switch o.Op {
	case "put":
		return applyPut(ctx, c, t, o)
	case "del":
		return applyDel(ctx, c, t, o)
	}
	return nil, nil
}

func projectOf(ctx context.Context, c *sql.Conn, t *syncTable, pk string) string {
	if !t.hasProject {
		return ""
	}
	var p string
	c.QueryRowContext(ctx, fmt.Sprintf(`SELECT project_id FROM %s WHERE %s=?`, t.Name, t.pkExpr("")), pk).Scan(&p)
	return p
}

func applyPut(ctx context.Context, c *sql.Conn, t *syncTable, o Op) (*Change, error) {
	tomb, err := clockOf(ctx, c, t.Name, o.PK, "_deleted")
	if err != nil {
		return nil, err
	}
	if tomb != "" {
		// delete wins over every concurrent edit; only a newer re-insert resurrects the row
		if !o.Ins || o.HLC <= tomb {
			return nil, nil
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM crdt_clock WHERE tbl=? AND pk=? AND col='_deleted'`, t.Name, o.PK); err != nil {
			return nil, err
		}
	}
	cols := make([]string, 0, len(o.Cols))
	for col := range o.Cols {
		if t.has(col) {
			cols = append(cols, col)
		}
	}
	sort.Strings(cols)
	var win []string
	var vals []any
	for _, col := range cols {
		clk, err := clockOf(ctx, c, t.Name, o.PK, col)
		if err != nil {
			return nil, err
		}
		if clk != "" && o.HLC <= clk {
			continue
		}
		v, err := goValue(o.Cols[col])
		if err != nil {
			return nil, err
		}
		if sv, ok := v.(string); ok && t.Name == "project" && col == "upstream_url" {
			v = stripURLSecrets(sv) // never store credentials a peer sent
		}
		win, vals = append(win, col), append(vals, v)
	}
	var one int
	exists := c.QueryRowContext(ctx, fmt.Sprintf(`SELECT 1 FROM %s WHERE %s=?`, t.Name, t.pkExpr("")), o.PK).Scan(&one) == nil
	kind := "upd"
	switch {
	case !exists && !o.Ins:
		return nil, nil // an edit of a row this node does not have
	case !exists:
		keyCols, keyVals, err := t.insertKey(o)
		if err != nil {
			return nil, err
		}
		q := fmt.Sprintf(`INSERT INTO %s(%s) VALUES(%s)`, t.Name, strings.Join(append(keyCols, win...), ","), strings.TrimSuffix(strings.Repeat("?,", len(keyCols)+len(win)), ","))
		if _, err := c.ExecContext(ctx, q, append(keyVals, vals...)...); err != nil {
			return nil, err
		}
		kind = "ins"
	case len(win) > 0:
		set := make([]string, len(win))
		for i, col := range win {
			set[i] = col + "=?"
		}
		if _, err := c.ExecContext(ctx, fmt.Sprintf(`UPDATE %s SET %s WHERE %s=?`, t.Name, strings.Join(set, ","), t.pkExpr("")), append(vals, o.PK)...); err != nil {
			return nil, err
		}
	}
	for _, col := range win {
		if err := setClock(ctx, c, t.Name, o.PK, col, o.HLC); err != nil {
			return nil, err
		}
	}
	if o.Ins {
		if born, _ := clockOf(ctx, c, t.Name, o.PK, "_born"); born == "" || o.HLC > born {
			if err := setClock(ctx, c, t.Name, o.PK, "_born", o.HLC); err != nil {
				return nil, err
			}
		}
	}
	if kind == "upd" && len(win) == 0 {
		return nil, nil
	}
	return &Change{Table: t.Name, PK: o.PK, Kind: kind, ProjectID: projectOf(ctx, c, t, o.PK)}, nil
}

// insertKey is the key columns and values of an LWW insert. A single-column key is the op's pk; a composite key
// comes from the op's columns (the insert carries the whole row) and must join back to exactly the op's pk, so a
// key value containing the '/' separator, or an op whose pk disagrees with its row, is refused instead of stored.
func (t *syncTable) insertKey(o Op) ([]string, []any, error) {
	if len(t.PKCols) == 0 {
		return []string{t.PK}, []any{o.PK}, nil
	}
	vals := make([]any, len(t.PKCols))
	parts := make([]string, len(t.PKCols))
	for i, c := range t.PKCols {
		raw, ok := o.Cols[c]
		if !ok {
			return nil, nil, fmt.Errorf("op has no %s", c)
		}
		v, err := goValue(raw)
		if err != nil {
			return nil, nil, err
		}
		if v == nil {
			return nil, nil, fmt.Errorf("op has a null %s", c)
		}
		vals[i], parts[i] = v, fmt.Sprint(v)
	}
	if strings.Join(parts, "/") != o.PK {
		return nil, nil, fmt.Errorf("key columns do not match pk %q", o.PK)
	}
	for _, p := range parts {
		if strings.Contains(p, "/") {
			return nil, nil, fmt.Errorf("key value %q contains the pk separator", p)
		}
	}
	return append([]string{}, t.PKCols...), vals, nil
}

func applyDel(ctx context.Context, c *sql.Conn, t *syncTable, o Op) (*Change, error) {
	born, err := clockOf(ctx, c, t.Name, o.PK, "_born")
	if err != nil {
		return nil, err
	}
	if born != "" && o.HLC <= born {
		return nil, nil // the row was re-inserted after this delete
	}
	tomb, err := clockOf(ctx, c, t.Name, o.PK, "_deleted")
	if err != nil {
		return nil, err
	}
	proj := projectOf(ctx, c, t, o.PK)
	res, err := c.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s=?`, t.Name, t.pkExpr("")), o.PK)
	if err != nil {
		return nil, err
	}
	if _, err := c.ExecContext(ctx, `DELETE FROM crdt_clock WHERE tbl=? AND pk=?`, t.Name, o.PK); err != nil {
		return nil, err
	}
	if tomb < o.HLC {
		tomb = o.HLC
	}
	if err := setClock(ctx, c, t.Name, o.PK, "_deleted", tomb); err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, nil
	}
	return &Change{Table: t.Name, PK: o.PK, Kind: "del", ProjectID: proj}, nil
}

// runAfterApply calls each table's AfterApply hook once with the pks the page changed, in registry order.
func runAfterApply(ctx context.Context, c *sql.Conn, changes []Change) error {
	if len(changes) == 0 {
		return nil
	}
	byTable := map[string][]string{}
	seen := map[string]bool{}
	for _, ch := range changes {
		k := ch.Table + "\x00" + ch.PK
		if seen[k] {
			continue
		}
		seen[k] = true
		byTable[ch.Table] = append(byTable[ch.Table], ch.PK)
	}
	for i := range syncTables {
		t := &syncTables[i]
		if pks := byTable[t.Name]; t.AfterApply != nil && len(pks) > 0 {
			if err := t.AfterApply(ctx, c, pks); err != nil {
				return fmt.Errorf("%s after apply: %w", t.Name, err)
			}
		}
	}
	return nil
}

// SyncCompact drops oplog rows nobody needs any more (docs/data-model.md "oplog and clocks"). It does nothing for
// own ops while no active peer is paired.
func (db *DB) SyncCompact(ctx context.Context, nowMS int64) (int64, error) {
	self, err := db.SyncOrigin(ctx)
	if err != nil || self == "" {
		return 0, err
	}
	const day = 24 * 3600 * 1000
	var total int64
	exec := func(q string, args ...any) error {
		r, err := db.ExecContext(ctx, q, args...)
		if err == nil {
			n, _ := r.RowsAffected()
			total += n
		}
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT id FROM node WHERE is_self=0 AND MAX(COALESCE(last_seen_at,0),created_at)>?`, nowMS-30*day)
	if err != nil {
		return 0, err
	}
	var peers []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		peers = append(peers, id)
	}
	rows.Close()
	if len(peers) > 0 {
		horizon := int64(-1)
		for _, p := range peers {
			var s int64
			db.QueryRowContext(ctx, `SELECT seq FROM sync_ack WHERE peer_id=? AND origin=?`, p, self).Scan(&s)
			if horizon < 0 || s < horizon {
				horizon = s
			}
		}
		hl := fmt.Sprintf("%013d", nowMS-7*day)
		dropped := total
		if err := exec(`INSERT INTO oplog_horizon(origin,seq) SELECT origin,MAX(seq) FROM oplog WHERE origin=? AND seq<=? AND hlc<? GROUP BY origin
			ON CONFLICT(origin) DO UPDATE SET seq=MAX(seq,excluded.seq)`, self, horizon, hl); err != nil {
			return total, err
		}
		total = dropped // (the horizon row is bookkeeping, not a dropped op)
		if err := exec(`DELETE FROM oplog WHERE origin=? AND seq<=? AND hlc<?`, self, horizon, hl); err != nil {
			return total, err
		}
	}
	old := fmt.Sprintf("%013d", nowMS-30*day)
	dropped := total
	if err := exec(`INSERT INTO oplog_horizon(origin,seq) SELECT origin,MAX(seq) FROM oplog WHERE origin<>? AND hlc<? GROUP BY origin
		ON CONFLICT(origin) DO UPDATE SET seq=MAX(seq,excluded.seq)`, self, old); err != nil {
		return total, err
	}
	total = dropped
	if err := exec(`DELETE FROM oplog WHERE origin<>? AND hlc<?`, self, old); err != nil {
		return total, err
	}
	err = exec(`DELETE FROM sync_parked WHERE at<?`, nowMS-30*day)
	return total, err
}
