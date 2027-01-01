-- Node ids the user removed (DELETE /nodes/{id}). No background path pins such a node's key again (a poll that listed
-- it before the removal, the node re-registering with the pairing key); only pairing by hand (POST /nodes) clears the
-- entry. See docs/auth.md.
CREATE TABLE node_unpaired (
  node_id     TEXT PRIMARY KEY,
  unpaired_at INTEGER NOT NULL
);
