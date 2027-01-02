package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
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

// TouchNode records a successful poll of peer id: its capabilities and last_seen_at. It only updates (false when the
// row is gone): a poll that listed the node before DELETE /nodes/{id} must not create it again.
func (db *DB) TouchNode(ctx context.Context, id string, caps json.RawMessage, seen int64) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE node SET capabilities=?, last_seen_at=? WHERE id=? AND is_self=0`, string(rawOr(caps, "{}")), seen, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// AdoptNode makes a node that registered itself with us (POST /mesh/register) a peer: it inserts its row (no pairing
// key: calls to it are signed) or, for an existing row, fills in a missing URL (a sync stub, or a row created before
// the node told us its address) and refreshes its capabilities. A row paired by hand keeps its URL, name and key. A
// removed node id (node_unpaired) is neither inserted nor updated, checked in the same statement. created reports a
// new row.
func (db *DB) AdoptNode(ctx context.Context, n Node) (created bool, err error) {
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node WHERE id=?`, n.ID).Scan(&exists); err != nil {
		return false, err
	}
	caps := string(rawOr(n.Capabilities, "{}"))
	res, err := db.ExecContext(ctx, `INSERT INTO node(id,name,is_self,url,auth_token,capabilities,last_seen_at,created_at)
		SELECT ?,?,0,?,NULL,?,NULL,? WHERE NOT EXISTS (SELECT 1 FROM node_unpaired WHERE node_id=?)
		ON CONFLICT(id) DO UPDATE SET url=COALESCE(NULLIF(node.url,''),excluded.url),
		capabilities=CASE WHEN excluded.capabilities='{}' THEN node.capabilities ELSE excluded.capabilities END
		WHERE node.is_self=0`,
		n.ID, n.Name, nullStr(n.URL), caps, Now(), n.ID)
	if err != nil {
		return false, err
	}
	rows, _ := res.RowsAffected()
	return exists == 0 && rows > 0, nil
}

// DeleteNode unpairs a peer in one transaction: its row, sync peer state and pinned key go, and the id is recorded in
// node_unpaired so that no background path pins its key again (PinNodeKey refuses it). Only pairing by hand lifts that
// (ClearNodeUnpaired). The self row is never deleted.
func (db *DB) DeleteNode(ctx context.Context, id string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var self bool
	if err := tx.QueryRowContext(ctx, `SELECT is_self FROM node WHERE id=?`, id).Scan(&self); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if self {
		return nil
	}
	for _, q := range []string{`DELETE FROM node WHERE id=?`, `DELETE FROM sync_peer WHERE node_id=?`, `DELETE FROM node_key WHERE node_id=?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO node_unpaired(node_id,unpaired_at) VALUES(?,?)`, id, Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearNodeUnpaired accepts a removed node id again. Only pairing by hand (POST /nodes) calls it.
func (db *DB) ClearNodeUnpaired(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM node_unpaired WHERE node_id=?`, id)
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
	_, err := db.ExecContext(ctx, `INSERT INTO provider_account(id,provider,protocol,label,credential_kind,command,env,settings,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Provider, a.Protocol, a.Label, a.CredentialKind, a.Command, string(rawOr(a.Env, "{}")), string(rawOr(a.Settings, "{}")), a.CreatedAt)
	if err == nil && string(rawOr(a.Env, "{}")) != "{}" {
		err = db.SetSecretVersion(ctx, "account_env", a.ID, "", a.CreatedAt)
	}
	return a, err
}

func (db *DB) SetAccountNode(ctx context.Context, accountID, nodeID, home, status string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO account_node(account_id,node_id,home_path,status) VALUES(?,?,?,?)
		ON CONFLICT(account_id,node_id) DO UPDATE SET home_path=excluded.home_path,status=excluded.status`, accountID, nodeID, home, status)
	return err
}

func (db *DB) accountNodes(ctx context.Context, accountID, prov string) ([]AccountNode, error) {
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
		x.Readiness, x.Hint = Readiness(x.Status), readinessHint(x.Status, prov, x.NodeName)
		out = append(out, x)
	}
	return out, rows.Err()
}

func (db *DB) GetAccount(ctx context.Context, id string) (Account, error) {
	var a Account
	var env, settings string
	err := db.QueryRowContext(ctx, `SELECT id,provider,protocol,label,credential_kind,command,env,settings,created_at FROM provider_account WHERE id=?`, id).
		Scan(&a.ID, &a.Provider, &a.Protocol, &a.Label, &a.CredentialKind, &a.Command, &env, &settings, &a.CreatedAt)
	if err != nil {
		return a, notFound(err)
	}
	a.Env = json.RawMessage(env)
	a.Settings = json.RawMessage(settings)
	var meter struct {
		Node string `json:"meter_node_id"`
	}
	if json.Unmarshal(a.Settings, &meter) == nil {
		a.MeterNodeID = meter.Node
	}
	a.Nodes, err = db.accountNodes(ctx, id, a.Provider)
	return a, err
}

// SetAccountMeterNode names the account's meter node (settings.meter_node_id), leaving its other settings alone.
func (db *DB) SetAccountMeterNode(ctx context.Context, id, nodeID string) error {
	_, err := db.ExecContext(ctx, `UPDATE provider_account SET settings=json_set(CASE WHEN json_valid(settings) THEN settings ELSE '{}' END,'$.meter_node_id',?) WHERE id=?`, nodeID, id)
	return err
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

// SetAccountSettings replaces an account's settings.
func (db *DB) SetAccountSettings(ctx context.Context, id string, settings json.RawMessage) error {
	_, err := db.ExecContext(ctx, `UPDATE provider_account SET settings=? WHERE id=?`, string(rawOr(settings, "{}")), id)
	return err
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
	if err == nil {
		err = db.DeleteSecretVersion(ctx, "account_secret", id)
	}
	if err == nil {
		err = db.DeleteSecretVersion(ctx, "account_env", id)
	}
	return err
}

// PutSecret stores an (already encrypted) secret for an account/node.
func (db *DB) PutSecret(ctx context.Context, accountID, nodeID, env string, ciphertext []byte) error {
	_, err := db.ExecContext(ctx, `INSERT INTO account_secret(account_id,node_id,env_name,ciphertext,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(account_id,node_id,env_name) DO UPDATE SET ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`,
		accountID, nodeID, env, ciphertext, Now())
	if err != nil {
		return err
	}
	return db.SetSecretVersion(ctx, "account_secret", accountID, env, Now())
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

// usageRefresh is how old an unchanged usage sample must be before it is written (and synced) again.
const usageRefresh = 5 * time.Minute

// PutUsage stores a usage sample. An unchanged one (same used, quota and reset) is skipped while the stored sample is
// younger than usageRefresh, to keep the oplog small.
func (db *DB) PutUsage(ctx context.Context, accountID, window string, used, quota float64, resetsAt int64) error {
	now := clock.Or(db.Clock).Now().UnixMilli()
	_, err := db.ExecContext(ctx, `INSERT INTO account_usage(account_id,window,used,quota,resets_at,sampled_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(account_id,window) DO UPDATE SET used=excluded.used,quota=excluded.quota,resets_at=excluded.resets_at,sampled_at=excluded.sampled_at
		WHERE used IS NOT excluded.used OR quota IS NOT excluded.quota OR resets_at IS NOT excluded.resets_at OR sampled_at<=excluded.sampled_at-?`,
		accountID, window, used, nullQuota(quota), nullInt(resetsAt), now, usageRefresh.Milliseconds())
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
	_, err := db.ExecContext(ctx, `INSERT INTO project(id,name,upstream_kind,upstream_url,default_branch,context,settings,created_at,git_credential_id) VALUES(?,?,?,?,?,?,?,?,?)`,
		p.ID, p.Name, p.UpstreamKind, nullStr(p.UpstreamURL), p.DefaultBranch, nullStr(p.Context), string(rawOr(p.Settings, "{}")), p.CreatedAt, p.GitCredentialID)
	return p, err
}

func (db *DB) GetProject(ctx context.Context, id string) (Project, error) {
	var p Project
	var url, c, gc sql.NullString
	var set string
	err := db.QueryRowContext(ctx, `SELECT id,name,upstream_kind,upstream_url,default_branch,context,settings,created_at,
		(SELECT COUNT(*) FROM agent a WHERE a.project_id=project.id AND a.ended_at IS NULL),git_credential_id FROM project WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.UpstreamKind, &url, &p.DefaultBranch, &c, &set, &p.CreatedAt, &p.AgentCount, &gc)
	if err != nil {
		return p, notFound(err)
	}
	p.UpstreamURL, p.Context, p.Settings = url.String, c.String, json.RawMessage(set)
	if gc.Valid {
		p.GitCredentialID = &gc.String
	}
	p.GitCredential = db.ResolveGitCredential(ctx, p)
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
