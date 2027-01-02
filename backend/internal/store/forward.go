package store

import (
	"context"
	"database/sql"
	"errors"
)

// ForwardRequest is a write another node forwarded to this one (table forward_request, mesh slice F2). Status 0 =
// running, or interrupted by a restart (outcome unknown). Response is nil when the answer was over the stored cap,
// or once it was dropped after 24 h.
type ForwardRequest struct {
	FromNode      string
	ID            string
	CallerKind    string
	CallerSubject string
	Method        string
	Path          string
	BodySHA256    string
	Status        int
	ContentType   string
	Response      []byte
	CreatedAt     int64
}

// BeginForward records a forwarded request as running. When (from_node, id) exists already it inserts nothing and
// returns the stored row (inserted = false): the caller replays or refuses it.
func (db *DB) BeginForward(ctx context.Context, f ForwardRequest) (stored ForwardRequest, inserted bool, err error) {
	r, err := db.ExecContext(ctx, `INSERT INTO forward_request(from_node,id,caller_kind,caller_subject,method,path,body_sha256,status,created_at)
		VALUES(?,?,?,?,?,?,?,0,?) ON CONFLICT(from_node,id) DO NOTHING`,
		f.FromNode, f.ID, f.CallerKind, f.CallerSubject, f.Method, f.Path, f.BodySHA256, f.CreatedAt)
	if err != nil {
		return ForwardRequest{}, false, err
	}
	if n, _ := r.RowsAffected(); n == 1 {
		return f, true, nil
	}
	stored, err = db.GetForward(ctx, f.FromNode, f.ID)
	return stored, false, err
}

// GetForward reads one forwarded request (ErrNotFound when absent).
func (db *DB) GetForward(ctx context.Context, fromNode, id string) (ForwardRequest, error) {
	var f ForwardRequest
	err := db.QueryRowContext(ctx, `SELECT from_node,id,caller_kind,caller_subject,method,path,body_sha256,status,content_type,response,created_at
		FROM forward_request WHERE from_node=? AND id=?`, fromNode, id).
		Scan(&f.FromNode, &f.ID, &f.CallerKind, &f.CallerSubject, &f.Method, &f.Path, &f.BodySHA256, &f.Status, &f.ContentType, &f.Response, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, err
}

// FinishForward stores a forwarded request's answer (response nil = status only).
func (db *DB) FinishForward(ctx context.Context, fromNode, id string, status int, contentType string, response []byte) error {
	_, err := db.ExecContext(ctx, `UPDATE forward_request SET status=?,content_type=?,response=? WHERE from_node=? AND id=?`,
		status, contentType, response, fromNode, id)
	return err
}

// DropRunningForward deletes a forwarded request that is still running (status 0); a finished one stays.
func (db *DB) DropRunningForward(ctx context.Context, fromNode, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM forward_request WHERE from_node=? AND id=? AND status=0`, fromNode, id)
	return err
}

// PruneForwards drops the stored answers of requests older than dropResponse and the rows older than dropRow.
func (db *DB) PruneForwards(ctx context.Context, dropResponse, dropRow int64) error {
	if _, err := db.ExecContext(ctx, `UPDATE forward_request SET response=NULL,content_type='' WHERE created_at<? AND response IS NOT NULL`, dropResponse); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM forward_request WHERE created_at<?`, dropRow)
	return err
}
