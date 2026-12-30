-- Shared project backlog (see docs/data-model.md "Shared backlog"): captured items any eligible Purrvisor may claim
-- into its own work queue. Additive; work_item is untouched (the link lives on backlog_item.work_item_id).
CREATE TABLE backlog_item (
  id                TEXT PRIMARY KEY,
  project_id        TEXT NOT NULL REFERENCES project(id) ON DELETE CASCADE,
  text              TEXT NOT NULL,
  intent            TEXT NOT NULL DEFAULT 'do',    -- do | investigate | discuss | review
  assignee_agent_id TEXT,                          -- NULL = Anyone; no FK so a gone assignee never widens the item
  priority          INTEGER NOT NULL DEFAULT 0,    -- higher first
  labels            TEXT NOT NULL DEFAULT '[]',    -- JSON [string]
  status            TEXT NOT NULL DEFAULT 'open',  -- open | claimed | done | cancelled
  claimed_by        TEXT,                          -- agent id while claimed or done
  work_item_id      TEXT,                          -- the personal queue item made by the claim
  created_by        TEXT NOT NULL DEFAULT 'user',  -- agent id or "user"
  created_at        INTEGER NOT NULL,
  claimed_at        INTEGER NOT NULL DEFAULT 0,
  done_at           INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX backlog_item_project ON backlog_item(project_id, status, priority DESC, created_at);
CREATE UNIQUE INDEX backlog_item_work ON backlog_item(work_item_id) WHERE work_item_id IS NOT NULL;

CREATE TABLE backlog_dep (
  item_id       TEXT NOT NULL REFERENCES backlog_item(id) ON DELETE CASCADE,
  depends_on_id TEXT NOT NULL REFERENCES backlog_item(id) ON DELETE CASCADE,
  PRIMARY KEY (item_id, depends_on_id),
  CHECK (item_id <> depends_on_id)
);
CREATE INDEX backlog_dep_on ON backlog_dep(depends_on_id);

-- Keep the backlog item in step with the work item it was claimed into.
CREATE TRIGGER backlog_work_done AFTER UPDATE OF state ON work_item WHEN NEW.state='done' AND OLD.state<>'done'
BEGIN
  UPDATE backlog_item SET status='done', done_at=CAST(strftime('%s','now') AS INTEGER)*1000 WHERE work_item_id=NEW.id AND status='claimed';
END;
CREATE TRIGGER backlog_work_cancelled AFTER UPDATE OF state ON work_item WHEN NEW.state='cancelled' AND OLD.state<>'cancelled'
BEGIN
  UPDATE backlog_item SET status='open', claimed_by=NULL, work_item_id=NULL, claimed_at=0 WHERE work_item_id=NEW.id AND status='claimed';
END;
CREATE TRIGGER backlog_work_deleted AFTER DELETE ON work_item
BEGIN
  UPDATE backlog_item SET status='open', claimed_by=NULL, work_item_id=NULL, claimed_at=0 WHERE work_item_id=OLD.id AND status='claimed';
END;
CREATE TRIGGER backlog_work_moved AFTER UPDATE OF agent_id ON work_item WHEN NEW.agent_id<>OLD.agent_id
BEGIN
  UPDATE backlog_item SET claimed_by=NEW.agent_id WHERE work_item_id=NEW.id AND status IN ('claimed','done');
END;
