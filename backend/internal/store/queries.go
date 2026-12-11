package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
)

func rawOr(b []byte, def string) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage(def)
	}
	return json.RawMessage(b)
}

// ---------- nodes ----------

func (db *DB) UpsertNode(ctx context.Context, n Node) error {
	caps := string(rawOr(n.Capabilities, "{}"))
	_, err := db.ExecContext(ctx, `INSERT INTO node(id,name,is_self,url,auth_token,capabilities,last_seen_at,created_at)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,url=excluded.url,
		auth_token=COALESCE(NULLIF(excluded.auth_token,''),node.auth_token),capabilities=excluded.capabilities,last_seen_at=excluded.last_seen_at`,
		n.ID, n.Name, n.IsSelf, nullStr(n.URL), n.AuthToken, caps, n.LastSeenAt, Now())
	return err
}

// RenameNode changes the display name of a node row (for peers it is only our local label).
func (db *DB) RenameNode(ctx context.Context, id, name string) error {
	res, err := db.ExecContext(ctx, `UPDATE node SET name=? WHERE id=?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanNode(r interface{ Scan(...any) error }) (Node, error) {
	var n Node
	var url, tok sql.NullString
	var caps string
	var seen sql.NullInt64
	err := r.Scan(&n.ID, &n.Name, &n.IsSelf, &url, &tok, &caps, &seen)
	n.URL, n.AuthToken, n.LastSeenAt = url.String, tok.String, seen.Int64
	n.Capabilities = json.RawMessage(caps)
	if n.IsSelf || Now()-n.LastSeenAt < 45_000 {
		n.Status = "online"
	} else {
		n.Status = "offline"
	}
	return n, err
}

const nodeCols = `id,name,is_self,url,auth_token,capabilities,last_seen_at`

func (db *DB) ListNodes(ctx context.Context) ([]Node, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+nodeCols+` FROM node ORDER BY is_self DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (db *DB) GetNode(ctx context.Context, id string) (Node, error) {
	n, err := scanNode(db.QueryRowContext(ctx, `SELECT `+nodeCols+` FROM node WHERE id=?`, id))
	return n, notFound(err)
}

func (db *DB) SelfNode(ctx context.Context) (Node, error) {
	n, err := scanNode(db.QueryRowContext(ctx, `SELECT `+nodeCols+` FROM node WHERE is_self=1`))
	return n, notFound(err)
}

func (db *DB) DeleteNode(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM node WHERE id=? AND is_self=0`, id)
	return err
}

// ---------- accounts ----------

func (db *DB) CreateAccount(ctx context.Context, a Account) (Account, error) {
	if a.ID == "" {
		a.ID = NewID()
	}
	a.CreatedAt = Now()
	if a.CredentialKind == "" {
		a.CredentialKind = "login"
	}
	_, err := db.ExecContext(ctx, `INSERT INTO provider_account(id,provider,protocol,label,credential_kind,command,env,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		a.ID, a.Provider, a.Protocol, a.Label, a.CredentialKind, a.Command, string(rawOr(a.Env, "{}")), a.CreatedAt)
	return a, err
}

func (db *DB) SetAccountNode(ctx context.Context, accountID, nodeID, home, status string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO account_node(account_id,node_id,home_path,status) VALUES(?,?,?,?)
		ON CONFLICT(account_id,node_id) DO UPDATE SET home_path=excluded.home_path,status=excluded.status`, accountID, nodeID, home, status)
	return err
}

func (db *DB) accountNodes(ctx context.Context, accountID string) ([]AccountNode, error) {
	rows, err := db.QueryContext(ctx, `SELECT an.node_id,n.name,an.status,an.home_path FROM account_node an JOIN node n ON n.id=an.node_id WHERE an.account_id=? ORDER BY n.name`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccountNode{}
	for rows.Next() {
		var x AccountNode
		if err := rows.Scan(&x.NodeID, &x.NodeName, &x.Status, &x.HomePath); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (db *DB) GetAccount(ctx context.Context, id string) (Account, error) {
	var a Account
	var env string
	err := db.QueryRowContext(ctx, `SELECT id,provider,protocol,label,credential_kind,command,env,created_at FROM provider_account WHERE id=?`, id).
		Scan(&a.ID, &a.Provider, &a.Protocol, &a.Label, &a.CredentialKind, &a.Command, &env, &a.CreatedAt)
	if err != nil {
		return a, notFound(err)
	}
	a.Env = json.RawMessage(env)
	a.Nodes, err = db.accountNodes(ctx, id)
	return a, err
}

func (db *DB) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM provider_account ORDER BY created_at`)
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
	out := []Account{}
	for _, id := range ids {
		a, err := db.GetAccount(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (db *DB) UpdateAccount(ctx context.Context, id string, label, command *string) error {
	if label != nil {
		if _, err := db.ExecContext(ctx, `UPDATE provider_account SET label=? WHERE id=?`, *label, id); err != nil {
			return err
		}
	}
	if command != nil {
		if _, err := db.ExecContext(ctx, `UPDATE provider_account SET command=? WHERE id=?`, *command, id); err != nil {
			return err
		}
	}
	return nil
}

func (db *DB) DeleteAccount(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM provider_account WHERE id=?`, id)
	return err
}

// PutSecret stores an (already encrypted) secret for an account/node.
func (db *DB) PutSecret(ctx context.Context, accountID, nodeID, env string, ciphertext []byte) error {
	_, err := db.ExecContext(ctx, `INSERT INTO account_secret(account_id,node_id,env_name,ciphertext,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(account_id,node_id,env_name) DO UPDATE SET ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`,
		accountID, nodeID, env, ciphertext, Now())
	return err
}

// Secrets returns env_name -> ciphertext for an account on a node.
func (db *DB) Secrets(ctx context.Context, accountID, nodeID string) (map[string][]byte, error) {
	rows, err := db.QueryContext(ctx, `SELECT env_name,ciphertext FROM account_secret WHERE account_id=? AND node_id=?`, accountID, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (db *DB) PutUsage(ctx context.Context, accountID, window string, used, quota float64, resetsAt int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO account_usage(account_id,window,used,quota,resets_at,sampled_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(account_id,window) DO UPDATE SET used=excluded.used,quota=excluded.quota,resets_at=excluded.resets_at,sampled_at=excluded.sampled_at`,
		accountID, window, used, nullQuota(quota), nullInt(resetsAt), Now())
	return err
}

func nullQuota(q float64) any {
	if q == 0 {
		return nil
	}
	return q
}
func nullInt(i int64) any {
	if i == 0 {
		return nil
	}
	return i
}

func (db *DB) ListUsage(ctx context.Context) ([]Usage, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.id,a.label,u.window,u.used,COALESCE(u.quota,0),COALESCE(u.resets_at,0)
		FROM provider_account a LEFT JOIN account_usage u ON u.account_id=a.id ORDER BY a.created_at,u.window`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	idx := map[string]int{}
	out := []Usage{}
	for rows.Next() {
		var id, label string
		var w sql.NullString
		var used, quota sql.NullFloat64
		var resets int64
		if err := rows.Scan(&id, &label, &w, &used, &quota, &resets); err != nil {
			return nil, err
		}
		i, ok := idx[id]
		if !ok {
			i = len(out)
			idx[id] = i
			out = append(out, Usage{AccountID: id, Label: label, Windows: []UsageWindow{}})
		}
		if w.Valid {
			pct := 0.0
			if quota.Float64 > 0 {
				pct = used.Float64 / quota.Float64 * 100
			}
			out[i].Windows = append(out[i].Windows, UsageWindow{Window: w.String, Used: used.Float64, Quota: quota.Float64, Percent: pct, ResetsAt: resets})
		}
	}
	return out, rows.Err()
}

// ---------- projects ----------

func (db *DB) CreateProject(ctx context.Context, p Project) (Project, error) {
	if p.ID == "" {
		p.ID = NewID()
	}
	if p.UpstreamKind == "" {
		p.UpstreamKind = "none"
	}
	if p.DefaultBranch == "" {
		p.DefaultBranch = "main"
	}
	p.CreatedAt = Now()
	_, err := db.ExecContext(ctx, `INSERT INTO project(id,name,upstream_kind,upstream_url,default_branch,context,settings,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		p.ID, p.Name, p.UpstreamKind, nullStr(p.UpstreamURL), p.DefaultBranch, nullStr(p.Context), string(rawOr(p.Settings, "{}")), p.CreatedAt)
	return p, err
}

func (db *DB) GetProject(ctx context.Context, id string) (Project, error) {
	var p Project
	var url, c sql.NullString
	var set string
	err := db.QueryRowContext(ctx, `SELECT id,name,upstream_kind,upstream_url,default_branch,context,settings,created_at,
		(SELECT COUNT(*) FROM agent a WHERE a.project_id=project.id AND a.ended_at IS NULL) FROM project WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.UpstreamKind, &url, &p.DefaultBranch, &c, &set, &p.CreatedAt, &p.AgentCount)
	if err != nil {
		return p, notFound(err)
	}
	p.UpstreamURL, p.Context, p.Settings = url.String, c.String, json.RawMessage(set)
	p.Replicas, err = db.Replicas(ctx, id)
	return p, err
}

func (db *DB) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM project ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := []Project{}
	for _, id := range ids {
		p, err := db.GetProject(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (db *DB) UpdateProject(ctx context.Context, id string, name, branch, context *string, settings json.RawMessage) error {
	if name != nil {
		if _, err := db.ExecContext(ctx, `UPDATE project SET name=? WHERE id=?`, *name, id); err != nil {
			return err
		}
	}
	if branch != nil {
		if _, err := db.ExecContext(ctx, `UPDATE project SET default_branch=? WHERE id=?`, *branch, id); err != nil {
			return err
		}
	}
	if context != nil {
		if _, err := db.ExecContext(ctx, `UPDATE project SET context=? WHERE id=?`, *context, id); err != nil {
			return err
		}
	}
	if settings != nil {
		if _, err := db.ExecContext(ctx, `UPDATE project SET settings=? WHERE id=?`, string(settings), id); err != nil {
			return err
		}
	}
	return nil
}

func (db *DB) SetReplica(ctx context.Context, projectID, nodeID, repoPath string, origin bool) error {
	_, err := db.ExecContext(ctx, `INSERT INTO project_replica(project_id,node_id,repo_path,is_origin,synced_at) VALUES(?,?,?,?,?)
		ON CONFLICT(project_id,node_id) DO UPDATE SET repo_path=excluded.repo_path,synced_at=excluded.synced_at`, projectID, nodeID, repoPath, origin, Now())
	return err
}

func (db *DB) Replicas(ctx context.Context, projectID string) ([]Replica, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.node_id,n.name,COALESCE(r.synced_at,0),r.repo_path,r.is_origin FROM project_replica r JOIN node n ON n.id=r.node_id WHERE r.project_id=?`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Replica{}
	for rows.Next() {
		var r Replica
		if err := rows.Scan(&r.NodeID, &r.NodeName, &r.SyncedAt, &r.RepoPath, &r.IsOrigin); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---------- agents ----------

const agentSelect = `SELECT a.id,a.name,a.kind,a.avatar_seed,COALESCE(a.project_id,''),COALESCE(a.parent_id,''),a.node_id,n.name,a.account_id,pa.label,
	a.status,a.status_text,COALESCE(w.branch,''),COALESCE(w.path,''),COALESCE(a.context,''),a.settings,a.epoch,a.created_at,COALESCE(a.ended_at,0),
	(SELECT COUNT(*) FROM task t WHERE t.agent_id=a.id AND t.state='running')
	FROM agent a JOIN node n ON n.id=a.node_id JOIN provider_account pa ON pa.id=a.account_id
	LEFT JOIN worktree w ON w.agent_id=a.id AND w.state='active'`

func scanAgent(r interface{ Scan(...any) error }) (Agent, error) {
	var a Agent
	var set string
	err := r.Scan(&a.ID, &a.Name, &a.Kind, &a.AvatarSeed, &a.ProjectID, &a.ParentID, &a.NodeID, &a.NodeName, &a.AccountID, &a.AccountLabel,
		&a.Status, &a.StatusText, &a.Branch, &a.WorktreePath, &a.Context, &set, &a.Epoch, &a.CreatedAt, &a.EndedAt, &a.TasksRunning)
	a.Settings = json.RawMessage(set)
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
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_project(agent_id,project_id) VALUES(?,?)`, a.ID, pid); err != nil {
			return a, err
		}
	}
	if a.ProjectID != "" {
		tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_project(agent_id,project_id) VALUES(?,?)`, a.ID, a.ProjectID)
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
	rows, err := db.QueryContext(ctx, `SELECT project_id FROM agent_project WHERE agent_id=? ORDER BY project_id`, id)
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
		_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO agent_project(agent_id,project_id) VALUES(?,?)`, id, projectID)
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

func (db *DB) LatestSession(ctx context.Context, agentID string) (Session, error) {
	var s Session
	var ps sql.NullString
	err := db.QueryRowContext(ctx, `SELECT id,agent_id,provider_session_id,started_at FROM session WHERE agent_id=? ORDER BY started_at DESC, id DESC LIMIT 1`, agentID).
		Scan(&s.ID, &s.AgentID, &ps, &s.StartedAt)
	s.ProviderSessionID = ps.String
	return s, notFound(err)
}

func (db *DB) SetProviderSession(ctx context.Context, sessionID, providerID string) error {
	_, err := db.ExecContext(ctx, `UPDATE session SET provider_session_id=? WHERE id=?`, providerID, sessionID)
	return err
}

func (db *DB) AddMessage(ctx context.Context, sessionID, role string, content any) (Message, error) {
	b, err := json.Marshal(content)
	if err != nil {
		return Message{}, err
	}
	m := Message{ID: NewID(), SessionID: sessionID, Role: role, Content: b, CreatedAt: Now()}
	err = db.QueryRowContext(ctx, `INSERT INTO message(id,session_id,seq,role,content,created_at)
		VALUES(?,?,COALESCE((SELECT MAX(m2.seq) FROM message m2 JOIN session s2 ON s2.id=m2.session_id
		WHERE s2.agent_id=(SELECT agent_id FROM session WHERE id=?)),0)+1,?,?,?) RETURNING seq, (SELECT agent_id FROM session WHERE id=?)`,
		m.ID, sessionID, sessionID, role, string(b), m.CreatedAt, sessionID).Scan(&m.Seq, &m.AgentID)
	return m, err
}

// ListMessages returns messages of every session of an agent in order (seq is per agent).
func (db *DB) ListMessages(ctx context.Context, agentID string, afterSeq, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := db.QueryContext(ctx, `SELECT m.id,m.session_id,s.agent_id,m.seq,m.role,m.content,m.created_at
		FROM message m JOIN session s ON s.id=m.session_id WHERE s.agent_id=? AND m.seq>? ORDER BY m.seq LIMIT ?`, agentID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var c string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.AgentID, &m.Seq, &m.Role, &c, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Content = json.RawMessage(c)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---------- attachments ----------

func (db *DB) PutAttachment(ctx context.Context, mime string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:])
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM attachment WHERE sha256=? AND mime=?`, h, mime).Scan(&id)
	if err == nil {
		return id, nil
	}
	id = NewID()
	_, err = db.ExecContext(ctx, `INSERT INTO attachment(id,mime,sha256,data,created_at) VALUES(?,?,?,?,?)`, id, mime, h, data, Now())
	return id, err
}

func (db *DB) GetAttachment(ctx context.Context, id string) (Attachment, error) {
	a := Attachment{ID: id}
	err := db.QueryRowContext(ctx, `SELECT mime,data FROM attachment WHERE id=?`, id).Scan(&a.Mime, &a.Data)
	return a, notFound(err)
}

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

func (db *DB) LastEventID(ctx context.Context) int64 {
	var id sql.NullInt64
	db.QueryRowContext(ctx, `SELECT MAX(id) FROM event`).Scan(&id)
	return id.Int64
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

// DueWakeups returns and marks done all wakeups due at or before now.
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
