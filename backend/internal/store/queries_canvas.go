package store

import (
	"context"
	"encoding/json"
)

// ---------- canvas ----------

func (db *DB) CreateCanvasItem(ctx context.Context, c CanvasItem) (CanvasItem, error) {
	c.ID = NewID()
	_, err := db.ExecContext(ctx, `INSERT INTO canvas_item(id,project_id,type,x,y,w,h,z,data,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.ProjectID, c.Type, c.X, c.Y, c.W, c.H, c.Z, string(rawOr(c.Data, "{}")), Now(), Now())
	if len(c.Data) == 0 {
		c.Data = json.RawMessage("{}")
	}
	return c, err
}

func (db *DB) GetCanvasItem(ctx context.Context, id string) (CanvasItem, error) {
	var c CanvasItem
	var d string
	err := db.QueryRowContext(ctx, `SELECT id,project_id,type,x,y,w,h,z,data FROM canvas_item WHERE id=?`, id).Scan(&c.ID, &c.ProjectID, &c.Type, &c.X, &c.Y, &c.W, &c.H, &c.Z, &d)
	c.Data = json.RawMessage(d)
	return c, notFound(err)
}

func (db *DB) UpdateCanvasItem(ctx context.Context, id string, x, y, w, h *float64, z *int, data json.RawMessage) error {
	set := func(col string, v any) error {
		_, err := db.ExecContext(ctx, `UPDATE canvas_item SET `+col+`=?, updated_at=? WHERE id=?`, v, Now(), id)
		return err
	}
	for col, v := range map[string]*float64{"x": x, "y": y, "w": w, "h": h} {
		if v != nil {
			if err := set(col, *v); err != nil {
				return err
			}
		}
	}
	if z != nil {
		if err := set("z", *z); err != nil {
			return err
		}
	}
	if data != nil {
		if err := set("data", string(data)); err != nil {
			return err
		}
	}
	return nil
}

func (db *DB) DeleteCanvasItem(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM canvas_item WHERE id=?`, id)
	return err
}

func (db *DB) Canvas(ctx context.Context, projectID string) ([]CanvasItem, []CanvasEdge, error) {
	items := []CanvasItem{}
	rows, err := db.QueryContext(ctx, `SELECT id,project_id,type,x,y,w,h,z,data FROM canvas_item WHERE project_id=? ORDER BY z,created_at`, projectID)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var c CanvasItem
		var d string
		if err := rows.Scan(&c.ID, &c.ProjectID, &c.Type, &c.X, &c.Y, &c.W, &c.H, &c.Z, &d); err != nil {
			rows.Close()
			return nil, nil, err
		}
		c.Data = json.RawMessage(d)
		items = append(items, c)
	}
	rows.Close()
	edges := []CanvasEdge{}
	rows, err = db.QueryContext(ctx, `SELECT id,project_id,from_item,to_item,COALESCE(label,'') FROM canvas_edge WHERE project_id=?`, projectID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e CanvasEdge
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.From, &e.To, &e.Label); err != nil {
			return nil, nil, err
		}
		edges = append(edges, e)
	}
	return items, edges, rows.Err()
}

func (db *DB) CreateCanvasEdge(ctx context.Context, e CanvasEdge) (CanvasEdge, error) {
	e.ID = NewID()
	_, err := db.ExecContext(ctx, `INSERT INTO canvas_edge(id,project_id,from_item,to_item,label) VALUES(?,?,?,?,?)`, e.ID, e.ProjectID, e.From, e.To, nullStr(e.Label))
	return e, err
}

func (db *DB) DeleteCanvasEdge(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM canvas_edge WHERE id=?`, id)
	return err
}

func (db *DB) ProjectOfCanvasItem(ctx context.Context, id string) (string, error) {
	var p string
	err := db.QueryRowContext(ctx, `SELECT project_id FROM canvas_item WHERE id=?`, id).Scan(&p)
	return p, notFound(err)
}

func (db *DB) ProjectOfCanvasEdge(ctx context.Context, id string) (string, error) {
	var p string
	err := db.QueryRowContext(ctx, `SELECT project_id FROM canvas_edge WHERE id=?`, id).Scan(&p)
	return p, notFound(err)
}
