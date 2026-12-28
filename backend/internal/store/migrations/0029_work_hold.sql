-- Cancel hold: cancelling the active work item stops the queue from starting anything until work_next or resume.
ALTER TABLE work_queue ADD COLUMN hold INTEGER NOT NULL DEFAULT 0;
