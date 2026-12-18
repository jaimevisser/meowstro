package store

import (
	"context"
	"database/sql"
)

// SyncPeer is the stored memory-sync state of one peer (docs/data-model.md "sync_peer").
type SyncPeer struct {
	NodeID     string
	MemoryTip  string
	MemoryOKAt int64
	AttemptAt  int64
	LastError  string
}

// GetSyncPeer returns the row of a peer; a peer never synced gives a zero row with the id set.
func (db *DB) GetSyncPeer(ctx context.Context, nodeID string) (SyncPeer, error) {
	p := SyncPeer{NodeID: nodeID}
	err := db.QueryRowContext(ctx, `SELECT memory_tip,memory_ok_at,attempt_at,last_error FROM sync_peer WHERE node_id=?`, nodeID).
		Scan(&p.MemoryTip, &p.MemoryOKAt, &p.AttemptAt, &p.LastError)
	if err == sql.ErrNoRows {
		err = nil
	}
	return p, err
}

// SaveSyncPeer upserts a peer's memory-sync state.
func (db *DB) SaveSyncPeer(ctx context.Context, p SyncPeer) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sync_peer(node_id,memory_tip,memory_ok_at,attempt_at,last_error,updated_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(node_id) DO UPDATE SET memory_tip=excluded.memory_tip,memory_ok_at=excluded.memory_ok_at,
		attempt_at=excluded.attempt_at,last_error=excluded.last_error,updated_at=excluded.updated_at`,
		p.NodeID, p.MemoryTip, p.MemoryOKAt, p.AttemptAt, p.LastError, Now())
	return err
}
