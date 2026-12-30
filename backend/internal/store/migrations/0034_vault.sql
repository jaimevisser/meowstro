-- Credential vault: named secrets delivered to cats as env vars (docs/api.md "Vault").
-- vault_secret is the shared, non-secret half (per-column LWW, oplog). The value lives only in vault_secret_value,
-- sealed with this node's node.key like git_credential_secret, and reaches other nodes only as a sealed
-- secret_envelope of kind 'vault_secret' (docs/sync.md 4b).
CREATE TABLE vault_secret (
  id          TEXT PRIMARY KEY,
  project_id  TEXT REFERENCES project(id) ON DELETE CASCADE,  -- NULL = global
  name        TEXT NOT NULL,                                  -- env var name, ^[A-Z][A-Z0-9_]*$
  description TEXT NOT NULL DEFAULT '',
  expose      INTEGER NOT NULL DEFAULT 1,                     -- 0 = stored but not delivered to cats
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);
-- NULL project_ids compare distinct in a plain UNIQUE, so the global scope is folded to ''
CREATE UNIQUE INDEX vault_secret_scope_name ON vault_secret(COALESCE(project_id,''), name);

CREATE TABLE vault_secret_value (
  secret_id  TEXT NOT NULL REFERENCES vault_secret(id) ON DELETE CASCADE,
  node_id    TEXT NOT NULL REFERENCES node(id) ON DELETE CASCADE,
  ciphertext BLOB NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (secret_id, node_id)
);
