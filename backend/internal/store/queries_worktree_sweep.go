package store

import (
	"context"
	"database/sql"
)

// WorktreeRow is a worktree row with its creation time (for the worktree sweeper).
type WorktreeRow struct {
	Worktree
	CreatedAt int64
}

// NodeWorktrees lists the worktree rows a node owns (every state), oldest first.
func (db *DB) NodeWorktrees(ctx context.Context, nodeID string) ([]WorktreeRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, project_id, COALESCE(agent_id,''), node_id, path, branch, base_ref, state, created_at
		FROM worktree WHERE node_id=? ORDER BY created_at, id`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorktreeRow
	for rows.Next() {
		var w WorktreeRow
		if err := rows.Scan(&w.ID, &w.ProjectID, &w.AgentID, &w.NodeID, &w.Path, &w.Branch, &w.BaseRef, &w.State, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// AgentLastActivity is the latest of an agent's creation, end, last message and last task start/end (unix ms; 0
// when the agent row does not exist).
func (db *DB) AgentLastActivity(ctx context.Context, agentID string) (int64, error) {
	var v sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT MAX(x) FROM (
		SELECT MAX(created_at, COALESCE(ended_at,0)) AS x FROM agent WHERE id=?
		UNION ALL SELECT MAX(m.created_at) FROM message m JOIN session s ON s.id=m.session_id WHERE s.agent_id=?
		UNION ALL SELECT MAX(MAX(started_at, COALESCE(ended_at,0))) FROM task WHERE agent_id=?)`, agentID, agentID, agentID).Scan(&v)
	return v.Int64, err
}
