package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// ---------- tasks ----------

func (db *DB) CreateTask(ctx context.Context, t Task) (Task, error) {
	return insertTask(ctx, db, t)
}

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func insertTask(ctx context.Context, x execer, t Task) (Task, error) {
	t.ID = NewID()
	if t.State != "queued" {
		t.State = "running"
	}
	t.StartedAt = Now()
	if t.State == "queued" {
		t.QueuedAt = t.StartedAt
	}
	t.Placement = placementOr(t.Placement)
	_, err := x.ExecContext(ctx, `INSERT INTO task(id,agent_id,name,command,cwd,state,wake_on,detached,started_at,assignment_id,head_start,dirty_start,heavy,queued_at,node_id,placement,retry_of) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.AgentID, t.Name, t.Command, t.Cwd, t.State, string(rawOr(t.WakeOn, `{"exit":true}`)), t.Detached, t.StartedAt, t.AssignmentID, t.HeadStart, t.DirtyStart, t.Heavy, t.QueuedAt, t.NodeID, t.Placement, t.RetryOf)
	return t, err
}

// CreateRetryTask creates the replacement of task oldID in one transaction (together with the display note on the
// old task). A task has at most one replacement (unique index on retry_of): a second, stale or concurrent attempt
// gets the existing replacement back with created=false and nothing new is written.
func (db *DB) CreateRetryTask(ctx context.Context, oldID string, nt Task) (Task, bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nt, false, err
	}
	defer tx.Rollback()
	var existing string
	switch err := tx.QueryRowContext(ctx, `SELECT id FROM task WHERE retry_of=?`, oldID).Scan(&existing); {
	case err == nil:
		tx.Rollback()
		t, err := db.GetTask(ctx, existing)
		return t, false, err
	case err != sql.ErrNoRows:
		return nt, false, err
	}
	nt.RetryOf = oldID
	if nt, err = insertTask(ctx, tx, nt); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") { // lost a race with a writer on another connection
			tx.Rollback()
			var id string
			if e := db.QueryRowContext(ctx, `SELECT id FROM task WHERE retry_of=?`, oldID).Scan(&id); e == nil {
				t, err := db.GetTask(ctx, id)
				return t, false, err
			}
		}
		return nt, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task SET reason=? WHERE id=?`, "retried as "+nt.ID, oldID); err != nil {
		return nt, false, err
	}
	return nt, true, tx.Commit()
}

// RetryReplacement is the task that replaces oldID, if a retry created one.
func (db *DB) RetryReplacement(ctx context.Context, oldID string) (Task, error) {
	t, err := scanTask(db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM task WHERE retry_of=?`, oldID))
	return t, notFound(err)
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

// SetTaskCommand replaces the command of a task that has not started (a queued land_work check chosen again after
// its re-merge onto a moved default branch).
func (db *DB) SetTaskCommand(ctx context.Context, id, command string) error {
	_, err := db.ExecContext(ctx, `UPDATE task SET command=? WHERE id=?`, command, id)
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

const taskCols = `id,agent_id,name,command,cwd,state,exit_code,wake_on,detached,started_at,COALESCE(ended_at,0),assignment_id,head_start,head_end,dirty_start,dirty_end,heavy,queued_at,node_id,placement,snapshot,base_head,snapshot_dirty,remote_seq,reason,retry_of`

func scanTask(r interface{ Scan(...any) error }, extra ...any) (Task, error) {
	var t Task
	var code sql.NullInt64
	var wake string
	var asg sql.NullString
	dest := append([]any{&t.ID, &t.AgentID, &t.Name, &t.Command, &t.Cwd, &t.State, &code, &wake, &t.Detached, &t.StartedAt, &t.EndedAt,
		&asg, &t.HeadStart, &t.HeadEnd, &t.DirtyStart, &t.DirtyEnd, &t.Heavy, &t.QueuedAt, &t.NodeID, &t.Placement, &t.Snapshot, &t.BaseHead, &t.SnapshotDirty, &t.RemoteSeq, &t.Reason, &t.RetryOf}, extra...)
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

// CleanPassedTasks returns the newest finished local tasks that ran one of commands to exit 0 on a clean worktree
// whose revision did not change (dirty_start = dirty_end = 0, head_start = head_end, git known): the node's own
// record that a check passed on exactly that commit. land_work compares the commit's tree with the merge's.
func (db *DB) CleanPassedTasks(ctx context.Context, commands []string, limit int) ([]Task, error) {
	if len(commands) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(commands)), ",")
	args := make([]any, 0, len(commands)+1)
	for _, c := range commands {
		args = append(args, c)
	}
	args = append(args, limit)
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE state='exited' AND exit_code=0 AND node_id='' AND command IN (`+marks+`)
		AND dirty_start=0 AND dirty_end=0 AND head_start<>'' AND head_start=head_end ORDER BY ended_at DESC LIMIT ?`, args...)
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
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE state IN ('running','queued') AND node_id='' AND `+LocalAgentSQL("task.agent_id"))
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

func placementOr(p string) string {
	if p == "" {
		return "local"
	}
	return p
}

// RemoteTasks lists the placed tasks that have not ended (re-attached to their jobs at node start).
func (db *DB) RemoteTasks(ctx context.Context) ([]Task, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+taskCols+` FROM task WHERE state='running' AND node_id<>'' AND `+LocalAgentSQL("task.agent_id"))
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

// SetTaskSnapshot records what a placed task ran on.
func (db *DB) SetTaskSnapshot(ctx context.Context, id, snapshot, baseHead string, dirty int) error {
	_, err := db.ExecContext(ctx, `UPDATE task SET snapshot=?,base_head=?,snapshot_dirty=? WHERE id=?`, snapshot, baseHead, dirty, id)
	return err
}

// SetTaskRemoteSeq moves the cursor of mirrored job output.
func (db *DB) SetTaskRemoteSeq(ctx context.Context, id string, seq int) error {
	_, err := db.ExecContext(ctx, `UPDATE task SET remote_seq=? WHERE id=?`, seq, id)
	return err
}

// SetTaskReason records why a running placed task is unreachable ("" clears it).
func (db *DB) SetTaskReason(ctx context.Context, id, reason string) error {
	_, err := db.ExecContext(ctx, `UPDATE task SET reason=? WHERE id=?`, reason, id)
	return err
}

// FinishPlacedTask ends a running placed task (exited, failed, killed, unknown) once; false when it had ended.
func (db *DB) FinishPlacedTask(ctx context.Context, id, state string, exit *int, reason string) (bool, error) {
	var code any
	if exit != nil {
		code = *exit
	}
	r, err := db.ExecContext(ctx, `UPDATE task SET state=?,exit_code=?,ended_at=?,reason=? WHERE id=? AND state='running'`, state, code, Now(), reason, id)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// ---------- jobs (worker side) ----------

const jobCols = `id,origin,project_id,base_head,snapshot,dirty,command,cwd,timeout_secs,state,exit_code,reason,unconfirmed,created_at,started_at,ended_at`

func scanJob(r interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var code sql.NullInt64
	err := r.Scan(&j.ID, &j.Origin, &j.ProjectID, &j.BaseHead, &j.Snapshot, &j.Dirty, &j.Command, &j.Cwd, &j.TimeoutSecs, &j.State, &code, &j.Reason, &j.Unconfirmed, &j.CreatedAt, &j.StartedAt, &j.EndedAt)
	if code.Valid {
		c := int(code.Int64)
		j.ExitCode = &c
	}
	return j, err
}

// CreateJob inserts a queued job; created=false returns the existing one (idempotent on the origin's task id).
func (db *DB) CreateJob(ctx context.Context, j Job) (Job, bool, error) {
	j.State, j.CreatedAt = "queued", Now()
	r, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO job(id,origin,project_id,base_head,snapshot,dirty,command,cwd,timeout_secs,state,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.Origin, j.ProjectID, j.BaseHead, j.Snapshot, j.Dirty, j.Command, j.Cwd, j.TimeoutSecs, j.State, j.CreatedAt)
	if err != nil {
		return j, false, err
	}
	n, _ := r.RowsAffected()
	if n > 0 {
		return j, true, nil
	}
	cur, err := db.GetJob(ctx, j.ID)
	return cur, false, err
}

func (db *DB) GetJob(ctx context.Context, id string) (Job, error) {
	j, err := scanJob(db.QueryRowContext(ctx, `SELECT `+jobCols+` FROM job WHERE id=?`, id))
	return j, notFound(err)
}

// CreateJobTombstone atomically records that job id was cancelled before it was ever submitted, so a delayed
// submit of that id finds the row and never starts. If a row already exists (the submit won) it is returned
// untouched with created=false.
func (db *DB) CreateJobTombstone(ctx context.Context, id, origin string) (Job, bool, error) {
	now := Now()
	r, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO job(id,origin,project_id,base_head,snapshot,dirty,command,cwd,timeout_secs,state,reason,created_at,ended_at) VALUES(?,?,'','','',0,'','',0,'cancelled','cancelled before submit',?,?)`, id, origin, now, now)
	if err != nil {
		return Job{}, false, err
	}
	n, _ := r.RowsAffected()
	j, err := db.GetJob(ctx, id)
	return j, n > 0, err
}

// StartJob moves a queued job to running; false when it is no longer queued (cancelled).
func (db *DB) StartJob(ctx context.Context, id string) (bool, error) {
	r, err := db.ExecContext(ctx, `UPDATE job SET state='running',started_at=? WHERE id=? AND state='queued'`, Now(), id)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// FinishJob ends a queued or running job once; false when it had ended.
func (db *DB) FinishJob(ctx context.Context, id, state string, exit *int, reason string) (bool, error) {
	var code any
	if exit != nil {
		code = *exit
	}
	r, err := db.ExecContext(ctx, `UPDATE job SET state=?,exit_code=?,reason=?,ended_at=? WHERE id=? AND state IN ('queued','running')`, state, code, reason, Now(), id)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// FinishJobLost ends a queued or running job as lost. unconfirmed = its process may still be running (the node
// that ran it restarted and cannot prove the process group is gone).
func (db *DB) FinishJobLost(ctx context.Context, id, reason string, unconfirmed bool) (bool, error) {
	r, err := db.ExecContext(ctx, `UPDATE job SET state='lost',reason=?,unconfirmed=?,ended_at=? WHERE id=? AND state IN ('queued','running')`, reason, unconfirmed, Now(), id)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// ActiveJobs lists jobs that have not ended.
func (db *DB) ActiveJobs(ctx context.Context) ([]Job, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+jobCols+` FROM job WHERE state IN ('queued','running')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// PruneJobs deletes ended jobs (and their output) older than the cutoff.
func (db *DB) PruneJobs(ctx context.Context, before int64) {
	db.ExecContext(ctx, `DELETE FROM job WHERE state NOT IN ('queued','running') AND ended_at>0 AND ended_at<?`, before)
}

const maxJobOutputChunks = 4000

// AppendJobOutput stores a chunk of job output and returns its seq.
func (db *DB) AppendJobOutput(ctx context.Context, jobID string, data []byte) (int, error) {
	var seq int
	err := db.QueryRowContext(ctx, `INSERT INTO job_output(job_id,seq,data) VALUES(?,COALESCE((SELECT MAX(seq) FROM job_output WHERE job_id=?),0)+1,?) RETURNING seq`, jobID, jobID, data).Scan(&seq)
	if err == nil && seq > maxJobOutputChunks {
		db.ExecContext(ctx, `DELETE FROM job_output WHERE job_id=? AND seq<=?`, jobID, seq-maxJobOutputChunks)
	}
	return seq, err
}

// JobOutput returns the chunks after since, up to about limit bytes.
func (db *DB) JobOutput(ctx context.Context, jobID string, since, limit int) ([]JobChunk, error) {
	rows, err := db.QueryContext(ctx, `SELECT seq,data FROM job_output WHERE job_id=? AND seq>? ORDER BY seq`, jobID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobChunk{}
	size := 0
	for rows.Next() {
		var c JobChunk
		if err := rows.Scan(&c.Seq, &c.Data); err != nil {
			return nil, err
		}
		out = append(out, c)
		if size += len(c.Data); size >= limit {
			break
		}
	}
	return out, rows.Err()
}
