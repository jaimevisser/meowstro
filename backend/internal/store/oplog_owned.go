package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Owned tables (docs/sync.md "Stage 3 plan"): one node writes a row, so there is nothing to merge. The oplog holds
// only (tbl, pk); the serving node inlines the current row and the receiver upserts it, after checking that the op's
// origin is the row's owner.

// errNotOwner marks an op from a node that does not own the row (parked as rejected, never retried).
var errNotOwner = errors.New("not the owner")

// ownedRowJSON is the JSON object of a row as sent to a peer (pk columns + synced columns, with redactions).
func (t *syncTable) ownedRowJSON(alias string) string {
	var parts []string
	for _, c := range t.pkCols() {
		parts = append(parts, "'"+c+"',"+alias+"."+c)
	}
	for _, c := range t.Cols {
		v := alias + "." + c
		if r, ok := t.Redact[c]; ok {
			v = strings.ReplaceAll(r, "%s", alias)
		}
		parts = append(parts, "'"+c+"',"+v)
	}
	return "json_object(" + strings.Join(parts, ",") + ")"
}

func (t *syncTable) ownedTriggers() []string {
	guard := "(SELECT applying FROM sync_state)=0"
	n := t.Name
	// the op replaces every older op of the same row: the oplog keeps one op per owned row
	tail := func(alias string) string {
		return fmt.Sprintf(`DELETE FROM oplog WHERE origin=(SELECT origin FROM sync_state) AND tbl='%s' AND pk=%s AND seq<(SELECT seq FROM sync_state);`, n, t.pkExpr(alias))
	}
	out := []string{
		fmt.Sprintf(`CREATE TRIGGER sync_%s_i AFTER INSERT ON %s WHEN %s BEGIN %s %s'%s',%s,'put',1,NULL FROM sync_state s; %s END`,
			n, n, guard, hlcBump, opInsertHead, n, t.pkExpr("NEW"), tail("NEW")),
	}
	if !t.AppendOnly {
		out = append(out, fmt.Sprintf(`CREATE TRIGGER sync_%s_d AFTER DELETE ON %s WHEN %s BEGIN %s %s'%s',%s,'del',0,NULL FROM sync_state s; %s END`,
			n, n, guard, hlcBump, opInsertHead, n, t.pkExpr("OLD"), tail("OLD")))
	}
	var changed []string
	for _, c := range t.Cols {
		if r, ok := t.Redact[c]; ok && !strings.Contains(r, "%s") {
			continue // sent as a constant: a change of the real value is not an event
		}
		changed = append(changed, "OLD."+c+" IS NOT NEW."+c)
	}
	if len(changed) > 0 {
		out = append(out, fmt.Sprintf(`CREATE TRIGGER sync_%s_u AFTER UPDATE ON %s WHEN %s AND (%s) BEGIN %s %s'%s',%s,'put',0,NULL FROM sync_state s; %s END`,
			n, n, guard, strings.Join(changed, " OR "), hlcBump, opInsertHead, n, t.pkExpr("NEW"), tail("NEW")))
	}
	return out
}

// inlineOwned fills the columns of a pointer-mode put from the current row. A row that is gone stays without
// columns (its del op follows).
func (db *DB) inlineOwned(ctx context.Context, o *Op) {
	t := findSyncTable(o.Table)
	if t == nil || !t.Owned || o.Op != "put" || o.Cols != nil {
		return
	}
	var j sql.NullString
	q := fmt.Sprintf(`SELECT %s FROM %s r WHERE %s=?`, t.ownedRowJSON("r"), t.Name, t.pkExpr("r"))
	if db.QueryRowContext(ctx, q, o.PK).Scan(&j) != nil || !j.Valid {
		return
	}
	json.Unmarshal([]byte(j.String), &o.Cols)
	o.Ins = true
}

// ownerColumn is the column whose value names (OwnerCol) or resolves (OwnerArg through OwnerSQL) a row's owner; ""
// for a table the origin of each op owns (attachment).
func (t *syncTable) ownerColumn() string {
	if t.OwnerCol != "" {
		return t.OwnerCol
	}
	return t.OwnerArg
}

// resolveOwner maps the value of a row's owner column to the node that owns the row. Incoming ops are untrusted, so
// every doubt fails closed: an empty value is refused (errNotOwner, parked as rejected: such a row can never have a
// valid owner), and an owner that cannot be resolved yet (the cat's agent row has not arrived) is an ordinary error:
// nothing is written and the op is parked and retried.
func resolveOwner(ctx context.Context, c *sql.Conn, t *syncTable, pk, arg string) (string, error) {
	if arg == "" {
		return "", fmt.Errorf("%w: %s %s names no owner (%s is empty)", errNotOwner, t.Name, pk, t.ownerColumn())
	}
	if t.OwnerCol != "" {
		return arg, nil
	}
	var owner sql.NullString
	err := c.QueryRowContext(ctx, t.OwnerSQL, arg).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner.String == "") {
		return "", fmt.Errorf("owner of %s %s not known yet", t.Name, pk) // the parent row has not arrived: retried
	}
	return owner.String, err
}

// storedOwner resolves the owner of the row as this node holds it; exists is false when there is no such row.
func storedOwner(ctx context.Context, c *sql.Conn, t *syncTable, pk string) (owner string, exists bool, err error) {
	var arg sql.NullString
	err = c.QueryRowContext(ctx, fmt.Sprintf(`SELECT %s FROM %s WHERE %s=?`, t.ownerColumn(), t.Name, t.pkExpr("")), pk).Scan(&arg)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	owner, err = resolveOwner(ctx, c, t, pk, arg.String)
	return owner, true, err
}

// putOwner resolves the owner the incoming row names (its own owner column as sent).
func putOwner(ctx context.Context, c *sql.Conn, t *syncTable, o Op) (string, error) {
	col := t.ownerColumn()
	raw, ok := o.Cols[col]
	if !ok {
		return "", fmt.Errorf("%w: %s %s: op has no %s", errNotOwner, t.Name, o.PK, col)
	}
	v, err := goValue(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %s %s: bad %s: %v", errNotOwner, t.Name, o.PK, col, err)
	}
	arg, ok := v.(string)
	if !ok && v != nil {
		return "", fmt.Errorf("%w: %s %s: %s is not a string", errNotOwner, t.Name, o.PK, col)
	}
	return resolveOwner(ctx, c, t, o.PK, arg)
}

// checkOwner is the ownership rule of an owned op (docs/sync.md "Ownership of owned rows"): the op's origin must own
// the row it writes, both as this node holds it (a put or delete of an existing row) and as the put names it (the
// new owner column). So a peer can neither write a row in another node's name nor take over an existing row by
// sending it with an owner column that names itself. A change of owner of an existing row (a re-home) is accepted
// only through the table's explicit Rehome hook; no table has one yet. An error wrapping errNotOwner rejects the
// op (parked, never retried), any other error fails it (retried).
func checkOwner(ctx context.Context, c *sql.Conn, t *syncTable, o Op) error {
	if t.ownerColumn() == "" {
		return nil // the origin owns the row
	}
	stored, exists, err := storedOwner(ctx, c, t, o.PK)
	if err != nil {
		return err
	}
	if o.Op == "del" {
		if exists && stored != o.Origin {
			return fmt.Errorf("%w: %s is not the owner of %s %s (%s is)", errNotOwner, o.Origin, t.Name, o.PK, stored)
		}
		return nil
	}
	named, err := putOwner(ctx, c, t, o)
	if err != nil {
		return err
	}
	if named != o.Origin {
		return fmt.Errorf("%w: %s is not the owner of %s %s (%s is)", errNotOwner, o.Origin, t.Name, o.PK, named)
	}
	if exists && stored != o.Origin {
		if t.Rehome == nil {
			return fmt.Errorf("%w: %s cannot re-home %s %s: %s owns it here (a move needs an explicit handover)", errNotOwner, o.Origin, t.Name, o.PK, stored)
		}
		return t.Rehome(ctx, c, o, stored, named)
	}
	return nil
}

func ensureNode(ctx context.Context, c *sql.Conn, id string) error {
	if id == "" {
		return nil
	}
	_, err := c.ExecContext(ctx, `INSERT OR IGNORE INTO node(id,name,is_self,capabilities,created_at) VALUES(?,?,0,'{}',?)`, id, "node "+id[:min(8, len(id))], Now())
	return err
}

// historyCutoff is the oldest timestamp (ms) a replica keeps (sync.history_days), 0 = everything.
func historyCutoff(ctx context.Context, c *sql.Conn, nowMS int64) int64 {
	var v string
	if c.QueryRowContext(ctx, `SELECT value FROM setting WHERE key='sync.history_days'`).Scan(&v) != nil {
		return 0
	}
	d, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(v), `"`), 10, 64)
	if err != nil || d <= 0 {
		return 0
	}
	return nowMS - d*24*3600*1000
}

// rejectOp parks an op as rejected (kept for the record, never retried).
func rejectOp(ctx context.Context, c *sql.Conn, o Op, msg string) error {
	b, _ := json.Marshal(o)
	_, err := c.ExecContext(ctx, `INSERT OR REPLACE INTO sync_parked(origin,seq,tbl,pk,op,error,at,rejected) VALUES(?,?,?,?,?,?,?,1)`,
		o.Origin, o.Seq, o.Table, o.PK, string(b), msg, Now())
	return err
}

func applyOwned(ctx context.Context, c *sql.Conn, t *syncTable, o Op) (*Change, error) {
	if o.Op == "put" && o.Cols == nil {
		return nil, nil // the row was gone when the peer served this op
	}
	if err := checkOwner(ctx, c, t, o); errors.Is(err, errNotOwner) {
		return nil, rejectOp(ctx, c, o, "rejected: "+err.Error())
	} else if err != nil {
		return nil, err
	}
	if o.Op == "del" {
		agent := agentOf(ctx, c, t, o.PK)
		res, err := c.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s=?`, t.Name, t.pkExpr("")), o.PK)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, nil
		}
		return &Change{Table: t.Name, PK: o.PK, Kind: "del", AgentID: agent}, nil
	}
	if t.HistCol != "" {
		if cut := historyCutoff(ctx, c, Now()); cut > 0 {
			if raw, ok := o.Cols[t.HistCol]; ok {
				if v, _ := goValue(raw); v != nil {
					if ts, ok := v.(int64); ok && ts < cut {
						return nil, nil
					}
				}
			}
		}
	}
	for _, nc := range t.NodeCols {
		if raw, ok := o.Cols[nc]; ok {
			if v, _ := goValue(raw); v != nil {
				if id, _ := v.(string); id != "" {
					if err := ensureNode(ctx, c, id); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	pk := t.pkCols()
	var cols []string
	var vals []any
	seen := map[string]bool{}
	add := func(col string, v any) {
		cols, vals = append(cols, col), append(vals, v)
		seen[col] = true
	}
	for _, col := range append(append([]string{}, pk...), t.Cols...) {
		raw, ok := o.Cols[col]
		if !ok {
			continue
		}
		v, err := goValue(raw)
		if err != nil {
			return nil, err
		}
		add(col, v)
	}
	for _, col := range pk {
		if !seen[col] {
			return nil, fmt.Errorf("op has no %s", col)
		}
	}
	if t.BeforePut != nil {
		m := make(map[string]any, len(cols))
		for i, col := range cols {
			m[col] = vals[i]
		}
		if err := t.BeforePut(ctx, c, o.PK, m); errors.Is(err, errNotOwner) {
			return nil, rejectOp(ctx, c, o, "rejected: "+err.Error())
		} else if err != nil {
			return nil, err
		}
	}
	var exists int
	existed := c.QueryRowContext(ctx, fmt.Sprintf(`SELECT 1 FROM %s WHERE %s=?`, t.Name, t.pkExpr("")), o.PK).Scan(&exists) == nil
	insCols, insVals := append([]string{}, cols...), append([]any{}, vals...)
	for col, v := range t.Defaults {
		insCols, insVals = append(insCols, col), append(insVals, v)
	}
	var set []string
	for _, col := range t.Cols {
		if seen[col] {
			set = append(set, col+"=excluded."+col)
		}
	}
	conflict := "DO NOTHING"
	if len(set) > 0 {
		conflict = "DO UPDATE SET " + strings.Join(set, ",")
	}
	q := fmt.Sprintf(`INSERT INTO %s(%s) VALUES(?%s) ON CONFLICT(%s) %s`, t.Name, strings.Join(insCols, ","), strings.Repeat(",?", len(insCols)-1), strings.Join(pk, ","), conflict)
	if _, err := c.ExecContext(ctx, q, insVals...); err != nil {
		return nil, err
	}
	kind := "upd"
	if !existed {
		kind = "ins"
	}
	ch := &Change{Table: t.Name, PK: o.PK, Kind: kind, AgentID: agentOf(ctx, c, t, o.PK)}
	if raw, ok := o.Cols["project_id"]; ok {
		if v, _ := goValue(raw); v != nil {
			ch.ProjectID, _ = v.(string)
		}
	}
	return ch, nil
}

// sortForApply orders a batch so parents come before children: puts in registry order, then deletes in reverse
// registry order (children first). The owner check of a child row needs its parent, and pointer-mode ops of one
// row are rare enough that their relative order does not matter (an op per row is kept). Ops of the same table
// and kind keep their sequence order.
func sortForApply(ops []Op) {
	rank := map[string]int{}
	for i, t := range syncTables {
		rank[t.Name] = i
	}
	key := func(o Op) int {
		r, ok := rank[o.Table]
		if !ok {
			r = len(syncTables)
		}
		if o.Op == "del" {
			return 2*len(syncTables) + 2 + (len(syncTables) - r)
		}
		return r
	}
	sort.SliceStable(ops, func(i, j int) bool { return key(ops[i]) < key(ops[j]) })
}

// displaceActiveWork: a queue has one active item (index work_item_active). When the owner's newer active item
// arrives before the op that moved the old one out (that op is later in the stream: the old item changed again
// after the switch), the replica's stale active item steps aside to 'waiting' until its own op lands.
func displaceActiveWork(ctx context.Context, c *sql.Conn, pk string, cols map[string]any) error {
	if cols["state"] != "active" {
		return nil
	}
	_, err := c.ExecContext(ctx, `UPDATE work_item SET state='waiting' WHERE agent_id=? AND state='active' AND id<>?`, cols["agent_id"], pk)
	return err
}

// displaceAssignment does the same for the one active assignment per cat (assignment_one_active), and removes a
// row that holds the same (agent_id, seq) under another id: the owner reverted it (RevertAssignment) and reused the
// seq, so its delete op is in the same stream.
func displaceAssignment(ctx context.Context, c *sql.Conn, pk string, cols map[string]any) error {
	if _, err := c.ExecContext(ctx, `DELETE FROM assignment WHERE agent_id=? AND seq=? AND id<>?`, cols["agent_id"], cols["seq"], pk); err != nil {
		return err
	}
	if cols["state"] != "active" {
		return nil
	}
	_, err := c.ExecContext(ctx, `UPDATE assignment SET state='closed' WHERE agent_id=? AND state='active' AND id<>?`, cols["agent_id"], pk)
	return err
}

// LocalAgentSQL is a condition on an agent id column: the agent runs on this node. An unknown agent or a node whose
// sync origin is not set yet counts as local (the same rule as Agent.Replica).
func LocalAgentSQL(col string) string {
	return "COALESCE((SELECT ag.node_id=COALESCE(NULLIF((SELECT origin FROM sync_state),''),ag.node_id) FROM agent ag WHERE ag.id=" + col + "),1)"
}

// replicaSQL is its negation as a 0/1 value (WorkItem.Replica, Assignment.Replica).
func replicaSQL(col string) string { return "NOT " + LocalAgentSQL(col) }

// agentOf is the cat a row of an agent-owned table belongs to ("" for other tables or a missing row).
func agentOf(ctx context.Context, c *sql.Conn, t *syncTable, pk string) string {
	var q string
	switch {
	case t.OwnerArg == "agent_id":
		q = fmt.Sprintf(`SELECT agent_id FROM %s WHERE %s=?`, t.Name, t.pkExpr(""))
	case t.Name == "assignment_review":
		q = `SELECT s.agent_id FROM assignment_review r JOIN assignment s ON s.id=r.assignment_id WHERE ` + t.pkExpr("r") + `=?`
	default:
		return ""
	}
	var id string
	c.QueryRowContext(ctx, q, pk).Scan(&id)
	return id
}
