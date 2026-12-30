package store

import (
	"context"
	"crypto/sha256"
	"strings"
)

// VaultSecret is the shared half of a vault secret; the value lives sealed in vault_secret_value.
type VaultSecret struct {
	ID          string  `json:"id"`
	ProjectID   *string `json:"project_id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Expose      bool    `json:"expose"`
	Mode        string  `json:"mode"`    // auto | on_demand | ask
	Kittens     bool    `json:"kittens"` // false: agent-kind cats are denied
	HasValue    bool    `json:"has_value"`
	CreatedAt   int64   `json:"-"`
	UpdatedAt   int64   `json:"updated_at"`
}

const vaultCols = `s.id,s.project_id,s.name,s.description,s.expose,s.mode,s.kittens,s.created_at,s.updated_at,
	EXISTS(SELECT 1 FROM vault_secret_value v WHERE v.secret_id=s.id AND v.node_id=?)`

func scanVault(sc interface{ Scan(...any) error }) (VaultSecret, error) {
	var v VaultSecret
	var exp, kit int
	err := sc.Scan(&v.ID, &v.ProjectID, &v.Name, &v.Description, &exp, &v.Mode, &kit, &v.CreatedAt, &v.UpdatedAt, &v.HasValue)
	v.Expose, v.Kittens = exp != 0, kit != 0
	return v, err
}

// ErrDuplicate: a unique constraint refused the write.
func IsUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// VaultSecretID is the id of the secret (scope, name): derived, so the same name created on two nodes is one row
// that merges by LWW instead of two rows that collide on the unique (scope, name) index when synced. Looks like a ULID.
func VaultSecretID(projectID, name string) string {
	h := sha256.Sum256([]byte("vault_secret\x00" + projectID + "\x00" + name))
	const alpha = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	out := make([]byte, 26)
	var acc, bits, n int
	for _, b := range h[:17] {
		acc, bits = acc<<8|int(b), bits+8
		for bits >= 5 && n < 26 {
			bits -= 5
			out[n] = alpha[acc>>bits&31]
			n++
		}
		acc &= 1<<bits - 1
	}
	return string(out)
}

func (db *DB) CreateVaultSecret(ctx context.Context, v VaultSecret) (VaultSecret, error) {
	scope := ""
	pid := any(nil)
	if v.ProjectID != nil {
		pid, scope = *v.ProjectID, *v.ProjectID
	}
	v.ID, v.CreatedAt, v.UpdatedAt = VaultSecretID(scope, v.Name), Now(), Now()
	_, err := db.ExecContext(ctx, `INSERT INTO vault_secret(id,project_id,name,description,expose,mode,kittens,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		v.ID, pid, v.Name, v.Description, b2i(v.Expose), v.Mode, b2i(v.Kittens), v.CreatedAt, v.UpdatedAt)
	return v, err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (db *DB) GetVaultSecret(ctx context.Context, id, nodeID string) (VaultSecret, error) {
	v, err := scanVault(db.QueryRowContext(ctx, `SELECT `+vaultCols+` FROM vault_secret s WHERE s.id=?`, nodeID, id))
	return v, notFound(err)
}

// ListVaultSecrets lists one scope (projectID "" = global).
func (db *DB) ListVaultSecrets(ctx context.Context, projectID, nodeID string) ([]VaultSecret, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+vaultCols+` FROM vault_secret s WHERE COALESCE(s.project_id,'')=? ORDER BY s.name`, nodeID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VaultSecret{}
	for rows.Next() {
		v, err := scanVault(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// UpdateVaultSecret changes the shared columns (description, expose, mode, kittens).
func (db *DB) UpdateVaultSecret(ctx context.Context, v VaultSecret) error {
	_, err := db.ExecContext(ctx, `UPDATE vault_secret SET description=?,expose=?,mode=?,kittens=?,updated_at=? WHERE id=?`,
		v.Description, b2i(v.Expose), v.Mode, b2i(v.Kittens), Now(), v.ID)
	return err
}

func (db *DB) DeleteVaultSecret(ctx context.Context, id string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM vault_secret WHERE id=?`, id); err != nil {
		return err
	}
	return db.DeleteSecretVersion(ctx, "vault_secret", id)
}

// PutVaultValue stores the (already sealed) value for this node and bumps the secret's sync version.
func (db *DB) PutVaultValue(ctx context.Context, id, nodeID string, ciphertext []byte) error {
	now := Now()
	if _, err := db.ExecContext(ctx, `INSERT INTO vault_secret_value(secret_id,node_id,ciphertext,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(secret_id,node_id) DO UPDATE SET ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`, id, nodeID, ciphertext, now); err != nil {
		return err
	}
	return db.SetSecretVersion(ctx, "vault_secret", id, "", now)
}

func (db *DB) VaultValue(ctx context.Context, id, nodeID string) ([]byte, error) {
	var b []byte
	err := db.QueryRowContext(ctx, `SELECT ciphertext FROM vault_secret_value WHERE secret_id=? AND node_id=?`, id, nodeID).Scan(&b)
	return b, notFound(err)
}

// VaultSecretsFor returns the secrets a cat of projectID may be given: the project's own and the global ones
// (projectID "" = global only), each with this node's sealed value; rows without a value are left out.
func (db *DB) VaultSecretsFor(ctx context.Context, projectID, nodeID string) ([]VaultSecret, map[string][]byte, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+vaultCols+`, (SELECT ciphertext FROM vault_secret_value v WHERE v.secret_id=s.id AND v.node_id=?)
		FROM vault_secret s WHERE s.project_id IS NULL OR s.project_id=? ORDER BY s.project_id IS NOT NULL, s.name`, nodeID, nodeID, projectID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []VaultSecret
	cts := map[string][]byte{}
	for rows.Next() {
		var v VaultSecret
		var exp, kit int
		var ct []byte
		if err := rows.Scan(&v.ID, &v.ProjectID, &v.Name, &v.Description, &exp, &v.Mode, &kit, &v.CreatedAt, &v.UpdatedAt, &v.HasValue, &ct); err != nil {
			return nil, nil, err
		}
		v.Expose, v.Kittens = exp != 0, kit != 0
		if ct != nil {
			out = append(out, v)
			cts[v.ID] = ct
		}
	}
	return out, cts, rows.Err()
}

// ListVaultSecretsFor lists the global secrets and those of projectID (global first), values not loaded.
func (db *DB) ListVaultSecretsFor(ctx context.Context, projectID, nodeID string) ([]VaultSecret, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+vaultCols+` FROM vault_secret s WHERE s.project_id IS NULL OR s.project_id=? ORDER BY s.project_id IS NOT NULL, s.name`, nodeID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VaultSecret
	for rows.Next() {
		v, err := scanVault(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VaultSecretsNamed returns every secret called name, in any scope (to log a denied fetch against the secret the
// cat could not have: another project's).
func (db *DB) VaultSecretsNamed(ctx context.Context, name, nodeID string) ([]VaultSecret, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+vaultCols+` FROM vault_secret s WHERE s.name=? ORDER BY s.project_id`, nodeID, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VaultSecret
	for rows.Next() {
		v, err := scanVault(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VaultAccess is one on-demand fetch of a vault secret by a cat (node-local; never a value).
type VaultAccess struct {
	ID        string  `json:"id"`
	SecretID  *string `json:"secret_id"`
	Name      string  `json:"name"`
	ProjectID *string `json:"project_id"`
	AgentID   string  `json:"agent_id"`
	AgentName string  `json:"agent_name"`
	Reason    string  `json:"reason"`
	Outcome   string  `json:"outcome"` // granted | denied
	Asked     bool    `json:"asked"`
	Why       string  `json:"why,omitempty"`
	At        int64   `json:"at"`
}

// vaultAccessKeep is how many entries are kept per secret (and for unknown names, per name).
const vaultAccessKeep = 200

// AddVaultAccess records a fetch and prunes the oldest entries of the same secret (or name) beyond vaultAccessKeep.
func (db *DB) AddVaultAccess(ctx context.Context, a VaultAccess) (VaultAccess, error) {
	a.ID = NewID()
	if a.At == 0 {
		a.At = Now()
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO vault_access(id,secret_id,name,project_id,agent_id,agent_name,reason,outcome,asked,why,at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.SecretID, a.Name, a.ProjectID, a.AgentID, a.AgentName, a.Reason, a.Outcome, b2i(a.Asked), a.Why, a.At); err != nil {
		return a, err
	}
	if a.SecretID != nil {
		db.ExecContext(ctx, `DELETE FROM vault_access WHERE secret_id=? AND id NOT IN (SELECT id FROM vault_access WHERE secret_id=? ORDER BY at DESC, id DESC LIMIT ?)`,
			*a.SecretID, *a.SecretID, vaultAccessKeep)
	} else {
		db.ExecContext(ctx, `DELETE FROM vault_access WHERE secret_id IS NULL AND name=? AND id NOT IN (SELECT id FROM vault_access WHERE secret_id IS NULL AND name=? ORDER BY at DESC, id DESC LIMIT ?)`,
			a.Name, a.Name, vaultAccessKeep)
	}
	return a, nil
}

// ListVaultAccess returns the newest entries of one secret, newest first.
func (db *DB) ListVaultAccess(ctx context.Context, secretID string, limit int) ([]VaultAccess, error) {
	if limit <= 0 || limit > vaultAccessKeep {
		limit = vaultAccessKeep
	}
	rows, err := db.QueryContext(ctx, `SELECT id,secret_id,name,project_id,agent_id,agent_name,reason,outcome,asked,why,at FROM vault_access
		WHERE secret_id=? ORDER BY at DESC, id DESC LIMIT ?`, secretID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VaultAccess{}
	for rows.Next() {
		var a VaultAccess
		var asked int
		if err := rows.Scan(&a.ID, &a.SecretID, &a.Name, &a.ProjectID, &a.AgentID, &a.AgentName, &a.Reason, &a.Outcome, &asked, &a.Why, &a.At); err != nil {
			return nil, err
		}
		a.Asked = asked != 0
		out = append(out, a)
	}
	return out, rows.Err()
}
