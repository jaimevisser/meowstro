-- General delegation, slice G2 (see docs/data-model.md): evidence claimed on a submission, and the authenticated
-- reviewer of a peer review.
ALTER TABLE assignment ADD COLUMN evidence TEXT NOT NULL DEFAULT '[]';   -- JSON [{kind,ref,note}] claimed by the last report_done
ALTER TABLE assignment_review ADD COLUMN by_id TEXT NOT NULL DEFAULT ''; -- agent id of a peer reviewer; '' for a supervisor or the user
