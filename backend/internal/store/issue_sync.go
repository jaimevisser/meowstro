package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// IssueSync is a project's issue-sync configuration and last-run state (docs/data-model.md "Issue sync").
type IssueSync struct {
	ProjectID      string
	Enabled        bool
	Label          string
	State          string
	Assignee       string
	CommentBack    bool
	ETag           string
	LastRun        int64
	LastOK         int64
	LastError      string
	GateMode       string
	AllowLabelOnly bool
	Truncated      bool
	WritebackError string
}

// IssueLink ties a tracker issue to the backlog item made from it (UNIQUE per project, provider, host, repo, number).
type IssueLink struct {
	ID            string `json:"-"`
	ProjectID     string `json:"-"`
	Provider      string `json:"provider"`
	Host          string `json:"host"`
	Repo          string `json:"repo"`
	Number        int64  `json:"number"`
	URL           string `json:"url"`
	Title         string `json:"-"`
	BacklogItemID string `json:"-"`
	State         string `json:"state"` // imported | skipped | closed
	RemoteUpdated string `json:"-"`
	ContentHash   string `json:"-"`
	GateActor     string `json:"-"`
	Note          string `json:"note,omitempty"`
}

const issueSyncCols = `project_id,enabled,label,state,assignee,comment_back,etag,last_run,last_ok,last_error,gate_mode,allow_label_only,truncated,writeback_error`

// GetIssueSync returns the configuration; a project without a row has the defaults (disabled, label "meowstro").
func (db *DB) GetIssueSync(ctx context.Context, projectID string) (IssueSync, error) {
	s := IssueSync{ProjectID: projectID, Label: "meowstro", State: "open"}
	var en, cb, alo, tr int
	err := db.QueryRowContext(ctx, `SELECT `+issueSyncCols+` FROM issue_sync WHERE project_id=?`, projectID).
		Scan(&s.ProjectID, &en, &s.Label, &s.State, &s.Assignee, &cb, &s.ETag, &s.LastRun, &s.LastOK, &s.LastError, &s.GateMode, &alo, &tr, &s.WritebackError)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	s.Enabled, s.CommentBack, s.AllowLabelOnly, s.Truncated = en != 0, cb != 0, alo != 0, tr != 0
	return s, err
}

// PutIssueSync stores the whole row.
func (db *DB) PutIssueSync(ctx context.Context, s IssueSync) error {
	_, err := db.ExecContext(ctx, `INSERT INTO issue_sync(`+issueSyncCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(project_id) DO UPDATE SET enabled=excluded.enabled,label=excluded.label,state=excluded.state,assignee=excluded.assignee,comment_back=excluded.comment_back,
		etag=excluded.etag,last_run=excluded.last_run,last_ok=excluded.last_ok,last_error=excluded.last_error,gate_mode=excluded.gate_mode,allow_label_only=excluded.allow_label_only,truncated=excluded.truncated,writeback_error=excluded.writeback_error`,
		s.ProjectID, b2i(s.Enabled), s.Label, s.State, s.Assignee, b2i(s.CommentBack), s.ETag, s.LastRun, s.LastOK, s.LastError, s.GateMode, b2i(s.AllowLabelOnly), b2i(s.Truncated), s.WritebackError)
	return err
}

// EnabledIssueSyncs lists the projects whose sync is switched on.
func (db *DB) EnabledIssueSyncs(ctx context.Context) ([]IssueSync, error) {
	rows, err := db.QueryContext(ctx, `SELECT project_id FROM issue_sync WHERE enabled=1`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	var out []IssueSync
	for _, id := range ids {
		s, err := db.GetIssueSync(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

const issueLinkCols = `id,project_id,provider,host,repo,number,url,title,COALESCE(backlog_item_id,''),state,remote_updated,content_hash,gate_actor,note`

const issueLinkInsCols = `id,project_id,provider,host,repo,number,url,title,backlog_item_id,state,remote_updated,content_hash,gate_actor,note`

func scanLink(r interface{ Scan(...any) error }) (IssueLink, error) {
	var l IssueLink
	err := r.Scan(&l.ID, &l.ProjectID, &l.Provider, &l.Host, &l.Repo, &l.Number, &l.URL, &l.Title, &l.BacklogItemID, &l.State, &l.RemoteUpdated, &l.ContentHash, &l.GateActor, &l.Note)
	return l, err
}

// GetIssueLink finds the link of an issue; found=false when it was never seen.
func (db *DB) GetIssueLink(ctx context.Context, projectID, provider, host, repo string, number int64) (IssueLink, bool, error) {
	l, err := scanLink(db.QueryRowContext(ctx, `SELECT `+issueLinkCols+` FROM issue_link WHERE project_id=? AND provider=? AND host=? AND repo=? AND number=?`, projectID, provider, host, repo, number))
	if errors.Is(err, sql.ErrNoRows) {
		return l, false, nil
	}
	return l, err == nil, err
}

// IssueLinkOfItem is the link of a backlog item (found=false for items not made from an issue).
func (db *DB) IssueLinkOfItem(ctx context.Context, itemID string) (IssueLink, bool, error) {
	return issueLinkOfItem(ctx, db, itemID)
}

func issueLinkOfItem(ctx context.Context, q queryer, itemID string) (IssueLink, bool, error) {
	l, err := scanLink(q.QueryRowContext(ctx, `SELECT `+issueLinkCols+` FROM issue_link WHERE backlog_item_id=?`, itemID))
	if errors.Is(err, sql.ErrNoRows) {
		return l, false, nil
	}
	return l, err == nil, err
}

// ListIssueLinks lists a project's links.
func (db *DB) ListIssueLinks(ctx context.Context, projectID string) ([]IssueLink, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+issueLinkCols+` FROM issue_link WHERE project_id=? ORDER BY number`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IssueLink
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ErrIssueLinked: the issue already has a link (UNIQUE key): a concurrent run or a restart imported it first.
var ErrIssueLinked = errors.New("issue already linked")

// ImportIssue creates the backlog item and its link in one transaction.
func (db *DB) ImportIssue(ctx context.Context, l IssueLink, it BacklogItem) (IssueLink, BacklogItem, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return l, it, err
	}
	defer tx.Rollback()
	now := Now()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM issue_link WHERE project_id=? AND provider=? AND host=? AND repo=? AND number=?`, l.ProjectID, l.Provider, l.Host, l.Repo, l.Number).Scan(&n); err != nil {
		return l, it, err
	}
	if n > 0 {
		return l, it, ErrIssueLinked
	}
	it.ID, it.CreatedAt = NewID(), now
	labels, _ := jsonLabels(it.Labels)
	if _, err := tx.ExecContext(ctx, `INSERT INTO backlog_item(id,project_id,title,text,intent,priority,labels,status,created_by,created_at) VALUES(?,?,?,?,?,?,?,'open',?,?)`,
		it.ID, it.ProjectID, it.Title, it.Text, it.Intent, it.Priority, labels, it.CreatedBy, now); err != nil {
		return l, it, err
	}
	l.ID, l.BacklogItemID = NewID(), it.ID
	if _, err := tx.ExecContext(ctx, `INSERT INTO issue_link(`+issueLinkInsCols+`,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		l.ID, l.ProjectID, l.Provider, l.Host, l.Repo, l.Number, l.URL, l.Title, nullStr(l.BacklogItemID), l.State, l.RemoteUpdated, l.ContentHash, l.GateActor, l.Note, now, now); err != nil {
		return l, it, err
	}
	if it, err = getBacklog(ctx, tx, it.ID); err != nil {
		return l, it, err
	}
	return l, it, tx.Commit()
}

// RecordSkippedIssue remembers an issue that was not imported (the label was not set by a triager), so it is only
// re-examined when the issue changes.
func (db *DB) RecordSkippedIssue(ctx context.Context, l IssueLink) error {
	now := Now()
	_, err := db.ExecContext(ctx, `INSERT INTO issue_link(`+issueLinkInsCols+`,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,NULL,'skipped',?,?,?,?,?,?)
		ON CONFLICT(project_id,provider,host,repo,number) DO UPDATE SET state='skipped',remote_updated=excluded.remote_updated,content_hash=excluded.content_hash,gate_actor=excluded.gate_actor,title=excluded.title,updated_at=excluded.updated_at`,
		NewID(), l.ProjectID, l.Provider, l.Host, l.Repo, l.Number, l.URL, l.Title, l.RemoteUpdated, l.ContentHash, l.GateActor, l.Note, now, now)
	return err
}

// SaveIssueLink rewrites the mutable fields of a link.
func (db *DB) SaveIssueLink(ctx context.Context, l IssueLink) error {
	_, err := db.ExecContext(ctx, `UPDATE issue_link SET url=?,title=?,backlog_item_id=?,state=?,remote_updated=?,content_hash=?,gate_actor=?,note=?,updated_at=? WHERE id=?`,
		l.URL, l.Title, nullStr(l.BacklogItemID), l.State, l.RemoteUpdated, l.ContentHash, l.GateActor, l.Note, Now(), l.ID)
	return err
}

// EditOpenBacklogText sets the title and text of an item that is still open (an edit upstream); false when it is claimed or finished.
func (db *DB) EditOpenBacklogText(ctx context.Context, id, title, text string) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE backlog_item SET title=?,text=? WHERE id=? AND status='open'`, title, text, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// SetBacklogStatusIf moves an item between two statuses (open <-> cancelled) compare-and-set; false when it was not in
// `from`. The change is a claim log entry (cancel / reopen).
func (db *DB) SetBacklogStatusIf(ctx context.Context, id, from, to string) (bool, error) {
	kind, ok := userClaimKind[to]
	if !ok || from == "claimed" {
		return false, ErrBacklogState
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var st string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM backlog_item WHERE id=?`, id).Scan(&st); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if st != from {
		return false, nil
	}
	if _, err := appendClaimTx(ctx, tx, id, kind, "", ""); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// IssueLinkCounts counts a project's links by state.
func (db *DB) IssueLinkCounts(ctx context.Context, projectID string) (imported, skipped, closed int, err error) {
	rows, err := db.QueryContext(ctx, `SELECT state,COUNT(*) FROM issue_link WHERE project_id=? GROUP BY state`, projectID)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if err = rows.Scan(&st, &n); err != nil {
			return
		}
		switch st {
		case "imported":
			imported = n
		case "skipped":
			skipped = n
		case "closed":
			closed = n
		}
	}
	return imported, skipped, closed, rows.Err()
}

func jsonLabels(l []string) (string, error) {
	b, err := json.Marshal(nonNil(l))
	return string(b), err
}
