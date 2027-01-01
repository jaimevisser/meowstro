package store

import (
	"context"
	"errors"
)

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

// ErrUnpaired: the node id was removed here (DELETE /nodes/{id}) and has not been paired again by hand.
var ErrUnpaired = errors.New("node was removed")

// PinNodeKey stores the key of a node the first time it is seen. The caller compares against an existing pin first.
// A removed node id is refused (ErrUnpaired) by the same statement, so a poll or a registration that raced the removal
// cannot pin the key back.
func (db *DB) PinNodeKey(ctx context.Context, k NodeKey) error {
	res, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO node_key(node_id,ed25519,x25519,sig,pinned_at)
		SELECT ?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM node_unpaired WHERE node_id=?)`,
		k.NodeID, k.Ed25519, k.X25519, k.Sig, Now(), k.NodeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var one int
		if db.QueryRowContext(ctx, `SELECT 1 FROM node_unpaired WHERE node_id=?`, k.NodeID).Scan(&one) == nil {
			return ErrUnpaired
		}
	}
	return nil
}

func (db *DB) SetNodeKeyRegSent(ctx context.Context, nodeID string) error {
	_, err := db.ExecContext(ctx, `UPDATE node_key SET reg_sent=1 WHERE node_id=?`, nodeID)
	return err
}

func (db *DB) ClearNodeKeyRegSent(ctx context.Context, nodeID string) error {
	_, err := db.ExecContext(ctx, `UPDATE node_key SET reg_sent=0 WHERE node_id=?`, nodeID)
	return err
}
