-- Issue sync (docs/data-model.md "Issue sync"): a project's tracker issues that carry a label become backlog items.
-- Node-local like the backlog itself. Additive.
CREATE TABLE issue_sync (
  project_id      TEXT PRIMARY KEY REFERENCES project(id) ON DELETE CASCADE,
  enabled         INTEGER NOT NULL DEFAULT 0,
  label           TEXT NOT NULL DEFAULT 'meowstro',
  state           TEXT NOT NULL DEFAULT 'open',
  assignee        TEXT NOT NULL DEFAULT '',        -- optional tracker login the issues must be assigned to
  comment_back    INTEGER NOT NULL DEFAULT 0,      -- comment on claim and on done (never closes)
  etag            TEXT NOT NULL DEFAULT '',        -- of the first page of the last complete list (single page only)
  last_run        INTEGER NOT NULL DEFAULT 0,
  last_ok         INTEGER NOT NULL DEFAULT 0,
  last_error      TEXT NOT NULL DEFAULT '',        -- never contains a token
  gate_mode       TEXT NOT NULL DEFAULT '',        -- triage | label_only (allowed, token cannot read permissions) | unverified (refused)
  allow_label_only INTEGER NOT NULL DEFAULT 0,     -- explicit opt-in: import on the label alone when the token cannot see who set it
  truncated       INTEGER NOT NULL DEFAULT 0,      -- the last run hit the page cap; nothing was closed
  writeback_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE issue_link (
  id              TEXT PRIMARY KEY,
  project_id      TEXT NOT NULL REFERENCES project(id) ON DELETE CASCADE,
  provider        TEXT NOT NULL,                   -- github | gitlab
  host            TEXT NOT NULL,
  repo            TEXT NOT NULL,                   -- owner/name or the GitLab group path
  number          INTEGER NOT NULL,                -- issue number / iid
  url             TEXT NOT NULL DEFAULT '',
  title           TEXT NOT NULL DEFAULT '',
  backlog_item_id TEXT REFERENCES backlog_item(id) ON DELETE SET NULL,
  state           TEXT NOT NULL DEFAULT 'imported', -- imported | skipped (label not set by a triager) | closed
  remote_updated  TEXT NOT NULL DEFAULT '',
  content_hash    TEXT NOT NULL DEFAULT '',
  gate_actor      TEXT NOT NULL DEFAULT '',        -- who set the label
  note            TEXT NOT NULL DEFAULT '',        -- e.g. closed upstream while claimed
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL,
  UNIQUE (project_id, provider, host, repo, number)
);
CREATE INDEX issue_link_item ON issue_link(backlog_item_id);
