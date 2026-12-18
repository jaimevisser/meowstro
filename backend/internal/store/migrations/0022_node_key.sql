-- Sync stage 4b (docs/sync.md): the public keys pinned for paired nodes (trust on first use).
CREATE TABLE node_key (
  node_id   TEXT PRIMARY KEY,
  ed25519   BLOB NOT NULL,
  x25519    BLOB NOT NULL,
  sig       BLOB NOT NULL,
  pinned_at INTEGER NOT NULL,
  reg_sent  INTEGER NOT NULL DEFAULT 0 -- 1 once the peer has pinned our key too
);
