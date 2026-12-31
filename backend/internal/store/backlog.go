package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// BacklogItem is one entry of a project's shared backlog (migration 0031). Blocked / BlockedBy are derived.
type BacklogItem struct {
	ID              string   `json:"id"`
	ProjectID       string   `json:"project_id"`
	Title           string   `json:"title"`             // one line (migration 202612311200); the card heading
	Text            string   `json:"text"`              // the details; may be empty when there is a title
	Intent          string   `json:"intent"`            // do | investigate | discuss | review
	AssigneeAgentID string   `json:"assignee_agent_id"` // "" = Anyone
	Priority        int      `json:"priority"`          // higher first
	Rank            int      `json:"rank"`              // board order within one priority (migration 202612311000), lower first
	Labels          []string `json:"labels"`
	Status          string   `json:"status"` // open | claimed | done | cancelled
	ClaimedBy       string   `json:"claimed_by"`
	WorkItemID      string   `json:"work_item_id"`
	CreatedBy       string   `json:"created_by"`
	CreatedAt       int64    `json:"created_at"`
	ClaimedAt       int64    `json:"claimed_at"`
	DoneAt          int64    `json:"done_at"`
	DependsOn       []string `json:"depends_on"`
	Blocked         bool     `json:"blocked"`
	BlockedBy       []string `json:"blocked_by"`
	// Issue is set for items imported from a tracker issue (issue sync); additive.
	Issue *IssueLink `json:"issue,omitempty"`
}

// Backlog errors the core maps to HTTP statuses.
var (
	ErrBacklogCycle   = errors.New("dependency cycle")
	ErrBacklogProject = errors.New("dependency is in another project")
	ErrBacklogState   = errors.New("backlog item is not in a state that allows this")
)

// ClaimError says why a claim was refused. Code: conflict (state clash: lost race, blocked, paused, held),
// forbidden (not addressed to / no access), bad (not a usable Purrvisor).
type ClaimError struct{ Code, Msg string }

func (e *ClaimError) Error() string { return e.Msg }

const backlogCols = `id,project_id,title,text,intent,COALESCE(assignee_agent_id,''),priority,rank,labels,status,COALESCE(claimed_by,''),COALESCE(work_item_id,''),created_by,created_at,claimed_at,done_at`

type queryer interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func scanBacklog(r interface{ Scan(...any) error }) (BacklogItem, error) {
	var b BacklogItem
	var labels string
	err := r.Scan(&b.ID, &b.ProjectID, &b.Title, &b.Text, &b.Intent, &b.AssigneeAgentID, &b.Priority, &b.Rank, &labels, &b.Status, &b.ClaimedBy, &b.WorkItemID, &b.CreatedBy, &b.CreatedAt, &b.ClaimedAt, &b.DoneAt)
	if json.Unmarshal([]byte(labels), &b.Labels) != nil || b.Labels == nil {
		b.Labels = []string{}
	}
	b.DependsOn, b.BlockedBy = []string{}, []string{}
	return b, err
}

// fillDeps sets DependsOn, Blocked and BlockedBy of the items (all of one scope given by `where` on item i).
func fillDeps(ctx context.Context, q queryer, items []BacklogItem, where string, args ...any) error {
	rows, err := q.QueryContext(ctx, `SELECT d.item_id, d.depends_on_id, x.status FROM backlog_dep d
		JOIN backlog_item x ON x.id=d.depends_on_id JOIN backlog_item i ON i.id=d.item_id WHERE `+where+` ORDER BY d.depends_on_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	idx := map[string]int{}
	for i := range items {
		idx[items[i].ID] = i
	}
	for rows.Next() {
		var item, dep, st string
		if err := rows.Scan(&item, &dep, &st); err != nil {
			return err
		}
		if i, ok := idx[item]; ok {
			items[i].DependsOn = append(items[i].DependsOn, dep)
			if st != "done" {
				items[i].BlockedBy = append(items[i].BlockedBy, dep)
			}
		}
	}
	for i := range items {
		items[i].Blocked = items[i].Status == "open" && len(items[i].BlockedBy) > 0
	}
	return rows.Err()
}

func getBacklog(ctx context.Context, q queryer, id string) (BacklogItem, error) {
	b, err := scanBacklog(q.QueryRowContext(ctx, `SELECT `+backlogCols+` FROM backlog_item WHERE id=?`, id))
	if err != nil {
		return b, notFound(err)
	}
	items := []BacklogItem{b}
	if err := fillDeps(ctx, q, items, `d.item_id=?`, id); err != nil {
		return b, err
	}
	if l, ok, err := issueLinkOfItem(ctx, q, id); err != nil {
		return b, err
	} else if ok {
		items[0].Issue = &l
	}
	return items[0], nil
}

func (db *DB) GetBacklog(ctx context.Context, id string) (BacklogItem, error) {
	return getBacklog(ctx, db, id)
}

// BacklogByWork finds the backlog item linked to a work item (false when it is not from the backlog).
// BacklogOfWork is the authoritative backlog link of a work item (read from backlog_item, never from the editable
// source_ref). found=false with a nil error means the item does not come from the backlog; an error is a failed
// lookup and must be treated as "unknown" by callers that gate on it.
func (db *DB) BacklogOfWork(ctx context.Context, workID string) (it BacklogItem, found bool, err error) {
	var id string
	switch err := db.QueryRowContext(ctx, `SELECT id FROM backlog_item WHERE work_item_id=?`, workID).Scan(&id); {
	case errors.Is(err, sql.ErrNoRows):
		return it, false, nil
	case err != nil:
		return it, false, err
	}
	if it, err = getBacklog(ctx, db, id); err != nil {
		return it, false, err
	}
	return it, true, nil
}

// ProjectName returns the name of a project ("" when unknown).
func (db *DB) ProjectName(ctx context.Context, id string) string {
	var n string
	db.QueryRowContext(ctx, `SELECT name FROM project WHERE id=?`, id).Scan(&n)
	return n
}

func (db *DB) BacklogByWork(ctx context.Context, workID string) (BacklogItem, bool) {
	var id string
	if db.QueryRowContext(ctx, `SELECT id FROM backlog_item WHERE work_item_id=?`, workID).Scan(&id) != nil {
		return BacklogItem{}, false
	}
	b, err := getBacklog(ctx, db, id)
	return b, err == nil
}

// ListBacklog returns open and claimed items (priority desc, then rank, then oldest first) followed by up to `history` finished ones
// (done / cancelled, newest first). statuses, when set, restricts to those statuses and history is ignored.
func (db *DB) ListBacklog(ctx context.Context, projectID string, statuses []string, history int) ([]BacklogItem, error) {
	var items []BacklogItem
	collect := func(q string, args ...any) error {
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			b, err := scanBacklog(rows)
			if err != nil {
				return err
			}
			items = append(items, b)
		}
		return rows.Err()
	}
	if len(statuses) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",")
		args := []any{projectID}
		for _, s := range statuses {
			args = append(args, s)
		}
		if err := collect(`SELECT `+backlogCols+` FROM backlog_item WHERE project_id=? AND status IN (`+ph+`) ORDER BY (status IN ('open','claimed')) DESC, priority DESC, rank, created_at, id`, args...); err != nil {
			return nil, err
		}
	} else {
		if err := collect(`SELECT `+backlogCols+` FROM backlog_item WHERE project_id=? AND status IN ('open','claimed') ORDER BY priority DESC, rank, created_at, id`, projectID); err != nil {
			return nil, err
		}
		if history > 0 {
			if err := collect(`SELECT `+backlogCols+` FROM backlog_item WHERE project_id=? AND status IN ('done','cancelled') ORDER BY MAX(done_at,created_at) DESC, id DESC LIMIT ?`, projectID, history); err != nil {
				return nil, err
			}
		}
	}
	if items == nil {
		items = []BacklogItem{}
		return items, nil
	}
	if err := fillDeps(ctx, db, items, `i.project_id=?`, projectID); err != nil {
		return nil, err
	}
	if links, err := db.ListIssueLinks(ctx, projectID); err == nil && len(links) > 0 {
		byItem := map[string]IssueLink{}
		for _, l := range links {
			if l.BacklogItemID != "" {
				byItem[l.BacklogItemID] = l
			}
		}
		for i := range items {
			if l, ok := byItem[items[i].ID]; ok {
				items[i].Issue = &l
			}
		}
	}
	return items, nil
}

// AddBacklog inserts an open item with its dependencies (same project; a new item cannot close a cycle).
func (db *DB) AddBacklog(ctx context.Context, b BacklogItem) (BacklogItem, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return b, err
	}
	defer tx.Rollback()
	b.ID, b.CreatedAt, b.Status = NewID(), Now(), "open"
	labels, _ := json.Marshal(nonNil(b.Labels))
	if _, err := tx.ExecContext(ctx, `INSERT INTO backlog_item(id,project_id,title,text,intent,assignee_agent_id,priority,labels,status,created_by,created_at) VALUES(?,?,?,?,?,?,?,?,'open',?,?)`,
		b.ID, b.ProjectID, b.Title, b.Text, b.Intent, nullStr(b.AssigneeAgentID), b.Priority, string(labels), b.CreatedBy, b.CreatedAt); err != nil {
		return b, err
	}
	for _, d := range b.DependsOn {
		if err := addDepTx(ctx, tx, b.ID, d); err != nil {
			return b, err
		}
	}
	b, err = getBacklog(ctx, tx, b.ID)
	if err != nil {
		return b, err
	}
	return b, tx.Commit()
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// UpdateBacklog applies fn to the item and saves the editable fields, compare-and-set on the status read first.
func (db *DB) UpdateBacklog(ctx context.Context, id string, fn func(*BacklogItem) error) (BacklogItem, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return BacklogItem{}, err
	}
	defer tx.Rollback()
	b, err := getBacklog(ctx, tx, id)
	if err != nil {
		return b, err
	}
	prev := b.Status
	if err := fn(&b); err != nil {
		return b, err
	}
	if b.Status == "done" && prev != "done" {
		b.DoneAt = Now()
	}
	labels, _ := json.Marshal(nonNil(b.Labels))
	res, err := tx.ExecContext(ctx, `UPDATE backlog_item SET title=?,text=?,intent=?,assignee_agent_id=?,priority=?,labels=?,status=?,done_at=? WHERE id=? AND status=?`,
		b.Title, b.Text, b.Intent, nullStr(b.AssigneeAgentID), b.Priority, string(labels), b.Status, b.DoneAt, id, prev)
	if err != nil {
		return b, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return b, ErrBacklogState
	}
	if b, err = getBacklog(ctx, tx, id); err != nil {
		return b, err
	}
	return b, tx.Commit()
}

// BacklogReleaseReason is the blocked_reason of a work item whose backlog item was released.
const BacklogReleaseReason = "released: the backlog item went back to the backlog"

// releaseTx cancels the work item of a claimed backlog item inside tx, WITHOUT the queue hold; the backlog_work_cancelled
// trigger returns the item to open (same priority, deps, addressee). Returns the work item as it was before.
func releaseTx(ctx context.Context, tx *sql.Tx, it BacklogItem) (WorkItem, error) {
	if it.Status != "claimed" || it.WorkItemID == "" {
		return WorkItem{}, ErrBacklogState
	}
	w, err := getWork(ctx, tx, it.WorkItemID)
	if err != nil {
		return w, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE work_item SET state='cancelled', blocked_reason=?, completed_at=? WHERE id=? AND state IN ('queued','active','waiting','saved')`,
		BacklogReleaseReason, Now(), w.ID)
	if err != nil {
		return w, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return w, ErrBacklogState
	}
	var st string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM backlog_item WHERE id=?`, it.ID).Scan(&st); err != nil {
		return w, err
	}
	if st != "open" { // the trigger keeps the two in step; anything else is a bug, not a state to commit
		return w, fmt.Errorf("backlog item %s is %s after its work item was cancelled", it.ID, st)
	}
	return w, nil
}

// ReleaseBacklog returns a claimed item to open in ONE transaction: its work item is cancelled without the queue hold
// (the trigger reopens the item) and intent, when set, moves it to another column in the same step. ErrBacklogState
// for an item that is not claimed. prev is the work item as it was before the release (its state tells whether it
// was active).
func (db *DB) ReleaseBacklog(ctx context.Context, id string, intent *string) (it BacklogItem, prev WorkItem, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return it, prev, err
	}
	defer tx.Rollback()
	if it, err = getBacklog(ctx, tx, id); err != nil {
		return it, prev, err
	}
	if prev, err = releaseTx(ctx, tx, it); err != nil {
		return it, prev, err
	}
	if intent != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE backlog_item SET intent=? WHERE id=? AND status='open'`, *intent, id); err != nil {
			return it, prev, err
		}
	}
	if it, err = getBacklog(ctx, tx, id); err != nil {
		return it, prev, err
	}
	return it, prev, tx.Commit()
}

// MoveBacklog places an open item immediately before or after another open item of the same project, in ONE
// transaction: it adopts the anchor's priority (order is priority, then rank) and the ranks of that priority tier are
// renumbered, so the result is exact however many items tie. intent, when set, is changed in the same step (a move to
// another board column). With no anchor only the intent changes. The anchor may not be claimed or done; the item
// itself may be claimed only with release set (a drag back into an open column): its work item is then cancelled
// without the queue hold in the same transaction (see ReleaseBacklog) and prev is that work item as it was.
func (db *DB) MoveBacklog(ctx context.Context, id, before, after string, intent *string, release bool) (it BacklogItem, prev WorkItem, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return BacklogItem{}, prev, err
	}
	defer tx.Rollback()
	it, err = getBacklog(ctx, tx, id)
	if err != nil {
		return it, prev, err
	}
	if it.Status == "claimed" && release {
		if prev, err = releaseTx(ctx, tx, it); err != nil {
			return it, prev, err
		}
		it.Status = "open"
	}
	if it.Status != "open" {
		return it, prev, ErrBacklogState
	}
	anchor, below := before, false
	if after != "" {
		anchor, below = after, true
	}
	prio := it.Priority
	if anchor != "" {
		a, err := getBacklog(ctx, tx, anchor)
		if err != nil {
			return it, prev, err
		}
		if a.ProjectID != it.ProjectID {
			return it, prev, ErrBacklogProject
		}
		if a.Status != "open" || a.ID == it.ID {
			return it, prev, ErrBacklogState
		}
		prio = a.Priority
		rows, err := tx.QueryContext(ctx, `SELECT id FROM backlog_item WHERE project_id=? AND status='open' AND priority=? AND id<>? ORDER BY rank, created_at, id`, it.ProjectID, prio, id)
		if err != nil {
			return it, prev, err
		}
		var ids []string
		for rows.Next() {
			var x string
			if err := rows.Scan(&x); err != nil {
				rows.Close()
				return it, prev, err
			}
			ids = append(ids, x)
		}
		rows.Close()
		at := 0
		for i, x := range ids {
			if x == anchor {
				at = i
				if below {
					at = i + 1
				}
			}
		}
		ids = append(ids[:at], append([]string{id}, ids[at:]...)...)
		for i, x := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE backlog_item SET rank=? WHERE id=?`, i+1, x); err != nil {
				return it, prev, err
			}
		}
	}
	in := it.Intent
	if intent != nil {
		in = *intent
	}
	res, err := tx.ExecContext(ctx, `UPDATE backlog_item SET intent=?, priority=? WHERE id=? AND status='open'`, in, prio, id)
	if err != nil {
		return it, prev, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return it, prev, ErrBacklogState
	}
	if it, err = getBacklog(ctx, tx, id); err != nil {
		return it, prev, err
	}
	return it, prev, tx.Commit()
}

// DeleteBacklog removes a non-claimed item (its dependency edges go with it, which frees its dependents).
func (db *DB) DeleteBacklog(ctx context.Context, id string) error {
	res, err := db.ExecContext(ctx, `DELETE FROM backlog_item WHERE id=? AND status<>'claimed'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrBacklogState
	}
	return nil
}

func addDepTx(ctx context.Context, tx *sql.Tx, item, dep string) error {
	var p1, p2, st string
	if err := tx.QueryRowContext(ctx, `SELECT project_id,status FROM backlog_item WHERE id=?`, item).Scan(&p1, &st); err != nil {
		return notFound(err)
	}
	if st == "claimed" || st == "done" { // it already runs or finished: a new dependency would be silently ignored
		return ErrBacklogState
	}
	if err := tx.QueryRowContext(ctx, `SELECT project_id FROM backlog_item WHERE id=?`, dep).Scan(&p2); err != nil {
		return notFound(err)
	}
	if p1 != p2 {
		return ErrBacklogProject
	}
	if item == dep {
		return fmt.Errorf("%w: an item cannot depend on itself", ErrBacklogCycle)
	}
	// the new edge item -> dep closes a cycle when dep already (transitively) depends on item
	var hit int
	err := tx.QueryRowContext(ctx, `WITH RECURSIVE r(id) AS (SELECT ? UNION SELECT d.depends_on_id FROM backlog_dep d JOIN r ON d.item_id=r.id) SELECT 1 FROM r WHERE id=? LIMIT 1`, dep, item).Scan(&hit)
	if err == nil {
		return ErrBacklogCycle
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO backlog_dep(item_id,depends_on_id) VALUES(?,?)`, item, dep)
	return err
}

func (db *DB) AddBacklogDep(ctx context.Context, item, dep string) (BacklogItem, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return BacklogItem{}, err
	}
	defer tx.Rollback()
	if err := addDepTx(ctx, tx, item, dep); err != nil {
		return BacklogItem{}, err
	}
	b, err := getBacklog(ctx, tx, item)
	if err != nil {
		return b, err
	}
	return b, tx.Commit()
}

func (db *DB) RemoveBacklogDep(ctx context.Context, item, dep string) (BacklogItem, error) {
	if _, err := db.ExecContext(ctx, `DELETE FROM backlog_dep WHERE item_id=? AND depends_on_id=?`, item, dep); err != nil {
		return BacklogItem{}, err
	}
	return db.GetBacklog(ctx, item)
}

// AgentHasProject: the agent works in the project or has it in its access set.
func agentHasProject(ctx context.Context, q queryer, agentID, projectID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent a WHERE a.id=?1 AND (a.project_id=?2 OR EXISTS (SELECT 1 FROM agent_project p WHERE p.agent_id=a.id AND p.project_id=?2))`, agentID, projectID).Scan(&n)
	return n > 0, err
}

func (db *DB) AgentHasProject(ctx context.Context, agentID, projectID string) (bool, error) {
	return agentHasProject(ctx, db, agentID, projectID)
}

const unmetDep = `EXISTS (SELECT 1 FROM backlog_dep d JOIN backlog_item x ON x.id=d.depends_on_id WHERE d.item_id=i.id AND x.status<>'done')`

// ClaimBacklog atomically moves an open item into the claimer's work queue, in ONE transaction: eligibility is judged
// in it (access, addressee, pause/hold, unmet dependencies) and the conditional UPDATE ... WHERE status='open' is the
// compare-and-set, so competing claims leave exactly one winner and the losers create nothing.
func (db *DB) ClaimBacklog(ctx context.Context, itemID, agentID string, selfAsk bool) (BacklogItem, WorkItem, error) {
	var zw WorkItem
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return BacklogItem{}, zw, err
	}
	defer tx.Rollback()
	var kind, name string
	var ended int64
	if err := tx.QueryRowContext(ctx, `SELECT kind,name,COALESCE(ended_at,0) FROM agent WHERE id=?`, agentID).Scan(&kind, &name, &ended); err != nil {
		return BacklogItem{}, zw, notFound(err)
	}
	if kind != "purrvisor" {
		return BacklogItem{}, zw, &ClaimError{"bad", "only a Purrvisor can claim backlog items"}
	}
	if ended != 0 {
		return BacklogItem{}, zw, &ClaimError{"bad", name + " is archived"}
	}
	it, err := getBacklog(ctx, tx, itemID)
	if err != nil {
		return it, zw, err
	}
	if ok, err := agentHasProject(ctx, tx, agentID, it.ProjectID); err != nil {
		return it, zw, err
	} else if !ok {
		return it, zw, &ClaimError{"forbidden", name + " has no access to this project"}
	}
	if it.AssigneeAgentID != "" && it.AssigneeAgentID != agentID {
		return it, zw, &ClaimError{"forbidden", "this item is addressed to another Purrvisor"}
	}
	if it.Status != "open" {
		msg := "the item is " + it.Status
		if it.Status == "claimed" {
			var by string
			tx.QueryRowContext(ctx, `SELECT name FROM agent WHERE id=?`, it.ClaimedBy).Scan(&by)
			msg = "already claimed by " + firstNonEmpty(by, it.ClaimedBy)
		}
		return it, zw, &ClaimError{"conflict", msg}
	}
	if len(it.BlockedBy) > 0 {
		return it, zw, &ClaimError{"conflict", "blocked by unfinished dependencies: " + strings.Join(it.BlockedBy, ", ")}
	}
	if it.AssigneeAgentID == "" { // an item named for the claimer may be taken while busy; "Anyone" work needs a free Purrvisor
		if why, err := agentOccupied(ctx, tx, agentID, selfAsk); err != nil {
			return it, zw, err
		} else if why != "" {
			return it, zw, &ClaimError{"conflict", name + " " + why + ": not available for Anyone items"}
		}
	}
	var paused, hold int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT paused FROM work_queue WHERE agent_id=?1),0), COALESCE((SELECT hold FROM work_queue WHERE agent_id=?1),0)`, agentID).Scan(&paused, &hold); err != nil {
		return it, zw, err
	}
	if paused != 0 {
		return it, zw, &ClaimError{"conflict", "your work queue is paused"}
	}
	if hold != 0 {
		return it, zw, &ClaimError{"conflict", "your work queue is on hold (an item was cancelled): start the next one or resume first"}
	}
	var pname string
	tx.QueryRowContext(ctx, `SELECT name FROM project WHERE id=?`, it.ProjectID).Scan(&pname)
	refMap := map[string]any{"kind": "backlog", "id": it.ID, "project_id": it.ProjectID, "project_name": pname}
	if l, ok, err := issueLinkOfItem(ctx, tx, it.ID); err == nil && ok {
		refMap["issue"] = map[string]any{"provider": l.Provider, "host": l.Host, "repo": l.Repo, "number": l.Number, "url": l.URL}
	}
	ref, _ := json.Marshal(refMap)
	w := WorkItem{ID: NewID(), AgentID: agentID, Text: BacklogWorkText(it.Title, it.Text), Intent: it.Intent, State: "queued", SourceRef: ref}
	now := Now()
	res, err := tx.ExecContext(ctx, `UPDATE backlog_item AS i SET status='claimed', claimed_by=?, work_item_id=?, claimed_at=? WHERE i.id=? AND i.status='open' AND (i.assignee_agent_id IS NULL OR i.assignee_agent_id=?) AND NOT `+unmetDep,
		agentID, w.ID, now, itemID, agentID)
	if err != nil {
		return it, zw, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return it, zw, &ClaimError{"conflict", "the item was taken or changed meanwhile"}
	}
	if w, err = addWorkTx(ctx, tx, w, "back"); err != nil {
		return it, zw, err
	}
	if it, err = getBacklog(ctx, tx, itemID); err != nil {
		return it, zw, err
	}
	return it, w, tx.Commit()
}

// BacklogWorkText is the text of the work item a claim creates: the title, a blank line, then the text. The title
// alone when the text is empty; the text alone when it already starts with the title (a title derived from the
// text's first line is not repeated).
func BacklogWorkText(title, text string) string {
	t := strings.TrimSpace(text)
	switch {
	case t == "":
		return title
	case title == "" || strings.HasPrefix(t, title):
		return text
	}
	return title + "\n\n" + text
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// NextBacklog suggests the highest-priority open, unblocked item the agent may claim in the projects it can access.
func (db *DB) NextBacklog(ctx context.Context, agentID string, anyoneOK bool) (BacklogItem, bool, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT i.id FROM backlog_item i WHERE i.status='open' AND ((i.assignee_agent_id IS NULL AND ?2) OR i.assignee_agent_id=?1)
		AND (i.project_id IN (SELECT project_id FROM agent_project WHERE agent_id=?1) OR i.project_id IN (SELECT project_id FROM agent WHERE id=?1 AND project_id IS NOT NULL))
		AND NOT `+unmetDep+` ORDER BY i.priority DESC, i.rank, i.created_at, i.id LIMIT 1`, agentID, anyoneOK).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return BacklogItem{}, false, nil
	}
	if err != nil {
		return BacklogItem{}, false, err
	}
	b, err := db.GetBacklog(ctx, id)
	return b, err == nil, err
}

// agentHasOpenTasks: the agent is occupied by background tasks: any running task, or a heavy task that is queued
// (waiting for a heavy slot, migration 0030). One EXISTS, so it is counted once per agent however many tasks match.
func agentHasOpenTasks(ctx context.Context, q queryer, agentID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM task WHERE agent_id=? AND (state='running' OR (heavy=1 AND state IN ('queued','running'))))`, agentID).Scan(&n)
	return n > 0, err
}

func (db *DB) AgentHasOpenTasks(ctx context.Context, agentID string) (bool, error) {
	return agentHasOpenTasks(ctx, db, agentID)
}

// agentOccupied says why a Purrvisor does not count as available for "Anyone" work ("" = available): its status is
// working or waiting (busy outside the work queue, e.g. chatting). ignoreStatus, set when the Purrvisor itself asks
// (MCP), skips ONLY "working" (the asking turn is what makes it so), never "waiting". It also counts as occupied with an active or queued personal work item (explicitly
// queued personal work always goes first), or it has open background tasks. Access and pause/hold are separate checks.
func agentOccupied(ctx context.Context, q queryer, agentID string, ignoreStatus bool) (string, error) {
	var status string
	if err := q.QueryRowContext(ctx, `SELECT status FROM agent WHERE id=?`, agentID).Scan(&status); err != nil {
		return "", notFound(err)
	}
	// a self-asking Purrvisor (MCP) is "working" because of the asking turn itself; waiting is never skipped
	if status == "waiting" || status == "working" && !ignoreStatus {
		return "is busy outside its work queue (status " + status + ")", nil
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_item WHERE agent_id=? AND intent<>'note' AND state IN ('active','queued')`, agentID).Scan(&n); err != nil {
		return "", err
	}
	if n > 0 {
		return "has active or queued personal work, which goes first", nil
	}
	if open, err := agentHasOpenTasks(ctx, q, agentID); err != nil {
		return "", err
	} else if open {
		return "has running or queued heavy background tasks", nil
	}
	return "", nil
}

// AgentOccupied is the exported form of agentOccupied.
func (db *DB) AgentOccupied(ctx context.Context, agentID string, ignoreStatus bool) (string, error) {
	return agentOccupied(ctx, db, agentID, ignoreStatus)
}
