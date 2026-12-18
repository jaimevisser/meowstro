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
	// Stage 2 (shared-table ops)
	OpsOKAt     int64
	OpsBehind   int64
	OpsError    string
	NeedsResync bool
}

// GetSyncPeer returns the row of a peer; a peer never synced gives a zero row with the id set.
func (db *DB) GetSyncPeer(ctx context.Context, nodeID string) (SyncPeer, error) {
	p := SyncPeer{NodeID: nodeID}
	var nr int
	err := db.QueryRowContext(ctx, `SELECT memory_tip,memory_ok_at,attempt_at,last_error,ops_ok_at,ops_behind,ops_error,needs_resync FROM sync_peer WHERE node_id=?`, nodeID).
		Scan(&p.MemoryTip, &p.MemoryOKAt, &p.AttemptAt, &p.LastError, &p.OpsOKAt, &p.OpsBehind, &p.OpsError, &nr)
	p.NeedsResync = nr == 1
	if err == sql.ErrNoRows {
		err = nil
	}
	return p, err
}

// SaveSyncPeer upserts a peer's memory-sync state.
func (db *DB) SaveSyncPeer(ctx context.Context, p SyncPeer) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sync_peer(node_id,memory_tip,memory_ok_at,attempt_at,last_error,ops_ok_at,ops_behind,ops_error,needs_resync,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(node_id) DO UPDATE SET memory_tip=excluded.memory_tip,memory_ok_at=excluded.memory_ok_at,
		attempt_at=excluded.attempt_at,last_error=excluded.last_error,ops_ok_at=excluded.ops_ok_at,ops_behind=excluded.ops_behind,
		ops_error=excluded.ops_error,needs_resync=excluded.needs_resync,updated_at=excluded.updated_at`,
		p.NodeID, p.MemoryTip, p.MemoryOKAt, p.AttemptAt, p.LastError, p.OpsOKAt, p.OpsBehind, p.OpsError, boolInt(p.NeedsResync), Now())
	return err
}
