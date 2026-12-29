-- Heavy-task queue: a queued task is a row with no process yet.
ALTER TABLE task ADD COLUMN heavy INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task ADD COLUMN queued_at INTEGER NOT NULL DEFAULT 0;
