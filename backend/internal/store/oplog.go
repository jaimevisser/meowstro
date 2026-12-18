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
}

// SyncedSettingKeys are the `setting` rows that sync; every other key is node-local (node_id, node_name, model
// caches, ...). A received op for another key is ignored.
var SyncedSettingKeys = []string{"general_context", "attribution_email", "agent_defaults", "toy_defaults"}

var syncTables = []syncTable{
	{Name: "project", PK: "id", Cols: []string{"name", "upstream_kind", "upstream_url", "default_branch", "context", "settings", "created_at", "git_credential_id"}},
	{Name: "canvas_item", PK: "id", Cols: []string{"project_id", "type", "x", "y", "w", "h", "z", "data", "created_at", "updated_at"}, hasProject: true},
	{Name: "canvas_edge", PK: "id", Cols: []string{"project_id", "from_item", "to_item", "label"}, hasProject: true},
	{Name: "git_credential", PK: "id", Cols: []string{"kind", "label", "host", "username", "created_at"}},
	{Name: "setting", PK: "key", Cols: []string{"value"}, Filter: "%s.key IN (" + quoteList(SyncedSettingKeys) + ")"},
}

// syncExcluded lists the columns of synced tables that deliberately do not sync (none yet).
var syncExcluded = map[string][]string{}

// syncNotSynced classifies every other table, with the reason (checked by the drift test).
var syncNotSynced = map[string]string{
	"node": "local: holds pairing keys", "provider_account": "stage 3/4", "account_node": "stage 4", "account_secret": "secret, stage 4b",
	"account_usage": "stage 3", "project_replica": "stage 3", "agent": "stage 3 (FK to node/provider_account)", "agent_project": "stage 3",
	"worktree": "stage 3", "session": "stage 3", "message": "stage 3", "attachment": "stage 3", "feed_item": "stage 3", "feed_attachment": "stage 3",
	"task": "node-local", "task_output": "node-local", "event": "node-local (decision 5)", "wakeup": "gone (boops)", "boop": "stage 3",
	"cat_message": "stage 3", "cat_message_cc": "stage 3", "cat_pair": "stage 3", "mcp_server": "secret env, stage 4b",
	"git_credential_secret": "secret, stage 4b", "knowledge_entry": "rebuilt locally from the memory repo", "turn_usage": "stage 3",
	"sync_peer": "local", "sync_state": "local", "oplog": "local", "crdt_clock": "local", "sync_cursor": "local", "sync_ack": "local", "sync_parked": "local",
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

func (t *syncTable) rowJSON(alias string) string {
	parts := []string{"'" + t.PK + "'," + alias + "." + t.PK}
	for _, c := range t.Cols {
		parts = append(parts, "'"+c+"',"+alias+"."+c)
	}
	return "json_object(" + strings.Join(parts, ",") + ")"
}

func (t *syncTable) triggers() []string {
	changed := make([]string, len(t.Cols))
	selects := make([]string, len(t.Cols))
	for i, c := range t.Cols {
		changed[i] = "OLD." + c + " IS NOT NEW." + c
		selects[i] = "SELECT '" + c + "' k, NEW." + c + " v WHERE OLD." + c + " IS NOT NEW." + c
	}
	guard := "(SELECT applying FROM sync_state)=0"
	n := t.Name
	return []string{
		fmt.Sprintf(`CREATE TRIGGER sync_%s_i AFTER INSERT ON %s WHEN %s AND %s BEGIN %s %s'%s',NEW.%s,'put',1,%s FROM sync_state s; END`,
			n, n, guard, t.filter("NEW"), hlcBump, opInsertHead, n, t.PK, t.rowJSON("NEW")),
		fmt.Sprintf(`CREATE TRIGGER sync_%s_u AFTER UPDATE ON %s WHEN %s AND %s AND (%s) BEGIN %s %s'%s',NEW.%s,'put',0,(SELECT json_group_object(k,v) FROM (%s)) FROM sync_state s; END`,
			n, n, guard, t.filter("NEW"), strings.Join(changed, " OR "), hlcBump, opInsertHead, n, t.PK, strings.Join(selects, " UNION ALL ")),
		fmt.Sprintf(`CREATE TRIGGER sync_%s_d AFTER DELETE ON %s WHEN %s AND %s BEGIN %s %s'%s',OLD.%s,'del',0,NULL FROM sync_state s; END`,
			n, n, guard, t.filter("OLD"), hlcBump, opInsertHead, n, t.PK),
	}
}

// clockTriggers record the winning hlc of every column of a *local* op (remote ops are recorded by the applier).
var clockTriggers = []string{
	`CREATE TRIGGER sync_clock_put AFTER INSERT ON oplog WHEN NEW.origin=(SELECT origin FROM sync_state) AND NEW.op='put' BEGIN
		INSERT INTO crdt_clock(tbl,pk,col,hlc) SELECT NEW.tbl,NEW.pk,key,NEW.hlc FROM json_each(NEW.cols) WHERE true
			ON CONFLICT(tbl,pk,col) DO UPDATE SET hlc=excluded.hlc;
		DELETE FROM crdt_clock WHERE NEW.ins=1 AND tbl=NEW.tbl AND pk=NEW.pk AND col='_deleted';
		INSERT INTO crdt_clock(tbl,pk,col,hlc) SELECT NEW.tbl,NEW.pk,'_born',NEW.hlc WHERE NEW.ins=1
			ON CONFLICT(tbl,pk,col) DO UPDATE SET hlc=excluded.hlc;
	END`,
	`CREATE TRIGGER sync_clock_del AFTER INSERT ON oplog WHEN NEW.origin=(SELECT origin FROM sync_state) AND NEW.op='del' BEGIN
		DELETE FROM crdt_clock WHERE tbl=NEW.tbl AND pk=NEW.pk;
		INSERT INTO crdt_clock(tbl,pk,col,hlc) VALUES(NEW.tbl,NEW.pk,'_deleted',NEW.hlc);
	END`,
}

func registryHash() string {
	h := sha256.New()
	for _, t := range syncTables {
		fmt.Fprint(h, t.Name, t.PK, t.Cols, t.Filter, t.hasProject)
	}
	fmt.Fprint(h, hlcBump, "v1")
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
		for _, q := range clockTriggers {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return fail(err)
			}
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET schema_hash=? WHERE id=1`, want); err != nil {
			return fail(err)
		}
	}
	if backfilled == 0 {
		for _, t := range syncTables {
			rows, err := conn.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s r WHERE %s ORDER BY %s`, t.PK, t.Name, t.filter("r"), t.PK))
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
			for _, pk := range pks {
				q := hlcBump + opInsertHead + fmt.Sprintf(`'%s',r.%s,'put',1,%s FROM %s r, sync_state s WHERE r.%s=?`, t.Name, t.PK, t.rowJSON("r"), t.Name, t.PK)
				for _, stmt := range strings.SplitN(q, ";", 2) {
					args := []any{}
					if strings.HasPrefix(stmt, "INSERT") {
						args = append(args, pk)
					}
					if _, err := conn.ExecContext(ctx, stmt, args...); err != nil {
						return fail(err)
					}
				}
			}
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET backfilled=1 WHERE id=1`); err != nil {
			return fail(err)
		}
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
	rows, err := db.QueryContext(ctx, `SELECT origin,MIN(seq),MAX(seq) FROM oplog GROUP BY origin`)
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
			r = OriginRange{Min: seq + 1}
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
	defer rows.Close()
	size := 0
	for rows.Next() {
		var o Op
		var ins int
		var cols sql.NullString
		if err := rows.Scan(&o.Origin, &o.Seq, &o.HLC, &o.Table, &o.PK, &o.Op, &ins, &cols); err != nil {
			return nil, false, err
		}
		o.Ins = ins == 1
		if cols.Valid {
			if err := json.Unmarshal([]byte(cols.String), &o.Cols); err != nil {
				return nil, false, err
			}
		}
		b, _ := json.Marshal(o)
		if len(ops) >= limit || (len(ops) > 0 && size+len(b) > maxBytes) {
			return ops, true, nil
		}
		size += len(b)
		ops = append(ops, o)
	}
	return ops, false, rows.Err()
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
}

// ListParked returns the parked ops, oldest first.
func (db *DB) ListParked(ctx context.Context) ([]ParkedOp, error) {
	rows, err := db.QueryContext(ctx, `SELECT origin,seq,tbl,pk,error,at FROM sync_parked ORDER BY at,origin,seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ParkedOp{}
	for rows.Next() {
		var p ParkedOp
		if err := rows.Scan(&p.Origin, &p.Seq, &p.Table, &p.PK, &p.Error, &p.At); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RetryParked tries the parked ops again (their parent rows may have arrived since).
func (db *DB) RetryParked(ctx context.Context) (applied int, changes []Change, err error) {
	rows, err := db.QueryContext(ctx, `SELECT op FROM sync_parked ORDER BY at,origin,seq`)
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
		db.ExecContext(ctx, `DELETE FROM sync_parked WHERE origin=? AND seq=?`, o.Origin, o.Seq)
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
		for _, o := range ops {
			ch, err := applyOp(ctx, conn, o)
			if err != nil {
				return fmt.Errorf("%s %s: %w", o.Table, o.PK, err)
			}
			if ch != nil {
				changes = append(changes, *ch)
			}
		}
		if moveCursor {
			last := ops[len(ops)-1]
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
	if _, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO oplog(origin,seq,hlc,tbl,pk,op,ins,cols) VALUES(?,?,?,?,?,?,?,?)`,
		o.Origin, o.Seq, o.HLC, o.Table, o.PK, o.Op, boolInt(o.Ins), colsJSON(o.Cols)); err != nil {
		return nil, err
	}
	t := findSyncTable(o.Table)
	if t == nil || !t.allowsPK(o.PK) || o.PK == "" {
		return nil, nil // a table this node does not sync (a newer peer): kept for relay only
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
	c.QueryRowContext(ctx, fmt.Sprintf(`SELECT project_id FROM %s WHERE %s=?`, t.Name, t.PK), pk).Scan(&p)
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
		win, vals = append(win, col), append(vals, v)
	}
	var one int
	exists := c.QueryRowContext(ctx, fmt.Sprintf(`SELECT 1 FROM %s WHERE %s=?`, t.Name, t.PK), o.PK).Scan(&one) == nil
	kind := "upd"
	switch {
	case !exists && !o.Ins:
		return nil, nil // an edit of a row this node does not have
	case !exists:
		q := fmt.Sprintf(`INSERT INTO %s(%s) VALUES(?%s)`, t.Name, strings.Join(append([]string{t.PK}, win...), ","), strings.Repeat(",?", len(win)))
		if _, err := c.ExecContext(ctx, q, append([]any{o.PK}, vals...)...); err != nil {
			return nil, err
		}
		kind = "ins"
	case len(win) > 0:
		set := make([]string, len(win))
		for i, col := range win {
			set[i] = col + "=?"
		}
		if _, err := c.ExecContext(ctx, fmt.Sprintf(`UPDATE %s SET %s WHERE %s=?`, t.Name, strings.Join(set, ","), t.PK), append(vals, o.PK)...); err != nil {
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
	res, err := c.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s=?`, t.Name, t.PK), o.PK)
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
		if err := exec(`DELETE FROM oplog WHERE origin=? AND seq<=? AND hlc<?`, self, horizon, fmt.Sprintf("%013d", nowMS-7*day)); err != nil {
			return total, err
		}
	}
	if err := exec(`DELETE FROM oplog WHERE origin<>? AND hlc<?`, self, fmt.Sprintf("%013d", nowMS-30*day)); err != nil {
		return total, err
	}
	err = exec(`DELETE FROM sync_parked WHERE at<?`, nowMS-30*day)
	return total, err
}
