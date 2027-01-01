-- Restart coordinator (core/deploy): Purrvisors ask for a deploy with request_deploy; the node batches the requests
-- into one deploy that the user approves with a Hairball, then backs up the DB, installs and verifies on the next start.
-- Node-local (not synced): a deploy is about this machine's app.
CREATE TABLE deploy (
  id              TEXT PRIMARY KEY,
  state           TEXT NOT NULL,              -- asking | later | approved | installing | verified | failed
  feed_id         TEXT NOT NULL DEFAULT '',   -- the "Restart now?" Hairball
  sha             TEXT NOT NULL DEFAULT '',   -- the default-branch commit that was (or is about to be) installed
  running_version TEXT NOT NULL DEFAULT '',   -- the node version when the Hairball was asked
  worktree        TEXT NOT NULL DEFAULT '',   -- the checkout the installer ran from
  backup_path     TEXT NOT NULL DEFAULT '',
  log_path        TEXT NOT NULL DEFAULT '',   -- the installer's output
  installer_pid   INTEGER NOT NULL DEFAULT 0,
  error           TEXT NOT NULL DEFAULT '',
  checks          TEXT NOT NULL DEFAULT '[]', -- JSON [{name, ok, detail}] of the post-restart verification
  created_at      INTEGER NOT NULL,
  started_at      INTEGER NOT NULL DEFAULT 0, -- the installer was started
  finished_at     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX deploy_state ON deploy(state);

CREATE TABLE deploy_request (
  id         TEXT PRIMARY KEY,
  agent_id   TEXT NOT NULL,                 -- the requesting Purrvisor (no FK: the record outlives a retired cat)
  reason     TEXT NOT NULL,
  deploy_id  TEXT NOT NULL DEFAULT '',      -- '' = new; else the deploy that took it (a 'later' deploy's requests are still pending)
  created_at INTEGER NOT NULL
);
CREATE INDEX deploy_request_deploy ON deploy_request(deploy_id);
