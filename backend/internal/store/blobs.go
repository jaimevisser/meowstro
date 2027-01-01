package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
)

// Blobs (docs/sync.md stage 3): attachment rows replicate as metadata; the bytes are fetched by sha256.

// BlobBySHA returns the bytes and mime of a locally held attachment with that sha256.
func (db *DB) BlobBySHA(ctx context.Context, sha string) (data []byte, mime string, err error) {
	err = db.QueryRowContext(ctx, `SELECT data,mime FROM attachment WHERE sha256=? AND blob_state='local' LIMIT 1`, sha).Scan(&data, &mime)
	return data, mime, notFound(err)
}

// RemoteBlobs lists the attachments whose bytes are still missing, smallest first.
func (db *DB) RemoteBlobs(ctx context.Context, maxSize int64, limit int) ([]Attachment, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,mime,sha256,size FROM attachment WHERE blob_state='remote' AND size<=? ORDER BY size LIMIT ?`, maxSize, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.Mime, &a.SHA256, &a.Size); err != nil {
			return nil, err
		}
		a.Remote = true
		out = append(out, a)
	}
	return out, rows.Err()
}

// ErrBlobMismatch: fetched bytes do not hash to the attachment's sha256.
var ErrBlobMismatch = errors.New("blob sha256 mismatch")

// FillBlob stores fetched bytes into a remote attachment after verifying them against its sha256.
func (db *DB) FillBlob(ctx context.Context, id string, data []byte) error {
	var want string
	if err := db.QueryRowContext(ctx, `SELECT sha256 FROM attachment WHERE id=? AND blob_state='remote'`, id).Scan(&want); err != nil {
		return notFound(err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return ErrBlobMismatch
	}
	_, err := db.ExecContext(ctx, `UPDATE attachment SET data=?,size=?,blob_state='local' WHERE id=?`, data, len(data), id)
	return err
}

// OwnerNodeKinds are the kinds OwnerNode resolves (the api's agent ownership class names one per route).
var OwnerNodeKinds = []string{"agent", "boop", "feed", "work", "task", "assignment", "backlog"}

// OwnerNode returns the node that owns an agent ("agent"), or the agent a boop ("boop"), feed item ("feed"), work
// item ("work"), task ("task") or assignment ("assignment") belongs to, or the Purrvisor that holds a claimed
// backlog item ("backlog"). "" = unknown id (or a backlog item nobody holds).
func (db *DB) OwnerNode(ctx context.Context, kind, id string) (nodeID, nodeName string, err error) {
	nodeID, nodeName, _, err = db.OwnerOf(ctx, kind, id)
	return
}

// OwnerOf is OwnerNode plus the owning agent's epoch (agent.epoch, raised by a cat move), which a forwarded write
// carries and a not_owner answer names (design/mesh-one-workspace.md §4).
func (db *DB) OwnerOf(ctx context.Context, kind, id string) (nodeID, nodeName string, epoch int, err error) {
	q := map[string]string{
		"agent":      `SELECT a.node_id,n.name,a.epoch FROM agent a JOIN node n ON n.id=a.node_id WHERE a.id=?`,
		"boop":       `SELECT a.node_id,n.name,a.epoch FROM boop b JOIN agent a ON a.id=b.agent_id JOIN node n ON n.id=a.node_id WHERE b.id=?`,
		"feed":       `SELECT a.node_id,n.name,a.epoch FROM feed_item f JOIN agent a ON a.id=f.agent_id JOIN node n ON n.id=a.node_id WHERE f.id=?`,
		"work":       `SELECT a.node_id,n.name,a.epoch FROM work_item w JOIN agent a ON a.id=w.agent_id JOIN node n ON n.id=a.node_id WHERE w.id=?`,
		"task":       `SELECT a.node_id,n.name,a.epoch FROM task t JOIN agent a ON a.id=t.agent_id JOIN node n ON n.id=a.node_id WHERE t.id=?`,
		"assignment": `SELECT a.node_id,n.name,a.epoch FROM assignment s JOIN agent a ON a.id=s.agent_id JOIN node n ON n.id=a.node_id WHERE s.id=?`,
		"backlog":    `SELECT a.node_id,n.name,a.epoch FROM backlog_item b JOIN agent a ON a.id=b.claimed_by JOIN node n ON n.id=a.node_id WHERE b.id=? AND b.status='claimed'`,
	}[kind]
	if q == "" {
		return "", "", 0, errors.New("unknown owner kind")
	}
	err = db.QueryRowContext(ctx, q, id).Scan(&nodeID, &nodeName, &epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", 0, nil
	}
	return nodeID, nodeName, epoch, err
}
