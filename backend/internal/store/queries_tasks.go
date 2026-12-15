package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// ---------- tasks ----------

func (db *DB) CreateTask(ctx context.Context, t Task) (Task, error) {
	t.ID = NewID()
	t.State = "running"
	t.StartedAt = Now()
	_, err := db.ExecContext(ctx, `INSERT INTO task(id,agent_id,name,command,cwd,state,wake_on,detached,started_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		t.ID, t.AgentID, t.Name, t.Command, t.Cwd, t.State, string(rawOr(t.WakeOn, `{"exit":true}`)), t.Detached, t.StartedAt)
	return t, err
}

func (db *DB) FinishTask(ctx context.Context, id, state string, exit *int) error {
	var code any
	if exit != nil {
		code = *exit
	}
	_, err := db.ExecContext(ctx, `UPDATE task SET state=?,exit_code=?,ended_at=? WHERE id=? AND state='running'`, state, code, Now(), id)
	return err
}

const taskCols = `id,agent_id,name,command,cwd,state,exit_code,wake_on,detached,started_at,COALESCE(ended_at,0)`

func scanTask(r interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var code sql.NullInt64
	var wake string
	err := r.Scan(&t.ID, &t.AgentID, &t.Name, &t.Command, &t.Cwd, &t.State, &code, &wake, &t.Detached, &t.StartedAt, &t.EndedAt)
	if code.Valid {
		c := int(code.Int64)
		t.ExitCode = &c
	}
	t.WakeOn = json.RawMessage(wake)
	return t, err
}

func (db *DB) GetTask(ctx context.Context, id string) (Task, error) {
	t, err := scanTask(db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM task WHERE id=?`, id))
	return t, notFound(err)
}

func (db *DB) ListTasks(ctx context.Context, agentID string) ([]Task, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE agent_id=? ORDER BY started_at`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RunningTasks returns running tasks (used on startup to mark orphans failed).
func (db *DB) RunningTasks(ctx context.Context) ([]Task, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE state='running'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

const maxTaskOutputChunks = 4000

func (db *DB) AppendTaskOutput(ctx context.Context, taskID string, data []byte) (int, error) {
	var seq int
	err := db.QueryRowContext(ctx, `INSERT INTO task_output(task_id,seq,data) VALUES(?,COALESCE((SELECT MAX(seq) FROM task_output WHERE task_id=?),0)+1,?) RETURNING seq`, taskID, taskID, data).Scan(&seq)
	if err == nil && seq > maxTaskOutputChunks {
		db.ExecContext(ctx, `DELETE FROM task_output WHERE task_id=? AND seq<=?`, taskID, seq-maxTaskOutputChunks)
	}
	return seq, err
}

// TaskOutput returns concatenated output after the chunk cursor, and the new cursor.
func (db *DB) TaskOutput(ctx context.Context, taskID string, since int) ([]byte, int, error) {
	rows, err := db.QueryContext(ctx, `SELECT seq,data FROM task_output WHERE task_id=? AND seq>? ORDER BY seq`, taskID, since)
	if err != nil {
		return nil, since, err
	}
	defer rows.Close()
	var out []byte
	cur := since
	for rows.Next() {
		var seq int
		var d []byte
		if err := rows.Scan(&seq, &d); err != nil {
			return nil, since, err
		}
		out = append(out, d...)
		cur = seq
	}
	return out, cur, rows.Err()
}

// ---------- events ----------

func (db *DB) AddEvent(ctx context.Context, typ, agentID, projectID string, payload any) (Event, error) {
	b, err := json.Marshal(payload)
	if err != nil || payload == nil {
		b = []byte("{}")
	}
	e := Event{At: Now(), Type: typ, AgentID: agentID, ProjectID: projectID, Payload: b}
	res, err := db.ExecContext(ctx, `INSERT INTO event(at,agent_id,project_id,type,payload) VALUES(?,?,?,?,?)`, e.At, nullStr(agentID), nullStr(projectID), typ, string(b))
	if err != nil {
		return e, err
	}
	e.ID, _ = res.LastInsertId()
	return e, nil
}

func (db *DB) ListEvents(ctx context.Context, after int64, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := db.QueryContext(ctx, `SELECT id,at,type,COALESCE(agent_id,''),COALESCE(project_id,''),payload FROM event WHERE id>? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var p string
		if err := rows.Scan(&e.ID, &e.At, &e.Type, &e.AgentID, &e.ProjectID, &p); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(p)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------- search ----------

func (db *DB) Index(ctx context.Context, kind, refID, title, body string) {
	db.ExecContext(ctx, `DELETE FROM search_index WHERE kind=? AND ref_id=?`, kind, refID)
	db.ExecContext(ctx, `INSERT INTO search_index(kind,ref_id,title,body) VALUES(?,?,?,?)`, kind, refID, title, body)
}

func ftsQuery(q string) string {
	var parts []string
	for _, w := range strings.Fields(q) {
		w = strings.Map(func(r rune) rune {
			if r == '"' || r == '*' {
				return -1
			}
			return r
		}, w)
		if w != "" {
			parts = append(parts, `"`+w+`"*`)
		}
	}
	return strings.Join(parts, " ")
}

func (db *DB) Search(ctx context.Context, q string, limit int) ([]SearchHit, error) {
	if limit <= 0 {
		limit = 30
	}
	fq := ftsQuery(q)
	out := []SearchHit{}
	if fq == "" {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT kind,ref_id,title,snippet(search_index,3,'[',']','…',12) FROM search_index WHERE search_index MATCH ? ORDER BY rank LIMIT ?`, fq, limit)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.Kind, &h.RefID, &h.Title, &h.Snippet); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// GetUsage returns one usage row (zero values and ok=false if missing).
func (db *DB) GetUsage(ctx context.Context, accountID, window string) (used, quota float64, resetsAt int64, ok bool) {
	var q sql.NullFloat64
	var r sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT used,quota,resets_at FROM account_usage WHERE account_id=? AND window=?`, accountID, window).Scan(&used, &q, &r)
	return used, q.Float64, r.Int64, err == nil
}

// ---------- wakeups ----------

type Wakeup struct {
	ID      string `json:"id"`
	AgentID string `json:"agent_id"`
	At      int64  `json:"at"`
	Note    string `json:"note"`
}

func (db *DB) AddWakeup(ctx context.Context, agentID string, at int64, note string) (Wakeup, error) {
	w := Wakeup{ID: NewID(), AgentID: agentID, At: at, Note: note}
	_, err := db.ExecContext(ctx, `INSERT INTO wakeup(id,agent_id,at,note) VALUES(?,?,?,?)`, w.ID, agentID, at, note)
	return w, err
}

func (db *DB) CancelWakeup(ctx context.Context, id, agentID string) error {
	_, err := db.ExecContext(ctx, `UPDATE wakeup SET done=1 WHERE id=? AND agent_id=?`, id, agentID)
	return err
}

// DueWakeups returns and marks done all wakeups due at or before now (also those that came due while the node was down).
func (db *DB) DueWakeups(ctx context.Context, now int64) ([]Wakeup, error) {
	rows, err := db.QueryContext(ctx, `UPDATE wakeup SET done=1 WHERE done=0 AND at<=? RETURNING id,agent_id,at,note`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Wakeup
	for rows.Next() {
		var w Wakeup
		if err := rows.Scan(&w.ID, &w.AgentID, &w.At, &w.Note); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
