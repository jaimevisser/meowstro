-- The backlog_work_* triggers (0031) keep a backlog item in step with the work item it was claimed into. They must
-- not fire while the sync applier writes rows received from a peer (sync_state.applying = 1): that is the peer's
-- history, not a local change, and the peer's own trigger already produced its effect (docs/sync.md "App triggers").
-- Same bodies as 0031, plus the guard. COALESCE keeps them firing if the sync_state row were ever missing.
DROP TRIGGER backlog_work_done;
DROP TRIGGER backlog_work_cancelled;
DROP TRIGGER backlog_work_deleted;
DROP TRIGGER backlog_work_moved;

CREATE TRIGGER backlog_work_done AFTER UPDATE OF state ON work_item
  WHEN NEW.state='done' AND OLD.state<>'done' AND COALESCE((SELECT applying FROM sync_state),0)=0
BEGIN
  UPDATE backlog_item SET status='done', done_at=CAST(strftime('%s','now') AS INTEGER)*1000 WHERE work_item_id=NEW.id AND status='claimed';
END;
CREATE TRIGGER backlog_work_cancelled AFTER UPDATE OF state ON work_item
  WHEN NEW.state='cancelled' AND OLD.state<>'cancelled' AND COALESCE((SELECT applying FROM sync_state),0)=0
BEGIN
  UPDATE backlog_item SET status='open', claimed_by=NULL, work_item_id=NULL, claimed_at=0 WHERE work_item_id=NEW.id AND status='claimed';
END;
CREATE TRIGGER backlog_work_deleted AFTER DELETE ON work_item
  WHEN COALESCE((SELECT applying FROM sync_state),0)=0
BEGIN
  UPDATE backlog_item SET status='open', claimed_by=NULL, work_item_id=NULL, claimed_at=0 WHERE work_item_id=OLD.id AND status='claimed';
END;
CREATE TRIGGER backlog_work_moved AFTER UPDATE OF agent_id ON work_item
  WHEN NEW.agent_id<>OLD.agent_id AND COALESCE((SELECT applying FROM sync_state),0)=0
BEGIN
  UPDATE backlog_item SET claimed_by=NEW.agent_id WHERE work_item_id=NEW.id AND status IN ('claimed','done');
END;
