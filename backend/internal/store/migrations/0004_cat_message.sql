-- Messaging between cats: one record per cat-to-cat message, and attribution of transcript messages.
CREATE TABLE cat_message (
  id              TEXT PRIMARY KEY,
  from_agent_id   TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  to_agent_id     TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  kind            TEXT NOT NULL,   -- prompt | answer | question | report | review | note | flag
  text            TEXT NOT NULL,   -- markdown
  reply_to        TEXT REFERENCES cat_message(id) ON DELETE SET NULL,
  chat_message_id TEXT REFERENCES message(id) ON DELETE SET NULL,
  created_at      INTEGER NOT NULL
);
CREATE INDEX cat_message_to ON cat_message(to_agent_id, id);
CREATE INDEX cat_message_from ON cat_message(from_agent_id, id);

ALTER TABLE message ADD COLUMN from_agent_id TEXT REFERENCES agent(id) ON DELETE SET NULL;
