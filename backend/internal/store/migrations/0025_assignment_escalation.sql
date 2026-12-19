-- Repeated-failure escalation state of an assignment (see docs/data-model.md).
ALTER TABLE assignment ADD COLUMN unverified_reports INTEGER NOT NULL DEFAULT 0; -- consecutive report_dones that left a code assignment unverified
ALTER TABLE assignment ADD COLUMN escalated_at INTEGER;                          -- when the supervising Purrvisor was told (NULL = not yet)
