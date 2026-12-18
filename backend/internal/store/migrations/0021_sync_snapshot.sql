-- Sync stage 4a (docs/sync.md): resumable snapshot of a peer for a late joiner / a node behind the oplog horizon.
-- One row per peer while a snapshot runs. `origins` = the peer's oplog heads (JSON {origin: max_seq}) recorded before
-- the scan; the cursors move there when the scan is complete. `tbl`/`last_pk` = where the scan stopped.
CREATE TABLE sync_snapshot (
  peer_id    TEXT PRIMARY KEY,
  origins    TEXT NOT NULL,
  tbl        TEXT NOT NULL DEFAULT '',
  last_pk    TEXT NOT NULL DEFAULT '',
  rows       INTEGER NOT NULL DEFAULT 0,
  started_at INTEGER NOT NULL
);
