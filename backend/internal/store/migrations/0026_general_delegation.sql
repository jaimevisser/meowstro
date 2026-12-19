-- General delegation, slice G1 (see docs/data-model.md): constraints, deliverables, composable requirements,
-- submissions and explicit supervisor reviews.
ALTER TABLE assignment ADD COLUMN constraints TEXT NOT NULL DEFAULT '';
ALTER TABLE assignment ADD COLUMN deliverables TEXT NOT NULL DEFAULT '[]';   -- JSON [string]
ALTER TABLE assignment ADD COLUMN requirements TEXT NOT NULL DEFAULT '[]';   -- JSON [{id,type,label,params}]; '[]' = defaults by kind
ALTER TABLE assignment ADD COLUMN submission_seq INTEGER NOT NULL DEFAULT 0; -- report_dones on this assignment

CREATE TABLE assignment_review (
  assignment_id  TEXT NOT NULL REFERENCES assignment(id) ON DELETE CASCADE,
  submission_seq INTEGER NOT NULL,
  requirement_id TEXT NOT NULL,
  decision       TEXT NOT NULL,        -- approve | return
  by             TEXT NOT NULL,
  note           TEXT NOT NULL DEFAULT '',
  head           TEXT NOT NULL DEFAULT '', -- clean HEAD of the submission reviewed ('' = none/unknown)
  at             INTEGER NOT NULL,
  PRIMARY KEY (assignment_id, submission_seq, requirement_id)
);
