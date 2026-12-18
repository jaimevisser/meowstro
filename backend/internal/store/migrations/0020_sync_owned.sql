-- Sync stage 3 (docs/sync.md): owned tables in pointer mode, blobs, per-table backfill.

-- Which registry tables already have their one-time backfill (stage 2 nodes have the shared ones).
CREATE TABLE sync_backfill (
  tbl TEXT PRIMARY KEY
);
INSERT INTO sync_backfill(tbl)
  SELECT t.n FROM (SELECT 'project' n UNION ALL SELECT 'canvas_item' UNION ALL SELECT 'canvas_edge'
    UNION ALL SELECT 'git_credential' UNION ALL SELECT 'setting') t
  WHERE (SELECT backfilled FROM sync_state WHERE id=1)=1;

-- Pointer-mode ops are replaced by the newest one of the same row (looked up by this index).
CREATE INDEX oplog_row ON oplog(origin, tbl, pk);

-- Per origin, the newest op sequence that compaction removed: a peer behind it cannot catch up from the oplog.
-- (Pointer-mode ops replace older ones of the same row, so gaps in the sequence are normal and are not a horizon.)
CREATE TABLE oplog_horizon (
  origin TEXT PRIMARY KEY,
  seq    INTEGER NOT NULL
);

-- An op from a node that does not own the row is kept here as rejected and never retried.
ALTER TABLE sync_parked ADD COLUMN rejected INTEGER NOT NULL DEFAULT 0;

-- Blobs: a replicated attachment has no bytes until fetched (blob_state 'remote', data empty).
ALTER TABLE attachment ADD COLUMN size INTEGER NOT NULL DEFAULT 0;
ALTER TABLE attachment ADD COLUMN blob_state TEXT NOT NULL DEFAULT 'local'; -- local | remote
UPDATE attachment SET size = length(data);
CREATE TRIGGER attachment_set_size AFTER INSERT ON attachment WHEN NEW.size = 0 AND NEW.blob_state = 'local'
BEGIN
  UPDATE attachment SET size = length(NEW.data) WHERE id = NEW.id;
END;
