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
	if t.State != "queued" {
		t.State = "running"
	}
	t.StartedAt = Now()
	if t.State == "queued" {
		t.QueuedAt = t.StartedAt
	}
	_, err := db.ExecContext(ctx, `INSERT INTO task(id,agent_id,name,command,cwd,state,wake_on,detached,started_at,assignment_id,head_start,dirty_start,heavy,queued_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.AgentID, t.Name, t.Command, t.Cwd, t.State, string(rawOr(t.WakeOn, `{"exit":true}`)), t.Detached, t.StartedAt, t.AssignmentID, t.HeadStart, t.DirtyStart, t.Heavy, t.QueuedAt)
	return t, err
}

// StartQueuedTask moves a queued task to running; false when it is no longer queued (cancelled).
func (db *DB) StartQueuedTask(ctx context.Context, id string) (bool, error) {
	r, err := db.ExecContext(ctx, `UPDATE task SET state='running',started_at=? WHERE id=? AND state='queued'`, Now(), id)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// CancelQueuedTask ends a queued task as killed (no process, no exit code); false when it was not queued.
func (db *DB) CancelQueuedTask(ctx context.Context, id string) (bool, error) {
	r, err := db.ExecContext(ctx, `UPDATE task SET state='killed',ended_at=? WHERE id=? AND state='queued'`, Now(), id)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// TasksInStates lists tasks of the given states node-wide, newest first, with the cat's name.
func (db *DB) TasksInStates(ctx context.Context, states []string) ([]Task, error) {
	if len(states) == 0 {
		return []Task{}, nil
	}
	q := `SELECT ` + taskCols + `,COALESCE((SELECT name FROM agent WHERE agent.id=task.agent_id),'') FROM task WHERE state IN (?` + strings.Repeat(",?", len(states)-1) + `) ORDER BY started_at DESC, id DESC`
	args := make([]any, len(states))
	for i, s := range states {
		args[i] = s
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var name string
		t, err := scanTask(rows, &name)
		if err != nil {
			return nil, err
		}
		t.AgentName = name
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTaskEndRevision records the revision a task ended at (head "" = git unknown).
func (db *DB) SetTaskEndRevision(ctx context.Context, id, head string, dirty int) error {
	_, err := db.ExecContext(ctx, `UPDATE task SET head_end=?, dirty_end=? WHERE id=?`, head, dirty, id)
	return err
}

// SetTaskStartRevision records the revision a task actually started at (a queued task starts later than it was created).
func (db *DB) SetTaskStartRevision(ctx context.Context, id, head string, dirty int) error {
	_, err := db.ExecContext(ctx, `UPDATE task SET head_start=?, dirty_start=? WHERE id=?`, head, dirty, id)
	return err
}

func (db *DB) FinishTask(ctx context.Context, id, state string, exit *int) error {
	var code any
	if exit != nil {
		code = *exit
	}
	_, err := db.ExecContext(ctx, `UPDATE task SET state=?,exit_code=?,ended_at=? WHERE id=? AND state IN ('running','queued')`, state, code, Now(), id)
	return err
}

const taskCols = `id,agent_id,name,command,cwd,state,exit_code,wake_on,detached,started_at,COALESCE(ended_at,0),assignment_id,head_start,head_end,dirty_start,dirty_end,heavy,queued_at`

func scanTask(r interface{ Scan(...any) error }, extra ...any) (Task, error) {
	var t Task
	var code sql.NullInt64
	var wake string
	var asg sql.NullString
	dest := append([]any{&t.ID, &t.AgentID, &t.Name, &t.Command, &t.Cwd, &t.State, &code, &wake, &t.Detached, &t.StartedAt, &t.EndedAt,
		&asg, &t.HeadStart, &t.HeadEnd, &t.DirtyStart, &t.DirtyEnd, &t.Heavy, &t.QueuedAt}, extra...)
	err := r.Scan(dest...)
	if asg.Valid {
		id := asg.String
		t.AssignmentID = &id
	}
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

// RunningTasks returns running and queued tasks (used on startup to mark orphans failed).
func (db *DB) RunningTasks(ctx context.Context) ([]Task, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE state IN ('running','queued')`)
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
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out) < limit {
		out = append(out, db.knowledgeSearch(ctx, fq, limit-len(out))...)
	}
	return out, nil
}

// GetUsage returns one usage row (zero values and ok=false if missing).
func (db *DB) GetUsage(ctx context.Context, accountID, window string) (used, quota float64, resetsAt int64, ok bool) {
	var q sql.NullFloat64
	var r sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT used,quota,resets_at FROM account_usage WHERE account_id=? AND window=?`, accountID, window).Scan(&used, &q, &r)
	return used, q.Float64, r.Int64, err == nil
}

// ActiveHeavyTasks lists a cat's heavy tasks that are queued or running (oldest first).
func (db *DB) ActiveHeavyTasks(ctx context.Context, agentID string) ([]Task, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE agent_id=? AND heavy=1 AND state IN ('queued','running') ORDER BY started_at, id`, agentID)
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
