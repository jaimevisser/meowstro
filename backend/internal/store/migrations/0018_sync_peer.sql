-- Memory-repo sync state per peer (docs/sync.md stage 1). No FK to node: the row survives a re-pair.
CREATE TABLE sync_peer (
  node_id       TEXT PRIMARY KEY,
  memory_tip    TEXT NOT NULL DEFAULT '',   -- peer HEAD last merged (also refs/peers/<node_id> in the memory repo)
  memory_ok_at  INTEGER NOT NULL DEFAULT 0, -- unix ms of the last successful pull+merge
  attempt_at    INTEGER NOT NULL DEFAULT 0,
  last_error    TEXT NOT NULL DEFAULT '',
  updated_at    INTEGER NOT NULL DEFAULT 0
);
