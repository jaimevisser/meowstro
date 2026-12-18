-- Shared-table sync (docs/sync.md stage 2): op log, hybrid logical clock, per-column clocks, cursors.
-- The capture triggers are generated in Go at startup (oplog.go), not here.
CREATE TABLE sync_state (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  origin      TEXT NOT NULL DEFAULT '',   -- this node's id
  applying    INTEGER NOT NULL DEFAULT 0, -- 1 while remote ops are applied (silences the capture triggers)
  ms          INTEGER NOT NULL DEFAULT 0, -- HLC: last wall ms
  ctr         INTEGER NOT NULL DEFAULT 0, -- HLC: counter within that ms
  seq         INTEGER NOT NULL DEFAULT 0, -- last local op sequence
  schema_hash TEXT NOT NULL DEFAULT '',
  backfilled  INTEGER NOT NULL DEFAULT 0
);
INSERT INTO sync_state(id) VALUES (1);

CREATE TABLE oplog (
  origin TEXT NOT NULL,
  seq    INTEGER NOT NULL,
  hlc    TEXT NOT NULL,
  tbl    TEXT NOT NULL,
  pk     TEXT NOT NULL,
  op     TEXT NOT NULL,                   -- put | del
  ins    INTEGER NOT NULL DEFAULT 0,      -- put of a whole new row
  cols   TEXT,                            -- JSON {col: value}; NULL for del
  PRIMARY KEY (origin, seq)
);

CREATE TABLE crdt_clock (
  tbl TEXT NOT NULL,
  pk  TEXT NOT NULL,
  col TEXT NOT NULL,                      -- column, or _born / _deleted
  hlc TEXT NOT NULL,
  PRIMARY KEY (tbl, pk, col)
);

CREATE TABLE sync_cursor (
  origin     TEXT PRIMARY KEY,
  last_seq   INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE sync_ack (
  peer_id TEXT NOT NULL,
  origin  TEXT NOT NULL,
  seq     INTEGER NOT NULL,
  at      INTEGER NOT NULL,
  PRIMARY KEY (peer_id, origin)
);

CREATE TABLE sync_parked (
  origin TEXT NOT NULL,
  seq    INTEGER NOT NULL,
  tbl    TEXT NOT NULL,
  pk     TEXT NOT NULL,
  op     TEXT NOT NULL,                   -- the whole Op as JSON
  error  TEXT NOT NULL DEFAULT '',
  at     INTEGER NOT NULL,
  PRIMARY KEY (origin, seq)
);

ALTER TABLE sync_peer ADD COLUMN ops_ok_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_peer ADD COLUMN ops_behind INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_peer ADD COLUMN ops_error TEXT NOT NULL DEFAULT '';
ALTER TABLE sync_peer ADD COLUMN needs_resync INTEGER NOT NULL DEFAULT 0;
