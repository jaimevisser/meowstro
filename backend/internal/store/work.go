package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// WorkItem is one entry of a Purrvisor's work queue (migration 0028).
type WorkItem struct {
	ID        string          `json:"id"`
	AgentID   string          `json:"agent_id"`
	Seq       int64           `json:"seq"`
	Text      string          `json:"text"`
	Intent    string          `json:"intent"` // do | investigate | discuss | review | note
	State     string          `json:"state"`  // queued | active | waiting | saved | done | cancelled
	SourceRef json.RawMessage `json:"source_ref"`
	// BacklogID is the backlog item this work item was claimed from ("" for personal work, and once a cancel
	// returned the item to the backlog). Derived from the authoritative link backlog_item.work_item_id, never from source_ref.
	BacklogID     string          `json:"backlog_id"`
	BlockedReason string          `json:"blocked_reason"`
	AssignmentID  string          `json:"assignment_id,omitempty"`
	Receipt       json.RawMessage `json:"receipt,omitempty"`
	CreatedAt     int64           `json:"created_at"`
	StartedAt     int64           `json:"started_at"`
	DispatchedAt  int64           `json:"dispatched_at"`
	CompletedAt   int64           `json:"completed_at"`
	// DispatchPending: the item is active but its dispatch message has not started a turn yet (derived from
	// dispatched_at = 0). A node start re-delivers it; POST /work/{id}/redeliver does so by hand.
	DispatchPending bool `json:"dispatch_pending"`
	// Replica: the queue's Purrvisor runs on another node; this copy is read-only here (writes answer 409 replica).
	Replica bool `json:"replica"`

	noHold bool // set by a WorkTransition callback: a cancel of the active item does not set the queue hold
}

// ErrWorkState is returned when a transition does not apply to the item's current state.
var ErrWorkState = errors.New("work item is not in a state that allows this")

// ErrWorkFromBacklog: the item was claimed from the shared backlog and cannot be transferred.
var ErrWorkFromBacklog = errors.New("work item was claimed from the backlog")

var workCols = `id,agent_id,seq,text,intent,state,source_ref,COALESCE((SELECT b.id FROM backlog_item b WHERE b.work_item_id=work_item.id),''),blocked_reason,COALESCE(assignment_id,''),receipt,created_at,started_at,dispatched_at,completed_at,` + replicaSQL("work_item.agent_id")

type rowQuerier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func scanWork(r interface{ Scan(...any) error }) (WorkItem, error) {
	var w WorkItem
	var src string
	var rec sql.NullString
	err := r.Scan(&w.ID, &w.AgentID, &w.Seq, &w.Text, &w.Intent, &w.State, &src, &w.BacklogID, &w.BlockedReason, &w.AssignmentID, &rec, &w.CreatedAt, &w.StartedAt, &w.DispatchedAt, &w.CompletedAt, &w.Replica)
	w.SourceRef = json.RawMessage(src)
	w.DispatchPending = w.State == "active" && w.DispatchedAt == 0
	if rec.Valid && rec.String != "" {
		w.Receipt = json.RawMessage(rec.String)
	}
	return w, err
}

func getWork(ctx context.Context, q rowQuerier, id string) (WorkItem, error) {
	w, err := scanWork(q.QueryRowContext(ctx, `SELECT `+workCols+` FROM work_item WHERE id=?`, id))
	return w, notFound(err)
}

func (db *DB) GetWorkItem(ctx context.Context, id string) (WorkItem, error) {
	return getWork(ctx, db, id)
}

// ListWork returns the open items of a queue (queued, active, waiting, saved; active first, then by seq) and up to
// `history` finished ones (newest first).
func (db *DB) ListWork(ctx context.Context, agentID string, history int) (open, finished []WorkItem, err error) {
	rows, err := db.QueryContext(ctx, `SELECT `+workCols+` FROM work_item WHERE agent_id=? AND state IN ('queued','active','waiting','saved') ORDER BY (state='active') DESC, seq, id`, agentID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	open, finished = []WorkItem{}, []WorkItem{}
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, nil, err
		}
		open = append(open, w)
	}
	if err := rows.Err(); err != nil || history <= 0 {
		return open, finished, err
	}
	rows2, err := db.QueryContext(ctx, `SELECT `+workCols+` FROM work_item WHERE agent_id=? AND state IN ('done','cancelled') ORDER BY completed_at DESC, id DESC LIMIT ?`, agentID, history)
	if err != nil {
		return nil, nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		w, err := scanWork(rows2)
		if err != nil {
			return nil, nil, err
		}
		finished = append(finished, w)
	}
	return open, finished, rows2.Err()
}

// WorkFlags reads the queue's flags: paused = "pause after current" (set by the user), hold = the active item was
// cancelled and nothing starts until work_next or resume.
func (db *DB) WorkFlags(ctx context.Context, agentID string) (paused, hold bool, err error) {
	var p, h int
	err = db.QueryRowContext(ctx, `SELECT paused,hold FROM work_queue WHERE agent_id=?`, agentID).Scan(&p, &h)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return p != 0, h != 0, err
}

func (db *DB) SetWorkHold(ctx context.Context, agentID string, hold bool) error {
	_, err := db.ExecContext(ctx, `INSERT INTO work_queue(agent_id,hold) VALUES(?,?) ON CONFLICT(agent_id) DO UPDATE SET hold=excluded.hold`, agentID, hold)
	return err
}

func (db *DB) SetWorkPaused(ctx context.Context, agentID string, paused bool) error {
	_, err := db.ExecContext(ctx, `INSERT INTO work_queue(agent_id,paused) VALUES(?,?) ON CONFLICT(agent_id) DO UPDATE SET paused=excluded.paused`, agentID, paused)
	return err
}

// AddWork inserts an item. pos: "front" (before every other open item), "back" (after them). state is the initial
// state; "active" is allowed only when the agent has no active item (the partial unique index enforces it).
func (db *DB) AddWork(ctx context.Context, w WorkItem, pos string) (WorkItem, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return w, err
	}
	defer tx.Rollback()
	if w, err = addWorkTx(ctx, tx, w, pos); err != nil {
		return w, err
	}
	if err := tx.Commit(); err != nil {
		return w, err
	}
	return w, nil
}

// addWorkTx is AddWork inside the caller's transaction. A preset w.ID is kept (the backlog claim links it first).
func addWorkTx(ctx context.Context, tx *sql.Tx, w WorkItem, pos string) (WorkItem, error) {
	var seq int64
	var err error
	if pos == "front" {
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(seq),1)-1 FROM work_item WHERE agent_id=? AND state IN ('queued','active','waiting','saved')`, w.AgentID).Scan(&seq)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0)+1 FROM work_item WHERE agent_id=? AND state IN ('queued','active','waiting','saved')`, w.AgentID).Scan(&seq)
	}
	if err != nil {
		return w, err
	}
	if w.ID == "" {
		w.ID = NewID()
	}
	w.Seq, w.CreatedAt = seq, Now()
	if len(w.SourceRef) == 0 {
		w.SourceRef = json.RawMessage("{}")
	}
	if w.State == "" {
		w.State = "queued"
	}
	if w.State == "active" {
		w.StartedAt = w.CreatedAt
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO work_item(id,agent_id,seq,text,intent,state,source_ref,blocked_reason,assignment_id,created_at,started_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		w.ID, w.AgentID, w.Seq, w.Text, w.Intent, w.State, string(w.SourceRef), w.BlockedReason, nullStr(w.AssignmentID), w.CreatedAt, w.StartedAt)
	return w, err
}

// ClaimNextWork atomically makes the first ready queued item (not a note) of the agent active, unless one is
// already active. ok=false when nothing was claimed. The state change is the compare-and-set that keeps two
// concurrent dispatchers (or a restart) from both dispatching.
func (db *DB) ClaimNextWork(ctx context.Context, agentID string, ignorePause, ignoreHold bool) (w WorkItem, ok bool, err error) {
	return db.ClaimWork(ctx, agentID, ClaimOpts{IgnorePause: ignorePause, IgnoreHold: ignoreHold})
}

// ClaimOpts picks what ClaimWork may start. Zero value: the first ready queued item, respecting pause and hold.
type ClaimOpts struct {
	IgnorePause, IgnoreHold bool
	ID                      string // claim exactly this queued or waiting item
	Waiting                 bool   // with no ID: fall back to the oldest waiting item when nothing is queued
}

// ClaimWork is the atomic claim behind every dispatch and resume (see ClaimNextWork): it never claims while another
// item is active, and never a note or a saved item.
func (db *DB) ClaimWork(ctx context.Context, agentID string, o ClaimOpts) (w WorkItem, ok bool, err error) {
	ignorePause, ignoreHold := o.IgnorePause, o.IgnoreHold
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return w, false, err
	}
	defer tx.Rollback()
	var n, paused, hold int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_item WHERE agent_id=? AND state='active'`, agentID).Scan(&n); err != nil || n > 0 {
		return w, false, err
	}
	// pause and hold are judged in the claiming transaction itself, so a cancel or pause that committed first wins
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT paused FROM work_queue WHERE agent_id=?),0), COALESCE((SELECT hold FROM work_queue WHERE agent_id=?),0)`, agentID, agentID).Scan(&paused, &hold); err != nil {
		return w, false, err
	}
	if (paused != 0 && !ignorePause) || (hold != 0 && !ignoreHold) {
		return w, false, nil
	}
	switch {
	case o.ID != "":
		w, err = scanWork(tx.QueryRowContext(ctx, `SELECT `+workCols+` FROM work_item WHERE agent_id=? AND id=? AND state IN ('queued','waiting') AND intent<>'note'`, agentID, o.ID))
	default:
		w, err = scanWork(tx.QueryRowContext(ctx, `SELECT `+workCols+` FROM work_item WHERE agent_id=? AND state='queued' AND intent<>'note' ORDER BY seq,id LIMIT 1`, agentID))
		if errors.Is(err, sql.ErrNoRows) && o.Waiting {
			w, err = scanWork(tx.QueryRowContext(ctx, `SELECT `+workCols+` FROM work_item WHERE agent_id=? AND state='waiting' AND intent<>'note' ORDER BY seq,id LIMIT 1`, agentID))
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return w, false, nil
	}
	if err != nil {
		return w, false, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE work_item SET state='active', started_at=MAX(?, started_at+1), dispatched_at=0, blocked_reason='' WHERE id=? AND state=? AND `+LocalAgentSQL("work_item.agent_id"), Now(), w.ID, w.State)
	if err != nil {
		return w, false, err
	}
	if k, _ := res.RowsAffected(); k != 1 {
		return w, false, nil
	}
	if hold != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE work_queue SET hold=0 WHERE agent_id=?`, agentID); err != nil {
			return w, false, err
		}
	}
	if w, err = getWork(ctx, tx, w.ID); err != nil {
		return w, false, err
	}
	return w, true, tx.Commit()
}

// AckWorkDispatch is the atomic claim of a dispatch message by the turn that is about to run it: it succeeds only
// while the item is still this agent's active item, not yet acknowledged, and the same dispatch (started_at) the
// message was queued for. false, nil means the item was cancelled, blocked, completed, transferred, re-dispatched or
// already acknowledged: the message must not reach the provider.
func (db *DB) AckWorkDispatch(ctx context.Context, id, agentID string, startedAt int64) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE work_item SET dispatched_at=? WHERE id=? AND agent_id=? AND state='active' AND dispatched_at=0 AND started_at=?`, Now(), id, agentID, startedAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UndispatchedWork lists active items whose dispatch message was never recorded as delivered.
func (db *DB) UndispatchedWork(ctx context.Context) ([]WorkItem, error) {
	return db.listWorkWhere(ctx, `state='active' AND dispatched_at=0 AND `+LocalAgentSQL("work_item.agent_id"))
}

// AgentsWithReadyWork lists agents that have a queued, dispatchable item and no active one.
func (db *DB) AgentsWithReadyWork(ctx context.Context) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT w.agent_id FROM work_item w WHERE w.state='queued' AND w.intent<>'note' AND `+LocalAgentSQL("w.agent_id")+`
		AND NOT EXISTS (SELECT 1 FROM work_item x WHERE x.agent_id=w.agent_id AND x.state='active')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (db *DB) listWorkWhere(ctx context.Context, where string) ([]WorkItem, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+workCols+` FROM work_item WHERE `+where+` ORDER BY seq,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkItem
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// WorkReady reports whether the agent has a queued dispatchable item; WorkOpen whether it has any unfinished one
// that keeps the queue from being drained (active, queued or waiting; saved items and notes never count).
func (db *DB) WorkReady(ctx context.Context, agentID string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_item WHERE agent_id=? AND state='queued' AND intent<>'note'`, agentID).Scan(&n)
	return n > 0, err
}

func (db *DB) WorkOutstanding(ctx context.Context, agentID string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_item WHERE agent_id=? AND intent<>'note' AND state IN ('queued','active','waiting')`, agentID).Scan(&n)
	return n > 0, err
}

// WorkTransition moves an item to `to` when it is currently in one of `from` (compare-and-set), applying the extra
// column updates. changed=false, nil error: the item was already in `to` (an idempotent repeat). ErrWorkState: it
// is in some other state.
func (db *DB) WorkTransition(ctx context.Context, id, to string, from []string, set func(w *WorkItem, prev string)) (w WorkItem, changed bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return w, false, err
	}
	defer tx.Rollback()
	if w, err = getWork(ctx, tx, id); err != nil {
		return w, false, err
	}
	if w.State == to {
		return w, false, nil
	}
	ok := false
	for _, f := range from {
		ok = ok || f == w.State
	}
	if !ok {
		return w, false, ErrWorkState
	}
	prev := w.State
	w.State = to
	if to == "done" || to == "cancelled" {
		w.CompletedAt = Now()
	}
	if to == "waiting" || to == "queued" || to == "saved" {
		w.CompletedAt = 0
	}
	if set != nil {
		set(&w, prev)
	}
	var rec any
	if len(w.Receipt) > 0 {
		rec = string(w.Receipt)
	}
	res, err := tx.ExecContext(ctx, `UPDATE work_item SET state=?,seq=?,text=?,intent=?,source_ref=?,blocked_reason=?,assignment_id=?,receipt=?,started_at=?,completed_at=? WHERE id=? AND state=? AND `+LocalAgentSQL("work_item.agent_id"),
		w.State, w.Seq, w.Text, w.Intent, string(w.SourceRef), w.BlockedReason, nullStr(w.AssignmentID), rec, w.StartedAt, w.CompletedAt, w.ID, prev)
	if err != nil {
		return w, false, err
	}
	if k, _ := res.RowsAffected(); k != 1 {
		return w, false, ErrWorkState
	}
	if prev == "active" && to == "cancelled" && !w.noHold {
		// the cancel hold is part of the same transaction: no enqueue or restart can slip in between the two writes
		if _, err := tx.ExecContext(ctx, `INSERT INTO work_queue(agent_id,hold) VALUES(?,1) ON CONFLICT(agent_id) DO UPDATE SET hold=1`, w.AgentID); err != nil {
			return w, false, err
		}
	}
	return w, true, tx.Commit()
}

// SaveWork rewrites the editable fields (text, intent, source_ref, assignment_id) of a non-final item.
func (db *DB) SaveWork(ctx context.Context, w WorkItem) error {
	res, err := db.ExecContext(ctx, `UPDATE work_item SET text=?,intent=?,source_ref=?,assignment_id=? WHERE id=? AND state IN ('queued','active','waiting','saved')`,
		w.Text, w.Intent, string(w.SourceRef), nullStr(w.AssignmentID), w.ID)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k != 1 {
		return ErrWorkState
	}
	return nil
}

// DeleteWork removes a non-active item.
func (db *DB) DeleteWork(ctx context.Context, id string) error {
	res, err := db.ExecContext(ctx, `DELETE FROM work_item WHERE id=? AND state<>'active'`, id)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k != 1 {
		return ErrWorkState
	}
	return nil
}

// ReorderWork puts the listed open (non-active) items first, in that order, followed by the other open non-active
// ones in their current order, and renumbers them 1..n. Ids of other queues or finished items are an error.
func (db *DB) ReorderWork(ctx context.Context, agentID string, ids []string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM work_item WHERE agent_id=? AND state IN ('queued','waiting','saved') ORDER BY seq,id`, agentID)
	if err != nil {
		return err
	}
	cur := []string{}
	have := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		cur = append(cur, id)
		have[id] = true
	}
	rows.Close()
	order, seen := []string{}, map[string]bool{}
	for _, id := range ids {
		if !have[id] {
			return ErrWorkState
		}
		if !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	for _, id := range cur {
		if !seen[id] {
			order = append(order, id)
		}
	}
	for i, id := range order {
		if _, err := tx.ExecContext(ctx, `UPDATE work_item SET seq=? WHERE id=?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TransferWork moves a non-active, unfinished item to the end of another agent's queue.
func (db *DB) TransferWork(ctx context.Context, id, toAgent string) (WorkItem, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return WorkItem{}, err
	}
	defer tx.Rollback()
	w, err := getWork(ctx, tx, id)
	if err != nil {
		return w, err
	}
	if w.State == "active" || w.State == "done" || w.State == "cancelled" {
		return w, ErrWorkState
	}
	// a work item claimed from the shared backlog stays with its claimer: a transfer would bypass the addressee,
	// project-access and availability rules of the claim (cancel it instead: it returns to the backlog)
	var linked int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM backlog_item WHERE work_item_id=? AND status='claimed'`, id).Scan(&linked); err != nil {
		return w, err
	}
	if linked > 0 {
		return w, ErrWorkFromBacklog
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0)+1 FROM work_item WHERE agent_id=? AND state IN ('queued','active','waiting','saved')`, toAgent).Scan(&seq); err != nil {
		return w, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE work_item SET agent_id=?,seq=? WHERE id=? AND state=?`, toAgent, seq, id, w.State); err != nil {
		return w, err
	}
	w.AgentID, w.Seq = toAgent, seq
	return w, tx.Commit()
}

// CancelWorkNoHold cancels an item that the system (not the user) gives up, with a reason. Unlike a cancel by the
// user it never touches the queue hold, so a hold the user set stays and none is created.
func (db *DB) CancelWorkNoHold(ctx context.Context, id, reason string) (WorkItem, bool, error) {
	return db.WorkTransition(ctx, id, "cancelled", []string{"queued", "active", "waiting", "saved"}, func(w *WorkItem, _ string) {
		w.BlockedReason = reason
		w.noHold = true
	})
}
