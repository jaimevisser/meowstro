-- Repo credentials (GitHub / GitLab personal access tokens). The token itself lives sealed in git_credential_secret.
CREATE TABLE git_credential (
  id          TEXT PRIMARY KEY,
  kind        TEXT NOT NULL,        -- github | gitlab
  label       TEXT NOT NULL,
  host        TEXT NOT NULL,
  username    TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL
);

CREATE TABLE git_credential_secret (  -- ciphertext wrapped to each node key, like account_secret
  credential_id TEXT NOT NULL REFERENCES git_credential(id) ON DELETE CASCADE,
  node_id       TEXT NOT NULL REFERENCES node(id) ON DELETE CASCADE,
  ciphertext    BLOB NOT NULL,
  updated_at    INTEGER NOT NULL,
  PRIMARY KEY (credential_id, node_id)
);

ALTER TABLE project ADD COLUMN git_credential_id TEXT REFERENCES git_credential(id) ON DELETE SET NULL;
