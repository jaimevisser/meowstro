-- Board order of the shared backlog: within one priority, open items are ordered by rank (then created_at, id).
-- Additive; 0 for every existing item, so the old order (priority, created_at) is unchanged until an item is moved.
ALTER TABLE backlog_item ADD COLUMN rank INTEGER NOT NULL DEFAULT 0;
