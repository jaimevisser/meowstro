-- Boops: automations that activate ("boop") a cat. Today the only source is a schedule; the config column
-- holds the source-specific settings so more sources can be added later.
CREATE TABLE boop (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  agent_id      TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  source        TEXT NOT NULL DEFAULT 'schedule',
  config        TEXT NOT NULL DEFAULT '{}',
  prompt        TEXT NOT NULL DEFAULT '',
  enabled       INTEGER NOT NULL DEFAULT 1,
  next_fire_at  INTEGER NOT NULL DEFAULT 0,
  last_fired_at INTEGER NOT NULL DEFAULT 0,
  fire_count    INTEGER NOT NULL DEFAULT 0,
  last_error    TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL
);
CREATE INDEX boop_due ON boop(enabled, next_fire_at);
