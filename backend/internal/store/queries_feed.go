package store

import (
	"context"
	"encoding/json"
)

// ---------- feed ----------

const feedSelect = `SELECT f.id,f.agent_id,a.name,a.avatar_seed,f.kind,f.title,COALESCE(f.body,''),COALESCE(f.options,'[]'),COALESCE(f.diff_ref,'null'),f.state,COALESCE(f.answer,''),f.created_at,COALESCE(f.resolved_at,0)
	FROM feed_item f JOIN agent a ON a.id=f.agent_id`

func (db *DB) CreateFeedItem(ctx context.Context, f FeedItem) (FeedItem, error) {
	f.ID = NewID()
	f.CreatedAt = Now()
	f.State = "open"
	if f.Kind == "" {
		f.Kind = "message"
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return f, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO feed_item(id,agent_id,kind,title,body,options,diff_ref,state,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		f.ID, f.AgentID, f.Kind, f.Title, nullStr(f.Body), string(rawOr(f.Options, "[]")), nullDiff(f.DiffRef), f.State, f.CreatedAt)
	if err != nil {
		return f, err
	}
	for _, aid := range f.Attachments {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO feed_attachment(feed_item_id,attachment_id) VALUES(?,?)`, f.ID, aid); err != nil {
			return f, err
		}
	}
	if err := tx.Commit(); err != nil {
		return f, err
	}
	return db.GetFeedItem(ctx, f.ID)
}

func nullDiff(b json.RawMessage) any {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return string(b)
}

func scanFeed(r interface{ Scan(...any) error }) (FeedItem, error) {
	var f FeedItem
	var opt, diff string
	err := r.Scan(&f.ID, &f.AgentID, &f.AgentName, &f.AvatarSeed, &f.Kind, &f.Title, &f.Body, &opt, &diff, &f.State, &f.Answer, &f.CreatedAt, &f.ResolvedAt)
	f.Options, f.DiffRef = json.RawMessage(opt), json.RawMessage(diff)
	f.Attachments = []string{}
	return f, err
}

func (db *DB) feedAttachments(ctx context.Context, id string) []string {
	rows, err := db.QueryContext(ctx, `SELECT attachment_id FROM feed_attachment WHERE feed_item_id=?`, id)
	out := []string{}
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		rows.Scan(&a)
		out = append(out, a)
	}
	return out
}

func (db *DB) GetFeedItem(ctx context.Context, id string) (FeedItem, error) {
	f, err := scanFeed(db.QueryRowContext(ctx, feedSelect+` WHERE f.id=?`, id))
	if err != nil {
		return f, notFound(err)
	}
	f.Attachments = db.feedAttachments(ctx, id)
	return f, nil
}

func (db *DB) ListFeed(ctx context.Context, state string) ([]FeedItem, error) {
	q := feedSelect
	var args []any
	if state != "" {
		q += ` WHERE f.state=?`
		args = append(args, state)
	}
	q += ` ORDER BY f.created_at DESC`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []FeedItem{}
	for rows.Next() {
		f, err := scanFeed(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, f)
	}
	rows.Close()
	for i := range out {
		out[i].Attachments = db.feedAttachments(ctx, out[i].ID)
	}
	return out, nil
}

func (db *DB) ResolveFeed(ctx context.Context, id, state, answer string) error {
	res, err := db.ExecContext(ctx, `UPDATE feed_item SET state=?,answer=?,resolved_at=? WHERE id=? AND state='open'`, state, nullStr(answer), Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
