-- Scheduled wake-ups ("poke me later") for agents.
CREATE TABLE wakeup (
  id        TEXT PRIMARY KEY,
  agent_id  TEXT NOT NULL REFERENCES agent(id) ON DELETE CASCADE,
  at        INTEGER NOT NULL,
  note      TEXT NOT NULL,
  done      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX wakeup_due ON wakeup(done, at);
