-- Structured assignments and the revision each check task ran at (see docs/data-model.md).
CREATE TABLE assignment (
  id          TEXT PRIMARY KEY,
  agent_id    TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  seq         INTEGER NOT NULL,
  goal        TEXT NOT NULL,
  scope       TEXT NOT NULL DEFAULT '',
  acceptance  TEXT NOT NULL DEFAULT '',
  checks      TEXT NOT NULL DEFAULT '[]',  -- JSON [{label, command}]
  kind        TEXT NOT NULL DEFAULT 'code', -- code | review | research
  base_head   TEXT NOT NULL DEFAULT '',
  state       TEXT NOT NULL DEFAULT 'active', -- active | closed
  created_at  INTEGER NOT NULL,
  closed_at   INTEGER,
  ack_by      TEXT,
  ack_at      INTEGER,
  ack_note    TEXT,
  reported_summary TEXT,              -- last report_done summary written on this assignment (NULL = none)
  reported_at      INTEGER,
  reported_head    TEXT,              -- clean HEAD at report time ('' = unknown)
  UNIQUE (agent_id, seq)
);
CREATE UNIQUE INDEX assignment_one_active ON assignment(agent_id) WHERE state = 'active';

ALTER TABLE task ADD COLUMN assignment_id TEXT REFERENCES assignment(id);
ALTER TABLE task ADD COLUMN head_start TEXT NOT NULL DEFAULT '';
ALTER TABLE task ADD COLUMN head_end TEXT NOT NULL DEFAULT '';
ALTER TABLE task ADD COLUMN dirty_start INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task ADD COLUMN dirty_end INTEGER NOT NULL DEFAULT 0;
CREATE INDEX task_assignment ON task(assignment_id);
