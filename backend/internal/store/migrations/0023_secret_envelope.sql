-- Sync stage 4b (docs/sync.md): secrets reach other nodes only as ciphertext sealed to the receiving node's key.

-- An envelope this node sealed for one peer. Served to that peer only; never part of the oplog or a snapshot.
CREATE TABLE secret_envelope (
  kind           TEXT NOT NULL,    -- account_secret | git_credential_secret | mcp_server | account_env
  owner_id       TEXT NOT NULL,    -- account id, git credential id or mcp server name
  env_name       TEXT NOT NULL DEFAULT '',
  recipient_node TEXT NOT NULL,
  sender_node    TEXT NOT NULL,
  version        INTEGER NOT NULL,
  ciphertext     BLOB NOT NULL,
  sig            BLOB NOT NULL,
  updated_at     INTEGER NOT NULL,
  PRIMARY KEY (kind, owner_id, env_name, recipient_node)
);

-- The version (unix ms of the write) of every secret this node holds, written or received. An envelope is applied
-- only when newer, so a replay is a no-op.
CREATE TABLE secret_version (
  kind     TEXT NOT NULL,
  owner_id TEXT NOT NULL,
  env_name TEXT NOT NULL DEFAULT '',
  version  INTEGER NOT NULL,
  PRIMARY KEY (kind, owner_id, env_name)
);

INSERT OR IGNORE INTO secret_version(kind,owner_id,env_name,version)
  SELECT 'account_secret', account_id, env_name, updated_at FROM account_secret;
INSERT OR IGNORE INTO secret_version(kind,owner_id,env_name,version)
  SELECT 'git_credential_secret', credential_id, '', updated_at FROM git_credential_secret;
INSERT OR IGNORE INTO secret_version(kind,owner_id,env_name,version)
  SELECT 'mcp_server', name, 'env', MAX(updated_at,1) FROM mcp_server WHERE env<>'{}' AND env<>'';
INSERT OR IGNORE INTO secret_version(kind,owner_id,env_name,version)
  SELECT 'mcp_server', name, 'headers', MAX(updated_at,1) FROM mcp_server WHERE headers<>'{}' AND headers<>'';
INSERT OR IGNORE INTO secret_version(kind,owner_id,env_name,version)
  SELECT 'account_env', id, '', created_at FROM provider_account WHERE env<>'{}' AND env<>'';
