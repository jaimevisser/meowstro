-- Meowstro node database, schema v1.
-- One SQLite file per node (WAL mode). See docs/data-model.md for rationale.
-- IDs are ULIDs (TEXT) so rows can be created on any node and merged/exported safely.
-- Timestamps are unix epoch milliseconds (INTEGER).

PRAGMA foreign_keys = ON;

CREATE TABLE node (                -- this node and every peer we know
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  is_self       INTEGER NOT NULL DEFAULT 0,
  url           TEXT,              -- how to reach it (NULL for self)
  auth_token    TEXT,              -- bearer used when calling the peer
  capabilities  TEXT NOT NULL DEFAULT '{}',  -- JSON, see docs/architecture.md#capabilities
  last_seen_at  INTEGER,
  created_at    INTEGER NOT NULL
);

CREATE TABLE provider_account (    -- one logged-in subscription of one provider
  id          TEXT PRIMARY KEY,
  provider    TEXT NOT NULL,       -- claude | codex | gemini | acp:<name> ...
  protocol    TEXT NOT NULL,       -- acp | claude-headless
  label       TEXT NOT NULL,       -- "claude · personal"
  home_path   TEXT NOT NULL,       -- isolated HOME for this account
  command     TEXT NOT NULL,       -- executable to launch
  env         TEXT NOT NULL DEFAULT '{}', -- extra env (JSON); HOME etc. are set by the node
  status      TEXT NOT NULL DEFAULT 'logged_out', -- logged_out | ready | error
  created_at  INTEGER NOT NULL
);

CREATE TABLE project (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL UNIQUE,
  upstream_kind TEXT NOT NULL DEFAULT 'none',  -- none | github | (gitlab | gitea ...)
  upstream_url  TEXT,
  default_branch TEXT NOT NULL DEFAULT 'main',
  created_at    INTEGER NOT NULL
);

-- A project's bare/primary clone on a given node. Peers fetch from nodes that hold a replica.
CREATE TABLE project_replica (
  project_id  TEXT NOT NULL REFERENCES project(id) ON DELETE CASCADE,
  node_id     TEXT NOT NULL REFERENCES node(id)    ON DELETE CASCADE,
  repo_path   TEXT NOT NULL,
  is_origin   INTEGER NOT NULL DEFAULT 0,  -- authoritative when upstream_kind = none
  synced_at   INTEGER,
  PRIMARY KEY (project_id, node_id)
);

CREATE TABLE agent (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL,             -- "Biscuit"
  kind        TEXT NOT NULL,             -- agent | purrvisor
  avatar_seed TEXT NOT NULL,             -- deterministic cat face
  project_id  TEXT REFERENCES project(id),  -- NULL for purrvisors (multi-project)
  parent_id   TEXT REFERENCES agent(id),    -- spawned by this purrvisor
  node_id     TEXT NOT NULL REFERENCES node(id),   -- where it runs
  account_id  TEXT NOT NULL REFERENCES provider_account(id),
  status      TEXT NOT NULL DEFAULT 'idle',  -- idle | working | waiting | done | failed
  system_prompt TEXT,
  created_at  INTEGER NOT NULL,
  ended_at    INTEGER
);

-- Purrvisors can access several projects.
CREATE TABLE agent_project (
  agent_id   TEXT NOT NULL REFERENCES agent(id)   ON DELETE CASCADE,
  project_id TEXT NOT NULL REFERENCES project(id) ON DELETE CASCADE,
  PRIMARY KEY (agent_id, project_id)
);

CREATE TABLE worktree (
  id          TEXT PRIMARY KEY,
  project_id  TEXT NOT NULL REFERENCES project(id),
  agent_id    TEXT REFERENCES agent(id),
  node_id     TEXT NOT NULL REFERENCES node(id),
  path        TEXT NOT NULL,
  branch      TEXT NOT NULL,
  base_ref    TEXT NOT NULL,
  state       TEXT NOT NULL DEFAULT 'active', -- active | merged | abandoned
  created_at  INTEGER NOT NULL
);

CREATE TABLE session (             -- one provider conversation of an agent
  id          TEXT PRIMARY KEY,
  agent_id    TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  provider_session_id TEXT,        -- id used for --resume / ACP sessionId
  started_at  INTEGER NOT NULL,
  ended_at    INTEGER
);

CREATE TABLE message (             -- chat transcript, normalized across providers
  id          TEXT PRIMARY KEY,
  session_id  TEXT NOT NULL REFERENCES session(id) ON DELETE CASCADE,
  seq         INTEGER NOT NULL,
  role        TEXT NOT NULL,       -- user | assistant | tool_call | tool_result | system
  content     TEXT NOT NULL,       -- JSON blocks (text, tool_use, image refs)
  created_at  INTEGER NOT NULL,
  UNIQUE (session_id, seq)
);

CREATE TABLE attachment (          -- images etc. stored in the DB for portability
  id          TEXT PRIMARY KEY,
  mime        TEXT NOT NULL,
  sha256      TEXT NOT NULL,
  data        BLOB NOT NULL,
  created_at  INTEGER NOT NULL
);
CREATE INDEX attachment_sha ON attachment(sha256);

CREATE TABLE feed_item (           -- the "needs you" feed
  id          TEXT PRIMARY KEY,
  agent_id    TEXT NOT NULL REFERENCES agent(id),
  kind        TEXT NOT NULL,       -- question | message | approval | diff
  title       TEXT NOT NULL,
  body        TEXT,                -- markdown
  options     TEXT,                -- JSON array of suggested answers/buttons
  diff_ref    TEXT,                -- JSON {worktree_id, from, to} when kind=diff
  state       TEXT NOT NULL DEFAULT 'open',  -- open | answered | dismissed
  answer      TEXT,
  created_at  INTEGER NOT NULL,
  resolved_at INTEGER
);
CREATE INDEX feed_open ON feed_item(state, created_at);

CREATE TABLE feed_attachment (
  feed_item_id  TEXT NOT NULL REFERENCES feed_item(id) ON DELETE CASCADE,
  attachment_id TEXT NOT NULL REFERENCES attachment(id),
  PRIMARY KEY (feed_item_id, attachment_id)
);

CREATE TABLE canvas_item (         -- project canvas contents
  id          TEXT PRIMARY KEY,
  project_id  TEXT NOT NULL REFERENCES project(id) ON DELETE CASCADE,
  type        TEXT NOT NULL,       -- note | diagram | file | terminal | image
  x REAL NOT NULL, y REAL NOT NULL, w REAL NOT NULL, h REAL NOT NULL,
  z           INTEGER NOT NULL DEFAULT 0,
  data        TEXT NOT NULL DEFAULT '{}', -- type-specific JSON (text, mermaid, path+ref, agent_id)
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);

CREATE TABLE canvas_edge (
  id          TEXT PRIMARY KEY,
  project_id  TEXT NOT NULL REFERENCES project(id) ON DELETE CASCADE,
  from_item   TEXT NOT NULL REFERENCES canvas_item(id) ON DELETE CASCADE,
  to_item     TEXT NOT NULL REFERENCES canvas_item(id) ON DELETE CASCADE,
  label       TEXT
);

CREATE TABLE event (               -- append-only audit/event log (also feeds the UI stream)
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  at          INTEGER NOT NULL,
  agent_id    TEXT,
  project_id  TEXT,
  type        TEXT NOT NULL,
  payload     TEXT NOT NULL DEFAULT '{}'
);

CREATE VIRTUAL TABLE search_index USING fts5(kind, ref_id UNINDEXED, title, body);
