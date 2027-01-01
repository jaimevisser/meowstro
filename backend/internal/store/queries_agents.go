package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

// ---------- agents ----------

const agentSelect = `SELECT a.id,a.name,a.kind,a.avatar_seed,COALESCE(a.project_id,''),COALESCE(a.parent_id,''),COALESCE((SELECT p.name FROM agent p WHERE p.id=a.parent_id),''),a.node_id,n.name,a.account_id,pa.label,pa.protocol,
	a.status,a.status_text,COALESCE(w.branch,''),COALESCE(w.path,''),COALESCE(a.context,''),a.settings,a.epoch,a.created_at,COALESCE(a.ended_at,0),
	(SELECT COUNT(*) FROM task t WHERE t.agent_id=a.id AND t.state IN ('running','queued')),
	(SELECT COUNT(*) FROM task t WHERE t.agent_id=a.id AND t.state='queued'),
	COALESCE((SELECT s.context_tokens FROM session s WHERE s.agent_id=a.id ORDER BY s.started_at DESC, s.id DESC LIMIT 1),0),
	COALESCE((SELECT s.context_window FROM session s WHERE s.agent_id=a.id ORDER BY s.started_at DESC, s.id DESC LIMIT 1),0),
	COALESCE((SELECT SUM(u.input+u.output+u.cache_read+u.cache_write) FROM turn_usage u WHERE u.agent_id=a.id),0),
	CAST(ROUND(COALESCE((SELECT SUM(u.input+5.0*u.output+0.1*u.cache_read+1.25*u.cache_write) FROM turn_usage u WHERE u.agent_id=a.id),0)) AS INTEGER),
	(SELECT SUM(u.credits) FROM turn_usage u WHERE u.agent_id=a.id),
	a.node_id<>COALESCE(NULLIF((SELECT origin FROM sync_state),''),a.node_id)
	FROM agent a JOIN node n ON n.id=a.node_id JOIN provider_account pa ON pa.id=a.account_id
	LEFT JOIN worktree w ON w.agent_id=a.id AND w.state='active'`

func scanAgent(r interface{ Scan(...any) error }) (Agent, error) {
	var a Agent
	var set, protocol string
	var credits sql.NullFloat64
	err := r.Scan(&a.ID, &a.Name, &a.Kind, &a.AvatarSeed, &a.ProjectID, &a.ParentID, &a.ParentName, &a.NodeID, &a.NodeName, &a.AccountID, &a.AccountLabel, &protocol,
		&a.Status, &a.StatusText, &a.Branch, &a.WorktreePath, &a.Context, &set, &a.Epoch, &a.CreatedAt, &a.EndedAt, &a.TasksRunning, &a.TasksQueued, &a.ContextTokens, &a.ContextWindow, &a.TokensTotal, &a.WeightedTokens, &credits, &a.Replica)
	if credits.Valid {
		a.CreditsTotal = &credits.Float64
	}
	a.Settings = json.RawMessage(set)
	a.SupportsImages = provider.SupportsImages(protocol)
	a.ProjectIDs = []string{}
	return a, err
}

func (db *DB) CreateAgent(ctx context.Context, a Agent) (Agent, error) {
	if a.ID == "" {
		a.ID = NewID()
	}
	if a.AvatarSeed == "" {
		a.AvatarSeed = a.ID
	}
	if a.Status == "" {
		a.Status = "idle"
	}
	a.CreatedAt = Now()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO agent(id,name,kind,avatar_seed,project_id,parent_id,node_id,account_id,status,context,settings,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Name, a.Kind, a.AvatarSeed, nullStr(a.ProjectID), nullStr(a.ParentID), a.NodeID, a.AccountID, a.Status, nullStr(a.Context), string(rawOr(a.Settings, "{}")), a.CreatedAt)
	if err != nil {
		return a, err
	}
	for _, pid := range a.ProjectIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_project(agent_id,project_id,pos) VALUES(?,?,(SELECT COALESCE(MAX(pos)+1,0) FROM agent_project WHERE agent_id=?))`, a.ID, pid, a.ID); err != nil {
			return a, err
		}
	}
	if a.ProjectID != "" {
		tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_project(agent_id,project_id,pos) VALUES(?,?,(SELECT COALESCE(MAX(pos)+1,0) FROM agent_project WHERE agent_id=?))`, a.ID, a.ProjectID, a.ID)
	}
	return a, tx.Commit()
}

func (db *DB) GetAgent(ctx context.Context, id string) (Agent, error) {
	a, err := scanAgent(db.QueryRowContext(ctx, agentSelect+` WHERE a.id=?`, id))
	if err != nil {
		return a, notFound(err)
	}
	a.ProjectIDs, err = db.agentProjects(ctx, id)
	return a, err
}

func (db *DB) agentProjects(ctx context.Context, id string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT project_id FROM agent_project WHERE agent_id=? ORDER BY pos, project_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		rows.Scan(&p)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListAgents lists non-archived agents, optionally filtered by kind/project.
func (db *DB) ListAgents(ctx context.Context, kind, projectID string, includeEnded bool) ([]Agent, error) {
	q := agentSelect + ` WHERE 1=1`
	var args []any
	if !includeEnded {
		q += ` AND a.ended_at IS NULL`
	}
	if kind != "" {
		q += ` AND a.kind=?`
		args = append(args, kind)
	}
	if projectID != "" {
		q += ` AND (a.project_id=? OR a.id IN (SELECT agent_id FROM agent_project WHERE project_id=?))`
		args = append(args, projectID, projectID)
	}
	q += ` ORDER BY a.created_at`
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []Agent{}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	rows.Close()
	for i := range out {
		out[i].ProjectIDs, _ = db.agentProjects(ctx, out[i].ID)
	}
	return out, nil
}

func (db *DB) SetAgentStatus(ctx context.Context, id, status, text string) error {
	_, err := db.ExecContext(ctx, `UPDATE agent SET status=?, status_text=CASE WHEN ?='' THEN status_text ELSE ? END WHERE id=?`, status, text, text, id)
	return err
}

func (db *DB) SetAgentStatusText(ctx context.Context, id, text string) error {
	_, err := db.ExecContext(ctx, `UPDATE agent SET status_text=? WHERE id=?`, text, id)
	return err
}

func (db *DB) UpdateAgent(ctx context.Context, id string, name, context, seed *string, settings json.RawMessage) error {
	if name != nil {
		if _, err := db.ExecContext(ctx, `UPDATE agent SET name=? WHERE id=?`, *name, id); err != nil {
			return err
		}
	}
	if context != nil {
		if _, err := db.ExecContext(ctx, `UPDATE agent SET context=? WHERE id=?`, *context, id); err != nil {
			return err
		}
	}
	if seed != nil {
		if _, err := db.ExecContext(ctx, `UPDATE agent SET avatar_seed=? WHERE id=?`, *seed, id); err != nil {
			return err
		}
	}
	if settings != nil {
		if _, err := db.ExecContext(ctx, `UPDATE agent SET settings=? WHERE id=?`, string(settings), id); err != nil {
			return err
		}
	}
	return nil
}

// SetAgentProjects replaces the set of projects an agent may access; keep (the agent's worktree project) is always retained.
func (db *DB) SetAgentProjects(ctx context.Context, id string, projectIDs []string, keep string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_project WHERE agent_id=?`, id); err != nil {
		return err
	}
	if keep != "" {
		projectIDs = append(projectIDs, keep)
	}
	for _, pid := range projectIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_project(agent_id,project_id,pos) VALUES(?,?,(SELECT COALESCE(MAX(pos)+1,0) FROM agent_project WHERE agent_id=?))`, id, pid, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) SetAgentAccount(ctx context.Context, id, accountID string) error {
	_, err := db.ExecContext(ctx, `UPDATE agent SET account_id=? WHERE id=?`, accountID, id)
	return err
}

// SetAgentProject sets (or clears, with "") the project an agent is attached to.
func (db *DB) SetAgentProject(ctx context.Context, id, projectID string) error {
	if _, err := db.ExecContext(ctx, `UPDATE agent SET project_id=? WHERE id=?`, nullStr(projectID), id); err != nil {
		return err
	}
	if projectID != "" {
		_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO agent_project(agent_id,project_id,pos) VALUES(?,?,(SELECT COALESCE(MAX(pos)+1,0) FROM agent_project WHERE agent_id=?))`, id, projectID, id)
		return err
	}
	return nil
}

func (db *DB) EndAgent(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `UPDATE agent SET ended_at=?, status='done' WHERE id=? AND ended_at IS NULL`, Now(), id)
	return err
}

// ---------- worktrees ----------

func (db *DB) CreateWorktree(ctx context.Context, w Worktree) (Worktree, error) {
	if w.ID == "" {
		w.ID = NewID()
	}
	if w.State == "" {
		w.State = "active"
	}
	_, err := db.ExecContext(ctx, `INSERT INTO worktree(id,project_id,agent_id,node_id,path,branch,base_ref,state,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		w.ID, w.ProjectID, nullStr(w.AgentID), w.NodeID, w.Path, w.Branch, w.BaseRef, w.State, Now())
	return w, err
}

// AgentProjectWorktree is the latest worktree row (any state) of an agent in a project.
func (db *DB) AgentProjectWorktree(ctx context.Context, agentID, projectID string) (Worktree, error) {
	var w Worktree
	err := db.QueryRowContext(ctx, `SELECT id,project_id,COALESCE(agent_id,''),node_id,path,branch,base_ref,state FROM worktree WHERE agent_id=? AND project_id=? ORDER BY created_at DESC LIMIT 1`, agentID, projectID).
		Scan(&w.ID, &w.ProjectID, &w.AgentID, &w.NodeID, &w.Path, &w.Branch, &w.BaseRef, &w.State)
	return w, notFound(err)
}

func (db *DB) AgentWorktree(ctx context.Context, agentID string) (Worktree, error) {
	var w Worktree
	err := db.QueryRowContext(ctx, `SELECT id,project_id,COALESCE(agent_id,''),node_id,path,branch,base_ref,state FROM worktree WHERE agent_id=? AND state='active' ORDER BY created_at DESC LIMIT 1`, agentID).
		Scan(&w.ID, &w.ProjectID, &w.AgentID, &w.NodeID, &w.Path, &w.Branch, &w.BaseRef, &w.State)
	return w, notFound(err)
}

func (db *DB) SetWorktreeState(ctx context.Context, id, state string) error {
	_, err := db.ExecContext(ctx, `UPDATE worktree SET state=? WHERE id=?`, state, id)
	return err
}

// ---------- sessions & messages ----------

func (db *DB) CreateSession(ctx context.Context, agentID string) (Session, error) {
	s := Session{ID: NewID(), AgentID: agentID, StartedAt: Now()}
	_, err := db.ExecContext(ctx, `INSERT INTO session(id,agent_id,started_at) VALUES(?,?,?)`, s.ID, agentID, s.StartedAt)
	return s, err
}

// CreateRecapSession starts a new session whose first turn gets a recap of the earlier transcript (the context
// guard's /new).
func (db *DB) CreateRecapSession(ctx context.Context, agentID string) (Session, error) {
	s := Session{ID: NewID(), AgentID: agentID, StartedAt: Now(), RecapPending: true}
	_, err := db.ExecContext(ctx, `INSERT INTO session(id,agent_id,started_at,recap_pending) VALUES(?,?,?,1)`, s.ID, agentID, s.StartedAt)
	return s, err
}

func (db *DB) LatestSession(ctx context.Context, agentID string) (Session, error) {
	var s Session
	var ps sql.NullString
	err := db.QueryRowContext(ctx, `SELECT id,agent_id,provider_session_id,started_at,recap_pending,credits_nano FROM session WHERE agent_id=? ORDER BY started_at DESC, id DESC LIMIT 1`, agentID).
		Scan(&s.ID, &s.AgentID, &ps, &s.StartedAt, &s.RecapPending, &s.CreditsNano)
	s.ProviderSessionID = ps.String
	return s, notFound(err)
}

func (db *DB) SetProviderSession(ctx context.Context, sessionID, providerID string) error {
	_, err := db.ExecContext(ctx, `UPDATE session SET provider_session_id=? WHERE id=?`, providerID, sessionID)
	return err
}

func (db *DB) AddMessage(ctx context.Context, sessionID, role string, content any) (Message, error) {
	return db.AddMessageFrom(ctx, sessionID, role, content, "")
}

// AddMessageFrom is AddMessage for a message that came from another cat (fromAgentID, "" for none).
func (db *DB) AddMessageFrom(ctx context.Context, sessionID, role string, content any, fromAgentID string) (Message, error) {
	return db.AddMessageDelivery(ctx, sessionID, role, content, fromAgentID, "")
}

// AddMessageDelivery is AddMessageFrom with an initial delivery state ("queued" for a message that waits for the
// cat's turn, "" when not tracked).
func (db *DB) AddMessageDelivery(ctx context.Context, sessionID, role string, content any, fromAgentID, delivery string) (Message, error) {
	b, err := json.Marshal(content)
	if err != nil {
		return Message{}, err
	}
	m := Message{ID: NewID(), SessionID: sessionID, Role: role, Content: b, CreatedAt: Now(), Delivery: delivery}
	err = db.QueryRowContext(ctx, `INSERT INTO message(id,session_id,seq,role,content,created_at,from_agent_id,delivery)
		VALUES(?,?,COALESCE((SELECT MAX(m2.seq) FROM message m2 JOIN session s2 ON s2.id=m2.session_id
		WHERE s2.agent_id=(SELECT agent_id FROM session WHERE id=?)),0)+1,?,?,?,?,?) RETURNING seq, (SELECT agent_id FROM session WHERE id=?)`,
		m.ID, sessionID, sessionID, role, string(b), m.CreatedAt, nullStr(fromAgentID), delivery, sessionID).Scan(&m.Seq, &m.AgentID)
	if err == nil && fromAgentID != "" {
		var r CatRef
		if db.QueryRowContext(ctx, `SELECT id,name,avatar_seed,kind FROM agent WHERE id=?`, fromAgentID).Scan(&r.ID, &r.Name, &r.AvatarSeed, &r.Kind) == nil {
			m.From = &r
		}
	}
	return m, err
}

// ListMessages returns messages of every session of an agent in order (seq is per agent).
func (db *DB) ListMessages(ctx context.Context, agentID string, afterSeq, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 1000
	}
	return db.queryMessages(ctx, agentID, `m.seq>? ORDER BY m.seq LIMIT ?`, afterSeq, limit)
}

// MessagePage is a window of the transcript: with a limit and no after, the newest limit messages (or the limit
// before beforeSeq); with after and a limit, the next limit messages. Oldest first. hasMoreBefore says whether
// older messages exist than the first one returned.
func (db *DB) MessagePage(ctx context.Context, agentID string, after *int, beforeSeq *int, limit int) (ms []Message, hasMoreBefore bool, err error) {
	where, args := `1=1`, []any{}
	if after != nil {
		where += ` AND m.seq>?`
		args = append(args, *after)
	}
	if beforeSeq != nil {
		where += ` AND m.seq<?`
		args = append(args, *beforeSeq)
	}
	newest := limit > 0 && (after == nil || beforeSeq != nil)
	switch {
	case limit <= 0:
		ms, err = db.queryMessages(ctx, agentID, where+` ORDER BY m.seq`, args...)
	case newest:
		ms, err = db.queryMessages(ctx, agentID, where+` ORDER BY m.seq DESC LIMIT ?`, append(args, limit)...)
		for i, j := 0, len(ms)-1; i < j; i, j = i+1, j-1 {
			ms[i], ms[j] = ms[j], ms[i]
		}
	default:
		ms, err = db.queryMessages(ctx, agentID, where+` ORDER BY m.seq LIMIT ?`, append(args, limit)...)
	}
	if err != nil || len(ms) == 0 {
		return ms, false, err
	}
	var n int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM message m JOIN session s ON s.id=m.session_id WHERE s.agent_id=? AND m.seq<? LIMIT 1)`, agentID, ms[0].Seq).Scan(&n)
	return ms, n > 0, err
}

func (db *DB) queryMessages(ctx context.Context, agentID, tail string, args ...any) ([]Message, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.id,m.session_id,s.agent_id,m.seq,m.role,m.content,m.created_at,m.delivery,m.delivered_at,
		COALESCE(f.id,''),COALESCE(f.name,''),COALESCE(f.avatar_seed,''),COALESCE(f.kind,'')
		FROM message m JOIN session s ON s.id=m.session_id LEFT JOIN agent f ON f.id=m.from_agent_id WHERE s.agent_id=? AND `+tail, append([]any{agentID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var c string
		var r CatRef
		if err := rows.Scan(&m.ID, &m.SessionID, &m.AgentID, &m.Seq, &m.Role, &c, &m.CreatedAt, &m.Delivery, &m.DeliveredAt, &r.ID, &r.Name, &r.AvatarSeed, &r.Kind); err != nil {
			return nil, err
		}
		if r.ID != "" {
			m.From = &r
		}
		m.Content = json.RawMessage(c)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---------- attachments ----------

func (db *DB) PutAttachment(ctx context.Context, mime string, data []byte) (string, error) {
	return db.PutAttachmentInfo(ctx, mime, data, AttachmentInfo{})
}

// PutAttachmentInfo is PutAttachment that also records the original and stored image size.
func (db *DB) PutAttachmentInfo(ctx context.Context, mime string, data []byte, in AttachmentInfo) (string, error) {
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM attachment WHERE sha256=? AND mime=? AND blob_state='local'`, h, mime).Scan(&id)
	if err == nil {
		return id, nil
	}
	id = NewID()
	_, err = db.ExecContext(ctx, `INSERT INTO attachment(id,mime,sha256,data,created_at,width,height,orig_width,orig_height,orig_size) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		id, mime, h, data, Now(), in.Width, in.Height, in.OrigWidth, in.OrigHeight, in.OrigSize)
	return id, err
}

func (db *DB) GetAttachment(ctx context.Context, id string) (Attachment, error) {
	a := Attachment{ID: id}
	var state string
	err := db.QueryRowContext(ctx, `SELECT mime,data,sha256,size,blob_state,width,height,orig_width,orig_height,orig_size FROM attachment WHERE id=?`, id).Scan(&a.Mime, &a.Data, &a.SHA256, &a.Size, &state, &a.Width, &a.Height, &a.OrigWidth, &a.OrigHeight, &a.OrigSize)
	a.Remote = state == "remote"
	return a, notFound(err)
}

// SwitchAgentAccount moves an agent to another account in one transaction: it sets the account (and the settings,
// when non-nil) and starts a new session flagged for a recap (provider sessions belong to the old account's home).
func (db *DB) SwitchAgentAccount(ctx context.Context, id, accountID string, settings json.RawMessage) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE agent SET account_id=? WHERE id=?`, accountID, id); err != nil {
		return err
	}
	if settings != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE agent SET settings=? WHERE id=?`, string(settings), id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO session(id,agent_id,started_at,recap_pending) VALUES(?,?,?,1)`, NewID(), id, Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearRecap marks a session's recap as delivered.
func (db *DB) ClearRecap(ctx context.Context, sessionID string) error {
	_, err := db.ExecContext(ctx, `UPDATE session SET recap_pending=0 WHERE id=?`, sessionID)
	return err
}

// RecentTextMessages returns the newest user/assistant messages of an agent outside one session, newest first.
func (db *DB) RecentTextMessages(ctx context.Context, agentID, exceptSession string, limit int) ([]Message, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.id,m.session_id,m.seq,m.role,m.content,m.created_at FROM message m
		JOIN session s ON s.id=m.session_id WHERE s.agent_id=? AND s.id<>? AND m.role IN ('user','assistant')
		ORDER BY m.seq DESC LIMIT ?`, agentID, exceptSession, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var c string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Seq, &m.Role, &c, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.AgentID, m.Content = agentID, json.RawMessage(c)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetMessageDelivery moves a queued message to its final delivery state (turn, mid_turn or dropped). It is a
// compare-and-set on delivery='queued': false when the message was not queued (already delivered or not tracked).
func (db *DB) SetMessageDelivery(ctx context.Context, id, delivery string) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE message SET delivery=?, delivered_at=? WHERE id=? AND delivery='queued'`, delivery, Now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// DropQueuedMessages marks every message still queued as dropped (node start: the in-memory queue is gone).
func (db *DB) DropQueuedMessages(ctx context.Context) error {
	_, err := db.ExecContext(ctx, `UPDATE message SET delivery='dropped', delivered_at=? WHERE delivery='queued'`, Now())
	return err
}

// GetMessage returns one transcript message.
func (db *DB) GetMessage(ctx context.Context, id string) (Message, error) {
	var agentID string
	if err := db.QueryRowContext(ctx, `SELECT s.agent_id FROM message m JOIN session s ON s.id=m.session_id WHERE m.id=?`, id).Scan(&agentID); err != nil {
		return Message{}, notFound(err)
	}
	ms, err := db.queryMessages(ctx, agentID, `m.id=?`, id)
	if err != nil {
		return Message{}, err
	}
	if len(ms) == 0 {
		return Message{}, ErrNotFound
	}
	return ms[0], nil
}
