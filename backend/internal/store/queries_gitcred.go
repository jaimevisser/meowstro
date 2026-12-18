package store

import (
	"context"
	"net/url"
	"strings"
)

const gitCredCols = `id,kind,label,host,username,created_at`

func scanGitCred(sc interface{ Scan(...any) error }) (GitCredential, error) {
	var c GitCredential
	err := sc.Scan(&c.ID, &c.Kind, &c.Label, &c.Host, &c.Username, &c.CreatedAt)
	return c, err
}

func (db *DB) CreateGitCredential(ctx context.Context, c GitCredential) (GitCredential, error) {
	c.ID, c.CreatedAt = NewID(), Now()
	_, err := db.ExecContext(ctx, `INSERT INTO git_credential(`+gitCredCols+`) VALUES(?,?,?,?,?,?)`, c.ID, c.Kind, c.Label, c.Host, c.Username, c.CreatedAt)
	return c, err
}

func (db *DB) GetGitCredential(ctx context.Context, id string) (GitCredential, error) {
	c, err := scanGitCred(db.QueryRowContext(ctx, `SELECT `+gitCredCols+` FROM git_credential WHERE id=?`, id))
	return c, notFound(err)
}

func (db *DB) ListGitCredentials(ctx context.Context) ([]GitCredential, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+gitCredCols+` FROM git_credential ORDER BY created_at,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GitCredential{}
	for rows.Next() {
		c, err := scanGitCred(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (db *DB) UpdateGitCredentialLabel(ctx context.Context, id, label string) error {
	_, err := db.ExecContext(ctx, `UPDATE git_credential SET label=? WHERE id=?`, label, id)
	return err
}

// DeleteGitCredential removes it (secrets cascade, projects lose the explicit choice) and returns the ids of the projects that had it.
func (db *DB) DeleteGitCredential(ctx context.Context, id string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM project WHERE git_credential_id=?`, id)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var p string
		rows.Scan(&p)
		ids = append(ids, p)
	}
	rows.Close()
	if _, err := db.ExecContext(ctx, `UPDATE project SET git_credential_id=NULL WHERE git_credential_id=?`, id); err != nil {
		return nil, err
	}
	_, err = db.ExecContext(ctx, `DELETE FROM git_credential WHERE id=?`, id)
	if err == nil {
		err = db.DeleteSecretVersion(ctx, "git_credential_secret", id)
	}
	return ids, err
}

// PutGitCredentialSecret stores the (already sealed) token for this node.
func (db *DB) PutGitCredentialSecret(ctx context.Context, credID, nodeID string, ciphertext []byte) error {
	_, err := db.ExecContext(ctx, `INSERT INTO git_credential_secret(credential_id,node_id,ciphertext,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(credential_id,node_id) DO UPDATE SET ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`, credID, nodeID, ciphertext, Now())
	if err != nil {
		return err
	}
	return db.SetSecretVersion(ctx, "git_credential_secret", credID, "", Now())
}

func (db *DB) GitCredentialSecret(ctx context.Context, credID, nodeID string) ([]byte, error) {
	var b []byte
	err := db.QueryRowContext(ctx, `SELECT ciphertext FROM git_credential_secret WHERE credential_id=? AND node_id=?`, credID, nodeID).Scan(&b)
	return b, notFound(err)
}

// SetProjectGitCredential sets (or with "" clears) the project's explicit credential.
func (db *DB) SetProjectGitCredential(ctx context.Context, projectID, credID string) error {
	_, err := db.ExecContext(ctx, `UPDATE project SET git_credential_id=? WHERE id=?`, nullStr(credID), projectID)
	return err
}

// UpstreamHost is the host of a clone URL (https, ssh, scp-like git@host:path); "owner/name" shorthand means github.com.
func UpstreamHost(kind, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			return strings.ToLower(u.Host)
		}
		return ""
	}
	if at := strings.Index(raw, "@"); at >= 0 {
		if c := strings.Index(raw[at:], ":"); c > 0 {
			return strings.ToLower(raw[at+1 : at+c])
		}
	}
	if kind == "github" && !strings.Contains(raw, ":") {
		return "github.com"
	}
	return ""
}

// ResolveGitCredential picks the credential a project uses: its explicit one, else the only credential
// whose host matches the upstream URL's host. nil means "ambient login" (gh / plain git).
func (db *DB) ResolveGitCredential(ctx context.Context, p Project) *GitCredential {
	if p.GitCredentialID != nil {
		if c, err := db.GetGitCredential(ctx, *p.GitCredentialID); err == nil {
			c.Host, c.CreatedAt = "", 0
			return &c
		}
		return nil
	}
	host := UpstreamHost(p.UpstreamKind, p.UpstreamURL)
	if host == "" {
		return nil
	}
	all, err := db.ListGitCredentials(ctx)
	if err != nil {
		return nil
	}
	var match *GitCredential
	for i := range all {
		if strings.EqualFold(all[i].Host, host) {
			if match != nil {
				return nil // ambiguous
			}
			match = &all[i]
		}
	}
	if match != nil {
		match.Host, match.CreatedAt = "", 0
	}
	return match
}
