package store

import "context"

// NodeKey is the public identity pinned for a paired node.
type NodeKey struct {
	NodeID   string `json:"node_id"`
	Ed25519  []byte `json:"-"`
	X25519   []byte `json:"-"`
	Sig      []byte `json:"-"`
	PinnedAt int64  `json:"pinned_at"`
	RegSent  bool   `json:"-"`
}

func (db *DB) GetNodeKey(ctx context.Context, nodeID string) (NodeKey, error) {
	var k NodeKey
	err := db.QueryRowContext(ctx, `SELECT node_id,ed25519,x25519,sig,pinned_at,reg_sent FROM node_key WHERE node_id=?`, nodeID).
		Scan(&k.NodeID, &k.Ed25519, &k.X25519, &k.Sig, &k.PinnedAt, &k.RegSent)
	return k, notFound(err)
}

// PinNodeKey stores the key of a node the first time it is seen. The caller compares against an existing pin first.
func (db *DB) PinNodeKey(ctx context.Context, k NodeKey) error {
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO node_key(node_id,ed25519,x25519,sig,pinned_at) VALUES(?,?,?,?,?)`,
		k.NodeID, k.Ed25519, k.X25519, k.Sig, Now())
	return err
}

func (db *DB) SetNodeKeyRegSent(ctx context.Context, nodeID string) error {
	_, err := db.ExecContext(ctx, `UPDATE node_key SET reg_sent=1 WHERE node_id=?`, nodeID)
	return err
}

func (db *DB) ClearNodeKeyRegSent(ctx context.Context, nodeID string) error {
	_, err := db.ExecContext(ctx, `UPDATE node_key SET reg_sent=0 WHERE node_id=?`, nodeID)
	return err
}
