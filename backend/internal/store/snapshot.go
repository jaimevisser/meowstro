package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// Snapshot sync (docs/sync.md stage 4a): a node that has never seen an origin, or is behind its compaction
// horizon, copies the *current state* of every synced table from a peer instead of replaying ops.

// SnapTombstones is the pseudo table that pages the delete tombstones of the shared (LWW) tables.
const SnapTombstones = "_tombstone"

// SnapRow is one row of GET /mesh/snapshot.
type SnapRow struct {
	Table  string                     `json:"table,omitempty"`  // tombstones only: the table the deleted row belonged to
	PK     string                     `json:"pk"`               // "a/b" for composite keys
	HLC    string                     `json:"hlc,omitempty"`    // tombstones only
	Cols   map[string]json.RawMessage `json:"cols,omitempty"`   // the whole row as /mesh/ops sends it (redacted)
	Clocks map[string]string          `json:"clocks,omitempty"` // shared rows: winning hlc per column, "_born" = last insert
	Owner  string                     `json:"owner,omitempty"`  // owned rows: the node that owns the row ("" = the serving node)
}

// SnapshotTables lists the tables of a snapshot in apply order (parents first): tombstones, then the registry.
func SnapshotTables() []string {
	out := []string{SnapTombstones}
	for _, t := range syncTables {
		out = append(out, t.Name)
	}
	return out
}

// SnapshotPage returns rows of one table with pk > after (text order), at most limit rows or maxBytes of JSON.
// next is the pk to continue after; more = rows remain.
func (db *DB) SnapshotPage(ctx context.Context, table, after string, limit, maxBytes int) (rows []SnapRow, next string, more bool, err error) {
	if table == SnapTombstones {
		return db.tombstonePage(ctx, after, limit, maxBytes)
	}
	t := findSyncTable(table)
	if t == nil {
		return nil, "", false, fmt.Errorf("unknown table %q", table)
	}
	type rawRow struct {
		pk   string
		json string
	}
	rj := t.rowJSON("r")
	if t.Owned {
		rj = t.ownedRowJSON("r")
	}
	q := fmt.Sprintf(`SELECT %[1]s, %[2]s FROM %[3]s r WHERE %[4]s AND %[1]s > ? ORDER BY %[1]s LIMIT ?`, t.pkExpr("r"), rj, t.Name, t.filter("r"))
	rs, err := db.QueryContext(ctx, q, after, limit+1)
	if err != nil {
		return nil, "", false, err
	}
	var raw []rawRow
	for rs.Next() {
		var r rawRow
		if err := rs.Scan(&r.pk, &r.json); err != nil {
			rs.Close()
			return nil, "", false, err
		}
		raw = append(raw, r)
	}
	rs.Close() // the pool has one connection: the lookups below need it
	if err := rs.Err(); err != nil {
		return nil, "", false, err
	}
	size := 0
	for _, r := range raw {
		row := SnapRow{PK: r.pk}
		if err := json.Unmarshal([]byte(r.json), &row.Cols); err != nil {
			return nil, "", false, err
		}
		if t.Owned {
			row.Owner = db.snapshotOwner(ctx, t, row.Cols)
		} else {
			row.Clocks = map[string]string{}
			cs, err := db.QueryContext(ctx, `SELECT col,hlc FROM crdt_clock WHERE tbl=? AND pk=?`, t.Name, r.pk)
			if err != nil {
				return nil, "", false, err
			}
			for cs.Next() {
				var c, h string
				cs.Scan(&c, &h)
				row.Clocks[c] = h
			}
			cs.Close()
		}
		b, _ := json.Marshal(row)
		if len(rows) >= limit || (len(rows) > 0 && size+len(b) > maxBytes) {
			return rows, next, true, nil
		}
		size += len(b)
		rows = append(rows, row)
		next = r.pk
	}
	return rows, next, false, nil
}

func (db *DB) snapshotOwner(ctx context.Context, t *syncTable, cols map[string]json.RawMessage) string {
	col := t.OwnerArg
	if t.OwnerCol != "" {
		col = t.OwnerCol
	}
	if col == "" {
		return ""
	}
	v, _ := goValue(cols[col])
	arg, _ := v.(string)
	if t.OwnerCol != "" {
		return arg
	}
	var owner string
	db.QueryRowContext(ctx, t.OwnerSQL, arg).Scan(&owner)
	return owner
}

func (db *DB) tombstonePage(ctx context.Context, after string, limit, maxBytes int) ([]SnapRow, string, bool, error) {
	rs, err := db.QueryContext(ctx, `SELECT tbl||'|'||pk,tbl,pk,hlc FROM crdt_clock WHERE col='_deleted' AND tbl||'|'||pk > ? ORDER BY tbl||'|'||pk LIMIT ?`, after, limit+1)
	if err != nil {
		return nil, "", false, err
	}
	defer rs.Close()
	var rows []SnapRow
	var next string
	size := 0
	for rs.Next() {
		var key string
		var r SnapRow
		if err := rs.Scan(&key, &r.Table, &r.PK, &r.HLC); err != nil {
			return nil, "", false, err
		}
		b, _ := json.Marshal(r)
		if len(rows) >= limit || (len(rows) > 0 && size+len(b) > maxBytes) {
			return rows, next, true, nil
		}
		size += len(b)
		rows = append(rows, r)
		next = key
	}
	return rows, next, false, rs.Err()
}

// snapshotOps turns a snapshot row into the ops the normal apply code understands.
func snapshotOps(t *syncTable, serving, self string, r SnapRow) ([]Op, error) {
	if t.Owned {
		owner := r.Owner
		if owner == "" {
			owner = serving
		}
		if owner == self {
			return nil, nil // this node's own row: the peer's copy can only be older
		}
		return []Op{{Origin: owner, Table: t.Name, PK: r.PK, Op: "put", Ins: true, Cols: r.Cols}}, nil
	}
	// the insert carries the whole row at its birth clock; columns edited later are re-applied with their own clock
	born := r.Clocks["_born"]
	if born == "" {
		born = "0000000000001-0000-" + serving
	}
	ops := []Op{{Origin: serving, HLC: born, Table: t.Name, PK: r.PK, Op: "put", Ins: true, Cols: r.Cols}}
	later := map[string]map[string]json.RawMessage{}
	for col, v := range r.Cols {
		if h := r.Clocks[col]; h > born {
			if later[h] == nil {
				later[h] = map[string]json.RawMessage{}
			}
			later[h][col] = v
		}
	}
	hlcs := make([]string, 0, len(later))
	for h := range later {
		hlcs = append(hlcs, h)
	}
	sort.Strings(hlcs)
	for _, h := range hlcs {
		ops = append(ops, Op{Origin: serving, HLC: h, Table: t.Name, PK: r.PK, Op: "put", Cols: later[h]})
	}
	return ops, nil
}

// ApplySnapshot applies one page of a snapshot taken from serving. Rows that fail (a parent row is still missing)
// are returned so the caller can retry them after later tables arrived. A row of a peer whose clock is ahead of
// this node's by more than MaxSkewMS stops the page with an *ErrClockSkew.
func (db *DB) ApplySnapshot(ctx context.Context, serving, table string, rows []SnapRow, nowMS int64) (changes []Change, failed []SnapRow, err error) {
	self, err := db.SyncOrigin(ctx)
	if err != nil {
		return nil, nil, err
	}
	if serving == "" || serving == self {
		return nil, nil, errors.New("not a remote node")
	}
	type item struct {
		row SnapRow
		ops []Op
		del bool
	}
	var items []item
	t := findSyncTable(table)
	for _, r := range rows {
		it := item{row: r}
		switch {
		case table == SnapTombstones:
			tt := findSyncTable(r.Table)
			if tt == nil || tt.Owned || !tt.allowsPK(r.PK) {
				continue
			}
			it.del = true
			it.ops = []Op{{Origin: serving, HLC: r.HLC, Table: r.Table, PK: r.PK, Op: "del"}}
		case t == nil:
			return nil, nil, fmt.Errorf("unknown table %q", table)
		case !t.allowsPK(r.PK) || r.PK == "":
			continue
		default:
			if it.ops, err = snapshotOps(t, serving, self, r); err != nil {
				return nil, nil, err
			}
		}
		for _, o := range it.ops {
			if o.HLC == "" {
				continue // owned rows have no clock
			}
			if ms, _, ok := hlcParts(o.HLC); !ok {
				return nil, nil, fmt.Errorf("bad hlc %q", o.HLC)
			} else if ms > nowMS+MaxSkewMS {
				return nil, nil, &ErrClockSkew{Origin: serving, AheadMS: ms - nowMS}
			}
		}
		if len(it.ops) > 0 {
			items = append(items, it)
		}
	}
	flat := func(its []item) []Op {
		var out []Op
		for _, it := range its {
			out = append(out, it.ops...)
		}
		return out
	}
	if len(items) == 0 {
		return nil, nil, nil
	}
	if ch, e := db.applySnapOps(ctx, flat(items)); e == nil {
		return ch, nil, nil
	}
	for _, it := range items {
		ch, e := db.applySnapOps(ctx, it.ops)
		if e != nil {
			failed = append(failed, it.row)
			continue
		}
		changes = append(changes, ch...)
	}
	return changes, failed, nil
}

// applySnapOps is applyBatch without the oplog copy and the cursor: a snapshot row is state, not history.
func (db *DB) applySnapOps(ctx context.Context, ops []Op) ([]Change, error) {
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
			if err := ensureNode(ctx, conn, o.Origin); err != nil {
				return err
			}
			if err := bumpClock(ctx, conn, o.HLC); err != nil {
				return err
			}
			t := findSyncTable(o.Table)
			var ch *Change
			switch {
			case t == nil:
				continue
			case t.Owned:
				ch, err = applyOwned(ctx, conn, t, o)
			case o.Op == "del":
				ch, err = applyDel(ctx, conn, t, o)
			default:
				ch, err = applyPut(ctx, conn, t, o)
			}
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
		if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET applying=0`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, "COMMIT")
		return err
	}()
	if err != nil {
		conn.ExecContext(context.Background(), "ROLLBACK")
		conn.ExecContext(context.Background(), `UPDATE sync_state SET applying=0`)
		return nil, err
	}
	return changes, nil
}

// SweepOwned deletes the rows of an owned table that `owner` owns here but no longer has (they were deleted
// while this node was behind the horizon; no op will ever say so). Tables with an owner column are swept, and
// agent-owned tables that opt in (Sweep).
func (db *DB) SweepOwned(ctx context.Context, table, owner string, keep map[string]bool) ([]Change, error) {
	t := findSyncTable(table)
	if t == nil || !t.Owned || owner == "" {
		return nil, nil
	}
	owned := t.OwnerCol + "=?"
	switch {
	case t.OwnerCol != "":
	case t.Sweep && t.OwnerSQL == ownerOfAgent:
		owned = t.OwnerArg + " IN (SELECT id FROM agent WHERE node_id=?)"
	default:
		return nil, nil
	}
	rs, err := db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %s WHERE %s`, t.pkExpr(""), t.Name, owned), owner)
	if err != nil {
		return nil, err
	}
	var gone []string
	for rs.Next() {
		var pk string
		rs.Scan(&pk)
		if !keep[pk] {
			gone = append(gone, pk)
		}
	}
	rs.Close()
	if len(gone) == 0 {
		return nil, nil
	}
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
		for _, pk := range gone {
			agent := agentOf(ctx, conn, t, pk)
			if _, err := conn.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s=? AND %s`, t.Name, t.pkExpr(""), owned), pk, owner); err != nil {
				return err
			}
			changes = append(changes, Change{Table: t.Name, PK: pk, Kind: "del", AgentID: agent})
		}
		if _, err := conn.ExecContext(ctx, `UPDATE sync_state SET applying=0`); err != nil {
			return err
		}
		_, err := conn.ExecContext(ctx, "COMMIT")
		return err
	}()
	if err != nil {
		conn.ExecContext(context.Background(), "ROLLBACK")
		conn.ExecContext(context.Background(), `UPDATE sync_state SET applying=0`)
		return nil, err
	}
	return changes, nil
}

// AdvanceCursor moves the cursor of an origin forward (never back).
func (db *DB) AdvanceCursor(ctx context.Context, origin string, seq int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sync_cursor(origin,last_seq,updated_at) VALUES(?,?,?)
		ON CONFLICT(origin) DO UPDATE SET last_seq=MAX(last_seq,excluded.last_seq),updated_at=excluded.updated_at`, origin, seq, Now())
	return err
}

// SnapshotState is the resume point of a running snapshot.
type SnapshotState struct {
	Origins   map[string]int64
	Table     string
	LastPK    string
	Rows      int64
	StartedAt int64
}

// GetSnapshot returns the running snapshot of a peer (nil when none).
func (db *DB) GetSnapshot(ctx context.Context, peer string) (*SnapshotState, error) {
	var s SnapshotState
	var o string
	err := db.QueryRowContext(ctx, `SELECT origins,tbl,last_pk,rows,started_at FROM sync_snapshot WHERE peer_id=?`, peer).Scan(&o, &s.Table, &s.LastPK, &s.Rows, &s.StartedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal([]byte(o), &s.Origins) != nil {
		return nil, nil
	}
	return &s, nil
}

// SaveSnapshot records the resume point of a peer's snapshot.
func (db *DB) SaveSnapshot(ctx context.Context, peer string, s SnapshotState) error {
	o, _ := json.Marshal(s.Origins)
	_, err := db.ExecContext(ctx, `INSERT INTO sync_snapshot(peer_id,origins,tbl,last_pk,rows,started_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(peer_id) DO UPDATE SET origins=excluded.origins,tbl=excluded.tbl,last_pk=excluded.last_pk,rows=excluded.rows,started_at=excluded.started_at`,
		peer, string(o), s.Table, s.LastPK, s.Rows, s.StartedAt)
	return err
}

// DropSnapshot forgets the snapshot state of a peer.
func (db *DB) DropSnapshot(ctx context.Context, peer string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM sync_snapshot WHERE peer_id=?`, peer)
	return err
}

func bumpClock(ctx context.Context, c *sql.Conn, hlc string) error {
	ms, ctr, ok := hlcParts(hlc)
	if !ok {
		return nil
	}
	_, err := c.ExecContext(ctx, `UPDATE sync_state SET ctr=CASE WHEN ?1>ms THEN ?2 WHEN ?1=ms THEN MAX(ctr,?2) ELSE ctr END, ms=MAX(ms,?1)`, ms, ctr)
	return err
}
