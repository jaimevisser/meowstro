package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	reqs, dels := a.Requirements, a.Deliverables
	if reqs == nil {
		reqs = []Requirement{}
	}
	if dels == nil {
		dels = []string{}
	}
	rb, _ := json.Marshal(reqs)
	db2, _ := json.Marshal(dels)
	a.ID, a.State, a.CreatedAt, a.ClosedAt = NewID(), "active", now, nil
	if _, err := tx.ExecContext(ctx, `INSERT INTO assignment(id,agent_id,seq,goal,scope,acceptance,checks,kind,base_head,state,created_at,constraints,deliverables,requirements) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.AgentID, a.Seq, a.Goal, a.Scope, a.Acceptance, string(b), a.Kind, a.BaseHead, a.State, a.CreatedAt, a.Constraints, string(db2), string(rb)); err != nil {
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

var assignmentCols = `id,agent_id,seq,goal,scope,acceptance,checks,kind,base_head,state,created_at,closed_at,ack_by,ack_at,ack_note,reported_summary,reported_at,reported_head,unverified_reports,COALESCE(escalated_at,0),constraints,deliverables,requirements,submission_seq,evidence,` + replicaSQL("assignment.agent_id")

func scanAssignment(r interface{ Scan(...any) error }) (Assignment, error) {
	var a Assignment
	var checks, dels, reqs, evid string
	var closed, ackAt, repAt sql.NullInt64
	var ackBy, ackNote, repSummary, repHead sql.NullString
	err := r.Scan(&a.ID, &a.AgentID, &a.Seq, &a.Goal, &a.Scope, &a.Acceptance, &checks, &a.Kind, &a.BaseHead, &a.State, &a.CreatedAt, &closed, &ackBy, &ackAt, &ackNote, &repSummary, &repAt, &repHead, &a.SendBacks, &a.EscalatedAt, &a.Constraints, &dels, &reqs, &a.Submission, &evid, &a.Replica)
	if err != nil {
		return a, notFound(err)
	}
	if err := json.Unmarshal([]byte(checks), &a.Checks); err != nil {
		return a, err
	}
	if err := json.Unmarshal([]byte(dels), &a.Deliverables); err != nil {
		return a, err
	}
	if err := json.Unmarshal([]byte(reqs), &a.Requirements); err != nil {
		return a, err
	}
	a.Evidence = []AssignmentEvidence{}
	if err := json.Unmarshal([]byte(evid), &a.Evidence); err != nil {
		return a, err
	}
	a.Reviews = []AssignmentReview{}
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
	a, err := scanAssignment(db.QueryRowContext(ctx, `SELECT `+assignmentCols+` FROM assignment WHERE agent_id=? AND state='active'`, agentID))
	return db.withReviews(ctx, a, err)
}

func (db *DB) GetAssignment(ctx context.Context, id string) (Assignment, error) {
	a, err := scanAssignment(db.QueryRowContext(ctx, `SELECT `+assignmentCols+` FROM assignment WHERE id=?`, id))
	return db.withReviews(ctx, a, err)
}

func (db *DB) withReviews(ctx context.Context, a Assignment, err error) (Assignment, error) {
	if err != nil {
		return a, err
	}
	a.Reviews, err = db.listReviews(ctx, a.ID)
	return a, err
}

func (db *DB) listReviews(ctx context.Context, asgID string) ([]AssignmentReview, error) {
	rows, err := db.QueryContext(ctx, `SELECT assignment_id,submission_seq,requirement_id,decision,by,by_id,note,head,at FROM assignment_review WHERE assignment_id=? ORDER BY at, submission_seq`, asgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssignmentReview{}
	for rows.Next() {
		var r AssignmentReview
		if err := rows.Scan(&r.AssignmentID, &r.Submission, &r.RequirementID, &r.Decision, &r.By, &r.ByID, &r.Note, &r.Head, &r.At); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ErrStaleReview is returned when a review names an assignment or submission that is no longer current.
var ErrStaleReview = errors.New("stale review")

// ErrReviewClosed is returned for a decision on a submission that was already returned: only a new submission reopens review.
var ErrReviewClosed = errors.New("review closed")

// ReviewAssignment records a decision on one requirement of the assignment's current submission. The assignment must
// be active and its submission seq must equal expectSeq, compared inside the same transaction as the write, so a
// decision never lands on a newer submission or a closed assignment. A return on any requirement closes
// the whole submission: any later decision on it, for that or another requirement, is refused (ErrReviewClosed)
// until a new report_done opens the next one. The rule is generic over requirement types. Repeating the identical
// decision is a no-op that returns the recorded one with changed false; approve may be followed by return, never
// the other way round. changed is what the caller acts on (e.g. telling the cat), never a pre-read.
func (db *DB) ReviewAssignment(ctx context.Context, agentID, asgID string, expectSeq int, r AssignmentReview) (AssignmentReview, bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return r, false, err
	}
	defer tx.Rollback()
	var seq int
	var state, head string
	err = tx.QueryRowContext(ctx, `SELECT submission_seq,state,COALESCE(reported_head,'') FROM assignment WHERE id=? AND agent_id=?`, asgID, agentID).Scan(&seq, &state, &head)
	if err != nil {
		return r, false, notFound(err)
	}
	if state != "active" || seq == 0 || seq != expectSeq {
		return r, false, ErrStaleReview
	}
	rows, err := tx.QueryContext(ctx, `SELECT requirement_id,decision,by,note,head,at FROM assignment_review WHERE assignment_id=? AND submission_seq=?`, asgID, seq)
	if err != nil {
		return r, false, err
	}
	var same *AssignmentReview
	returned := false
	for rows.Next() {
		p := AssignmentReview{AssignmentID: asgID, Submission: seq}
		if err := rows.Scan(&p.RequirementID, &p.Decision, &p.By, &p.Note, &p.Head, &p.At); err != nil {
			rows.Close()
			return r, false, err
		}
		returned = returned || p.Decision == "return"
		if p.RequirementID == r.RequirementID {
			same = &p
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return r, false, err
	}
	switch {
	case same != nil && same.Decision == r.Decision && (r.Decision != "return" || returned):
		return *same, false, nil // an identical repeat changes nothing
	case returned:
		return r, false, ErrReviewClosed
	}
	r.AssignmentID, r.Submission, r.Head, r.At = asgID, seq, head, Now()
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO assignment_review(assignment_id,submission_seq,requirement_id,decision,by,by_id,note,head,at) VALUES(?,?,?,?,?,?,?,?,?)`,
		r.AssignmentID, r.Submission, r.RequirementID, r.Decision, r.By, r.ByID, r.Note, r.Head, r.At); err != nil {
		return r, false, err
	}
	return r, true, tx.Commit()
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Reviews, err = db.listReviews(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AckAssignment records who acknowledged an assignment and when.
func (db *DB) AckAssignment(ctx context.Context, id string, ack AssignmentAck) error {
	_, err := db.ExecContext(ctx, `UPDATE assignment SET ack_by=?, ack_at=?, ack_note=? WHERE id=?`, ack.By, ack.At, ack.Note, id)
	return err
}

// SetAssignmentReport records the cat's latest report_done on an assignment (the last one wins).
func (db *DB) SetAssignmentReport(ctx context.Context, id string, r AssignmentReport) error {
	ev := r.Evidence
	if ev == nil {
		ev = []AssignmentEvidence{}
	}
	eb, _ := json.Marshal(ev)
	_, err := db.ExecContext(ctx, `UPDATE assignment SET reported_summary=?, reported_at=?, reported_head=?, submission_seq=submission_seq+1, evidence=?,
		unverified_reports=CASE WHEN ? THEN unverified_reports+1 ELSE 0 END WHERE id=?`, r.Summary, r.At, r.Head, string(eb), r.Unverified, id)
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
