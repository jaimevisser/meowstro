-- Search index over the memory repo (<data>/memory/): the markdown files are the truth, these tables are rebuilt
-- from them at node start and updated on every write. Dropping them loses nothing.
CREATE TABLE knowledge_entry (
  id      TEXT PRIMARY KEY,   -- "<file path>:<line>"
  ts      INTEGER NOT NULL,   -- unix ms (file date + HH:MM, local time of the writing node)
  date    TEXT NOT NULL,
  cat     TEXT NOT NULL,
  project TEXT NOT NULL,      -- project folder name ("" for the general log)
  scope   TEXT NOT NULL,      -- project | general
  text    TEXT NOT NULL,
  file    TEXT NOT NULL,
  line    INTEGER NOT NULL
);
CREATE INDEX knowledge_entry_ts ON knowledge_entry(ts DESC, file DESC, line DESC);
CREATE INDEX knowledge_entry_project ON knowledge_entry(project, ts DESC);
CREATE INDEX knowledge_entry_cat ON knowledge_entry(cat);
CREATE VIRTUAL TABLE knowledge_fts USING fts5(kind UNINDEXED, ref_id UNINDEXED, title, body);
