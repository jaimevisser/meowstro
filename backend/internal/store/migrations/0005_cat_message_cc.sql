-- Messaging phase 2: supervisor copies of cat messages, and the loop-guard state per pair of peers.
CREATE TABLE cat_message_cc (
  message_id TEXT NOT NULL REFERENCES cat_message(id) ON DELETE CASCADE,
  agent_id   TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  PRIMARY KEY (message_id, agent_id)
);
CREATE INDEX cat_message_cc_agent ON cat_message_cc(agent_id, message_id);

-- One row per pair of peer cats (a_id < b_id) that exchanged messages: messages since the last outside input,
-- and whether the pair is paused by the loop guard (feed_id: the open "stuck in a loop" Hairball).
CREATE TABLE cat_pair (
  a_id       TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  b_id       TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  count      INTEGER NOT NULL DEFAULT 0,
  paused     INTEGER NOT NULL DEFAULT 0,
  feed_id    TEXT,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (a_id, b_id)
);
CREATE INDEX cat_pair_feed ON cat_pair(feed_id);
