package store

import (
	"context"
)

// ProjectCats returns the cats that work in a project (agent.project_id, archived ones included) and the cats that
// only have it in their access set (agent_project).
func (db *DB) ProjectCats(ctx context.Context, projectID string) (working, access []string, err error) {
	working, err = db.idList(ctx, `SELECT id FROM agent WHERE project_id=? ORDER BY created_at`, projectID)
	if err != nil {
		return nil, nil, err
	}
	access, err = db.idList(ctx, `SELECT agent_id FROM agent_project WHERE project_id=?
		AND agent_id NOT IN (SELECT id FROM agent WHERE project_id=?) ORDER BY agent_id`, projectID, projectID)
	return working, access, err
}

// ProjectWorktrees lists every worktree row of a project, whatever its state.
func (db *DB) ProjectWorktrees(ctx context.Context, projectID string) ([]Worktree, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, project_id, COALESCE(agent_id,''), node_id, path, branch, base_ref, state
		FROM worktree WHERE project_id=? ORDER BY created_at`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Worktree{}
	for rows.Next() {
		var w Worktree
		if err := rows.Scan(&w.ID, &w.ProjectID, &w.AgentID, &w.NodeID, &w.Path, &w.Branch, &w.BaseRef, &w.State); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (db *DB) idList(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteProject removes a project and every row it owns in one transaction: canvas, worktree rows, replicas and
// access rows, the project row and its search entry. Cats that work in it lose their project (agent.project_id is
// cleared; the caller archives them) and their transcripts, tasks, boops and cat-to-cat messages are deleted, as
// are the open feed items they raised. The agent rows themselves stay. Event log rows keep their project_id as audit.
// Returns ErrNotFound for an unknown project.
func (db *DB) DeleteProject(ctx context.Context, id string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM project WHERE id=?1`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	const cats = `SELECT id FROM agent WHERE project_id=?1`
	const wts = `SELECT id FROM worktree WHERE project_id=?1`
	steps := []string{
		`DELETE FROM task WHERE agent_id IN (` + cats + `) OR worktree_id IN (` + wts + `)`,
		`DELETE FROM session WHERE agent_id IN (` + cats + `)`,
		`DELETE FROM cat_message WHERE from_agent_id IN (` + cats + `) OR to_agent_id IN (` + cats + `)`,
		`DELETE FROM cat_pair WHERE a_id IN (` + cats + `) OR b_id IN (` + cats + `)`,
		`DELETE FROM boop WHERE agent_id IN (` + cats + `)`,
		`UPDATE feed_item SET state='dismissed', resolved_at=?2 WHERE state='open' AND agent_id IN (` + cats + `)`,
		`UPDATE agent SET project_id=NULL WHERE project_id=?1`,
		`DELETE FROM agent_project WHERE project_id=?1`,
		`DELETE FROM worktree WHERE project_id=?1`,
		`DELETE FROM backlog_item WHERE project_id=?1`,
		`DELETE FROM canvas_edge WHERE project_id=?1`,
		`DELETE FROM canvas_item WHERE project_id=?1`,
		`DELETE FROM project_replica WHERE project_id=?1`,
		`DELETE FROM search_index WHERE kind='project' AND ref_id=?1`,
		`DELETE FROM project WHERE id=?1`,
	}
	for _, q := range steps {
		if _, err := tx.ExecContext(ctx, q, id, Now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
