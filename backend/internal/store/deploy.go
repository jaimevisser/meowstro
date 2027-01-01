package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// Deploy states (deploy.state).
const (
	DeployAsking     = "asking"     // the "Restart now?" Hairball is open
	DeployLater      = "later"      // the user said Later (or dismissed it); its requests join the next deploy
	DeployApproved   = "approved"   // the user said yes; it runs as soon as the node is idle
	DeployInstalling = "installing" // backup done, installer started; verified on the next node start
	DeployVerified   = "verified"
	DeployFailed     = "failed"
)

// DeployCheck is one post-restart verification step.
type DeployCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Deploy is one batched restart of this node's app (core/deploy).
type Deploy struct {
	ID             string        `json:"id"`
	State          string        `json:"state"`
	FeedID         string        `json:"feed_id"`
	SHA            string        `json:"sha"`
	RunningVersion string        `json:"running_version"`
	Worktree       string        `json:"worktree"`
	BackupPath     string        `json:"backup_path"`
	LogPath        string        `json:"log_path"`
	InstallerPID   int           `json:"installer_pid"`
	Error          string        `json:"error"`
	Checks         []DeployCheck `json:"checks"`
	CreatedAt      int64         `json:"created_at"`
	StartedAt      int64         `json:"started_at"`
	FinishedAt     int64         `json:"finished_at"`
}

// DeployRequest is one request_deploy call.
type DeployRequest struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	Reason    string `json:"reason"`
	DeployID  string `json:"deploy_id"`
	CreatedAt int64  `json:"created_at"`
}

const deploySelect = `SELECT id,state,feed_id,sha,running_version,worktree,backup_path,log_path,installer_pid,error,checks,created_at,started_at,finished_at FROM deploy`

func scanDeploy(r interface{ Scan(...any) error }) (Deploy, error) {
	var d Deploy
	var checks string
	err := r.Scan(&d.ID, &d.State, &d.FeedID, &d.SHA, &d.RunningVersion, &d.Worktree, &d.BackupPath, &d.LogPath, &d.InstallerPID, &d.Error,
		&checks, &d.CreatedAt, &d.StartedAt, &d.FinishedAt)
	d.Checks = []DeployCheck{}
	if err == nil && checks != "" {
		_ = json.Unmarshal([]byte(checks), &d.Checks)
	}
	return d, err
}

// AddDeployRequest stores a pending request.
func (db *DB) AddDeployRequest(ctx context.Context, agentID, reason string) (DeployRequest, error) {
	r := DeployRequest{ID: NewID(), AgentID: agentID, Reason: reason, CreatedAt: Now()}
	_, err := db.ExecContext(ctx, `INSERT INTO deploy_request(id,agent_id,reason,deploy_id,created_at) VALUES(?,?,?,'',?)`, r.ID, r.AgentID, r.Reason, r.CreatedAt)
	return r, err
}

// DeployRequests lists the requests of a deploy ("" = the pending ones), oldest first.
func (db *DB) DeployRequests(ctx context.Context, deployID string) ([]DeployRequest, error) {
	return db.deployRequests(ctx, `deploy_id=?`, deployID)
}

func (db *DB) deployRequests(ctx context.Context, where string, args ...any) ([]DeployRequest, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,agent_id,reason,deploy_id,created_at FROM deploy_request WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeployRequest
	for rows.Next() {
		var r DeployRequest
		if err := rows.Scan(&r.ID, &r.AgentID, &r.Reason, &r.DeployID, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateDeploy stores a new deploy in state asking and attaches every pending request to it (one transaction).
func (db *DB) CreateDeploy(ctx context.Context, d Deploy) (Deploy, error) {
	if d.ID == "" {
		d.ID = NewID()
	}
	d.CreatedAt = Now()
	if d.State == "" {
		d.State = DeployAsking
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO deploy(id,state,feed_id,sha,running_version,created_at) VALUES(?,?,?,?,?,?)`,
		d.ID, d.State, d.FeedID, d.SHA, d.RunningVersion, d.CreatedAt); err != nil {
		return d, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE deploy_request SET deploy_id=? WHERE `+pendingWhere, d.ID); err != nil {
		return d, err
	}
	return d, tx.Commit()
}

// pendingWhere selects the requests no deploy has taken: new ones (deploy_id ”) and those of a deploy the user put
// off (state later), which ride along with the next one.
const pendingWhere = `(deploy_id='' OR deploy_id IN (SELECT id FROM deploy WHERE state='later'))`

// PendingDeployRequests lists the new and the put-off requests, oldest first.
func (db *DB) PendingDeployRequests(ctx context.Context) ([]DeployRequest, error) {
	return db.deployRequests(ctx, pendingWhere)
}

// AttachPendingDeployRequests moves the pending requests onto a deploy (requests made while its Hairball was open).
func (db *DB) AttachPendingDeployRequests(ctx context.Context, deployID string) error {
	_, err := db.ExecContext(ctx, `UPDATE deploy_request SET deploy_id=? WHERE `+pendingWhere, deployID)
	return err
}

// GetDeploy reads one deploy.
func (db *DB) GetDeploy(ctx context.Context, id string) (Deploy, error) {
	d, err := scanDeploy(db.QueryRowContext(ctx, deploySelect+` WHERE id=?`, id))
	return d, notFound(err)
}

// DeployByFeed finds the deploy whose Hairball is feedID.
func (db *DB) DeployByFeed(ctx context.Context, feedID string) (Deploy, bool) {
	if feedID == "" {
		return Deploy{}, false
	}
	d, err := scanDeploy(db.QueryRowContext(ctx, deploySelect+` WHERE feed_id=?`, feedID))
	return d, err == nil
}

// DeploysIn lists the deploys in any of the given states, oldest first.
func (db *DB) DeploysIn(ctx context.Context, states ...string) ([]Deploy, error) {
	if len(states) == 0 {
		return nil, nil
	}
	args := make([]any, len(states))
	for i, s := range states {
		args[i] = s
	}
	rows, err := db.QueryContext(ctx, deploySelect+` WHERE state IN (?`+strings.Repeat(",?", len(states)-1)+`) ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deploy
	for rows.Next() {
		d, err := scanDeploy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// LatestDeploy is the newest deploy (ErrNotFound when there is none).
func (db *DB) LatestDeploy(ctx context.Context) (Deploy, error) {
	d, err := scanDeploy(db.QueryRowContext(ctx, deploySelect+` ORDER BY created_at DESC, id DESC LIMIT 1`))
	return d, notFound(err)
}

// UpdateDeploy writes every mutable field of d (state, feed, sha, paths, pid, error, checks, times).
func (db *DB) UpdateDeploy(ctx context.Context, d Deploy) error {
	checks, _ := json.Marshal(d.Checks)
	if d.Checks == nil {
		checks = []byte("[]")
	}
	res, err := db.ExecContext(ctx, `UPDATE deploy SET state=?,feed_id=?,sha=?,running_version=?,worktree=?,backup_path=?,log_path=?,installer_pid=?,error=?,checks=?,started_at=?,finished_at=? WHERE id=?`,
		d.State, d.FeedID, d.SHA, d.RunningVersion, d.Worktree, d.BackupPath, d.LogPath, d.InstallerPID, d.Error, string(checks), d.StartedAt, d.FinishedAt, d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TransitionDeploy moves a deploy from one state to another only if it is still in from (a compare-and-set, so a
// late Hairball answer cannot revive a deploy that moved on). It reports whether it did.
func (db *DB) TransitionDeploy(ctx context.Context, id, from, to string) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE deploy SET state=? WHERE id=? AND state=?`, to, id, from)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// BackupTo writes a consistent copy of the database to path (VACUUM INTO: a transactionally consistent snapshot
// taken through the node's own connection, the same result as sqlite3's .backup). path must not exist.
func (db *DB) BackupTo(ctx context.Context, path string) error {
	_, err := db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// IntegrityCheck opens the SQLite file at path read-only and runs PRAGMA integrity_check; "" means ok,
// otherwise the reported problems.
func IntegrityCheck(ctx context.Context, path string) (string, error) {
	c, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return "", err
	}
	defer c.Close()
	rows, err := c.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return "", err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(out) == 1 && out[0] == "ok" {
		return "", nil
	}
	if len(out) == 0 {
		return "integrity_check returned nothing", nil
	}
	return strings.Join(out, "; "), nil
}

// MigrationStatus compares the migrations built into this binary with schema_migrations: the names that are built
// in but not recorded (empty = the schema is current).
func (db *DB) MigrationStatus(ctx context.Context) (total int, missing []string, err error) {
	files, err := readMigrations(migrationFiles())
	if err != nil {
		return 0, nil, err
	}
	applied := map[string]bool{}
	rows, err := db.QueryContext(ctx, `SELECT name FROM schema_migrations`)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return 0, nil, err
		}
		applied[n] = true
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	for _, f := range files {
		if !applied[f.name] {
			missing = append(missing, f.name)
		}
	}
	return len(files), missing, nil
}
