-- Purrvisor work queues (see docs/data-model.md "Work queue"): captured thoughts a Purrvisor takes one at a time.
CREATE TABLE work_item (
  id            TEXT PRIMARY KEY,
  agent_id      TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE, -- owning Purrvisor
  seq           INTEGER NOT NULL,                                     -- order inside the queue (ascending)
  text          TEXT NOT NULL,
  intent        TEXT NOT NULL DEFAULT 'do',      -- do | investigate | discuss | review | note
  state         TEXT NOT NULL DEFAULT 'queued',  -- queued | active | waiting | saved | done | cancelled
  source_ref    TEXT NOT NULL DEFAULT '{}',      -- JSON link to the message / purr / hairball it came from
  blocked_reason TEXT NOT NULL DEFAULT '',
  assignment_id TEXT,                            -- completion is gated by this assignment's requirements
  receipt       TEXT,                            -- JSON {outcome, commits, verification, decisions, conversation}
  created_at    INTEGER NOT NULL,
  started_at    INTEGER NOT NULL DEFAULT 0,
  dispatched_at INTEGER NOT NULL DEFAULT 0,      -- the dispatch message was delivered (0 = not yet: re-sent after a crash)
  completed_at  INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX work_item_active ON work_item(agent_id) WHERE state='active';
CREATE INDEX work_item_queue ON work_item(agent_id, state, seq);

-- One row per Purrvisor that ever paused its queue ("pause after current").
CREATE TABLE work_queue (
  agent_id TEXT PRIMARY KEY REFERENCES agent(id) ON DELETE CASCADE,
  paused   INTEGER NOT NULL DEFAULT 0
);
