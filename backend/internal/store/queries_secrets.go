package store

import (
	"context"
	"database/sql"
	"errors"
)

// Envelope is a secret sealed to one recipient node (sync stage 4b).
type Envelope struct {
	Kind          string `json:"kind"`
	OwnerID       string `json:"owner_id"`
	EnvName       string `json:"env_name"`
	RecipientNode string `json:"recipient_node"`
	SenderNode    string `json:"sender_node"`
	Version       int64  `json:"version"`
	Ciphertext    []byte `json:"ciphertext"`
	Sig           []byte `json:"sig"`
	UpdatedAt     int64  `json:"-"`
}

func (db *DB) SecretVersion(ctx context.Context, kind, owner, env string) int64 {
	var v int64
	err := db.QueryRowContext(ctx, `SELECT version FROM secret_version WHERE kind=? AND owner_id=? AND env_name=?`, kind, owner, env).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	return v
}

func (db *DB) SetSecretVersion(ctx context.Context, kind, owner, env string, version int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO secret_version(kind,owner_id,env_name,version) VALUES(?,?,?,?)
		ON CONFLICT(kind,owner_id,env_name) DO UPDATE SET version=excluded.version`, kind, owner, env, version)
	return err
}

func (db *DB) DeleteSecretVersion(ctx context.Context, kind, owner string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM secret_version WHERE kind=? AND owner_id=?`, kind, owner)
	return err
}

// EnvelopeVersion is the version of the envelope held for the recipient (0 = none).
func (db *DB) EnvelopeVersion(ctx context.Context, kind, owner, env, recipient string) int64 {
	var v int64
	_ = db.QueryRowContext(ctx, `SELECT version FROM secret_envelope WHERE kind=? AND owner_id=? AND env_name=? AND recipient_node=?`, kind, owner, env, recipient).Scan(&v)
	return v
}

func (db *DB) PutEnvelope(ctx context.Context, e Envelope) error {
	_, err := db.ExecContext(ctx, `INSERT INTO secret_envelope(kind,owner_id,env_name,recipient_node,sender_node,version,ciphertext,sig,updated_at) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(kind,owner_id,env_name,recipient_node) DO UPDATE SET sender_node=excluded.sender_node,version=excluded.version,ciphertext=excluded.ciphertext,sig=excluded.sig,updated_at=excluded.updated_at`,
		e.Kind, e.OwnerID, e.EnvName, e.RecipientNode, e.SenderNode, e.Version, e.Ciphertext, e.Sig, Now())
	return err
}

// EnvelopesFor lists the envelopes addressed to one node. Nothing else is ever selected for a peer.
func (db *DB) EnvelopesFor(ctx context.Context, recipient string) ([]Envelope, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind,owner_id,env_name,recipient_node,sender_node,version,ciphertext,sig FROM secret_envelope WHERE recipient_node=? ORDER BY kind,owner_id,env_name`, recipient)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Envelope{}
	for rows.Next() {
		var e Envelope
		if err := rows.Scan(&e.Kind, &e.OwnerID, &e.EnvName, &e.RecipientNode, &e.SenderNode, &e.Version, &e.Ciphertext, &e.Sig); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PruneEnvelopes deletes the envelopes of a recipient that are not in keep ("kind|owner|env").
func (db *DB) PruneEnvelopes(ctx context.Context, recipient string, keep map[string]bool) error {
	es, err := db.EnvelopesFor(ctx, recipient)
	if err != nil {
		return err
	}
	for _, e := range es {
		if !keep[e.Kind+"|"+e.OwnerID+"|"+e.EnvName] {
			if _, err := db.ExecContext(ctx, `DELETE FROM secret_envelope WHERE kind=? AND owner_id=? AND env_name=? AND recipient_node=?`, e.Kind, e.OwnerID, e.EnvName, recipient); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteEnvelopesFor drops everything sealed for a node (it was unpaired).
func (db *DB) DeleteEnvelopesFor(ctx context.Context, nodeID string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM secret_envelope WHERE recipient_node=?`, nodeID)
	return err
}

// AccountSecretRow is one sealed account secret of this node.
type AccountSecretRow struct {
	AccountID, EnvName string
	Ciphertext         []byte
	UpdatedAt          int64
}

func (db *DB) OwnAccountSecrets(ctx context.Context, nodeID string) ([]AccountSecretRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT account_id,env_name,ciphertext,updated_at FROM account_secret WHERE node_id=?`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccountSecretRow
	for rows.Next() {
		var r AccountSecretRow
		if err := rows.Scan(&r.AccountID, &r.EnvName, &r.Ciphertext, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type GitSecretRow struct {
	CredentialID string
	Ciphertext   []byte
	UpdatedAt    int64
}

func (db *DB) OwnGitSecrets(ctx context.Context, nodeID string) ([]GitSecretRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT credential_id,ciphertext,updated_at FROM git_credential_secret WHERE node_id=?`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GitSecretRow
	for rows.Next() {
		var r GitSecretRow
		if err := rows.Scan(&r.CredentialID, &r.Ciphertext, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AccountEnvs returns the non-empty free-form env JSON of every account.
func (db *DB) AccountEnvs(ctx context.Context) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,env FROM provider_account WHERE env<>'{}' AND env<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, env string
		if err := rows.Scan(&id, &env); err != nil {
			return nil, err
		}
		out[id] = env
	}
	return out, rows.Err()
}

// SetAccountEnv sets the env of an existing account (a received envelope); false = no such account here.
func (db *DB) SetAccountEnv(ctx context.Context, id, env string) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE provider_account SET env=? WHERE id=?`, env, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetMcpSecret sets the env or headers JSON of an existing MCP server (a received envelope).
func (db *DB) SetMcpSecret(ctx context.Context, name, field, value string) (bool, error) {
	if field != "env" && field != "headers" {
		return false, errors.New("bad field")
	}
	res, err := db.ExecContext(ctx, `UPDATE mcp_server SET `+field+`=? WHERE name=?`, value, name)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// HasRow reports whether a row of table (git_credential, provider_account) with that id exists.
func (db *DB) HasRow(ctx context.Context, table, id string) bool {
	if table != "git_credential" && table != "provider_account" && table != "vault_secret" {
		return false
	}
	var n int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id=?`, id).Scan(&n)
	return n > 0
}

type SecretVersionRow struct {
	Kind, OwnerID, EnvName string
	Version                int64
}

func (db *DB) ListSecretVersions(ctx context.Context) ([]SecretVersionRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind,owner_id,env_name,version FROM secret_version ORDER BY kind,owner_id,env_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretVersionRow
	for rows.Next() {
		var r SecretVersionRow
		if err := rows.Scan(&r.Kind, &r.OwnerID, &r.EnvName, &r.Version); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HasAccountSecret reports whether nodeID holds a sealed token of the account.
func (db *DB) HasAccountSecret(ctx context.Context, accountID, nodeID string) bool {
	var n int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM account_secret WHERE account_id=? AND node_id=?`, accountID, nodeID).Scan(&n)
	return n > 0
}
