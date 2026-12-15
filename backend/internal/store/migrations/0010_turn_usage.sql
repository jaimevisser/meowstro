CREATE TABLE turn_usage (
  id          TEXT PRIMARY KEY,
  agent_id    TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  session_id  TEXT NOT NULL,
  ts          INTEGER NOT NULL,
  input       INTEGER NOT NULL DEFAULT 0,
  output      INTEGER NOT NULL DEFAULT 0,
  cache_read  INTEGER NOT NULL DEFAULT 0,
  cache_write INTEGER NOT NULL DEFAULT 0,
  model       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX turn_usage_agent_ts ON turn_usage(agent_id, ts);
ALTER TABLE session ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0;
