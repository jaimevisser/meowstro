package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// ---------- assignments ----------

// CreateAssignment closes the cat's active assignment (if any) and stores the next one, in one transaction.
func (db *DB) CreateAssignment(ctx context.Context, a Assignment) (Assignment, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	now := Now()
	if _, err := tx.ExecContext(ctx, `UPDATE assignment SET state='closed', closed_at=? WHERE agent_id=? AND state='active'`, now, a.AgentID); err != nil {
		return a, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0)+1 FROM assignment WHERE agent_id=?`, a.AgentID).Scan(&a.Seq); err != nil {
		return a, err
	}
	checks := a.Checks
	if checks == nil {
		checks = []AssignmentCheck{}
	}
	b, _ := json.Marshal(checks)
	a.ID, a.State, a.CreatedAt, a.ClosedAt = NewID(), "active", now, nil
	if _, err := tx.ExecContext(ctx, `INSERT INTO assignment(id,agent_id,seq,goal,scope,acceptance,checks,kind,base_head,state,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.AgentID, a.Seq, a.Goal, a.Scope, a.Acceptance, string(b), a.Kind, a.BaseHead, a.State, a.CreatedAt); err != nil {
		return a, err
	}
	return a, tx.Commit()
}

// RevertAssignment undoes CreateAssignment for a message that was never delivered: the new row is dropped and the
// assignment it closed (prevID, "" if none) is active again.
func (db *DB) RevertAssignment(ctx context.Context, id, prevID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM assignment WHERE id=? AND state='active'`, id); err != nil {
		return err
	}
	if prevID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE assignment SET state='active', closed_at=NULL WHERE id=?`, prevID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const assignmentCols = `id,agent_id,seq,goal,scope,acceptance,checks,kind,base_head,state,created_at,closed_at,ack_by,ack_at,ack_note,reported_summary,reported_at,reported_head,unverified_reports,COALESCE(escalated_at,0)`

func scanAssignment(r interface{ Scan(...any) error }) (Assignment, error) {
	var a Assignment
	var checks string
	var closed, ackAt, repAt sql.NullInt64
	var ackBy, ackNote, repSummary, repHead sql.NullString
	err := r.Scan(&a.ID, &a.AgentID, &a.Seq, &a.Goal, &a.Scope, &a.Acceptance, &checks, &a.Kind, &a.BaseHead, &a.State, &a.CreatedAt, &closed, &ackBy, &ackAt, &ackNote, &repSummary, &repAt, &repHead, &a.SendBacks, &a.EscalatedAt)
	if err != nil {
		return a, notFound(err)
	}
	if err := json.Unmarshal([]byte(checks), &a.Checks); err != nil {
		return a, err
	}
	if closed.Valid {
		a.ClosedAt = &closed.Int64
	}
	if ackBy.Valid {
		a.Ack = &AssignmentAck{By: ackBy.String, At: ackAt.Int64, Note: ackNote.String}
	}
	if repSummary.Valid {
		a.Report = &AssignmentReport{Summary: repSummary.String, At: repAt.Int64, Head: repHead.String}
		a.ReportedSummary, a.ReportedAt = repSummary.String, repAt.Int64
	}
	return a, nil
}

// ActiveAssignment returns the cat's active assignment; ErrNotFound for a legacy cat without one.
func (db *DB) ActiveAssignment(ctx context.Context, agentID string) (Assignment, error) {
	return scanAssignment(db.QueryRowContext(ctx, `SELECT `+assignmentCols+` FROM assignment WHERE agent_id=? AND state='active'`, agentID))
}

func (db *DB) GetAssignment(ctx context.Context, id string) (Assignment, error) {
	return scanAssignment(db.QueryRowContext(ctx, `SELECT `+assignmentCols+` FROM assignment WHERE id=?`, id))
}

// ListAssignments returns the cat's assignments, newest first.
func (db *DB) ListAssignments(ctx context.Context, agentID string) ([]Assignment, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+assignmentCols+` FROM assignment WHERE agent_id=? ORDER BY seq DESC`, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Assignment{}
	for rows.Next() {
		a, err := scanAssignment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AckAssignment records who acknowledged an assignment and when.
func (db *DB) AckAssignment(ctx context.Context, id string, ack AssignmentAck) error {
	_, err := db.ExecContext(ctx, `UPDATE assignment SET ack_by=?, ack_at=?, ack_note=? WHERE id=?`, ack.By, ack.At, ack.Note, id)
	return err
}

// SetAssignmentReport records the cat's latest report_done on an assignment (the last one wins).
func (db *DB) SetAssignmentReport(ctx context.Context, id string, r AssignmentReport) error {
	_, err := db.ExecContext(ctx, `UPDATE assignment SET reported_summary=?, reported_at=?, reported_head=?,
		unverified_reports=CASE WHEN ? THEN unverified_reports+1 ELSE 0 END WHERE id=?`, r.Summary, r.At, r.Head, r.Unverified, id)
	return err
}

// ClaimEscalation marks an assignment escalated and reports whether this call did it, so the supervisor is told once.
func (db *DB) ClaimEscalation(ctx context.Context, id string) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE assignment SET escalated_at=? WHERE id=? AND escalated_at IS NULL`, Now(), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ReleaseEscalation undoes ClaimEscalation when the message could not be sent.
func (db *DB) ReleaseEscalation(ctx context.Context, id string) error {
	_, err := db.ExecContext(ctx, `UPDATE assignment SET escalated_at=NULL WHERE id=?`, id)
	return err
}
