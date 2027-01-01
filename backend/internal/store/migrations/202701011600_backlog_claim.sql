-- Shared backlog, slice 2 of docs/design/sync-node-local-state.md: the claim status of a backlog item moves into an
-- append-only claim log. backlog_item's claim columns (status, claimed_by, work_item_id, claimed_at, done_at) become
-- node-local, materialised from the log (store.materialiseClaims); claim_head is the log entry they were read from.
CREATE TABLE backlog_claim (
  id           TEXT PRIMARY KEY,                                  -- ULID (seeded entries: <item id>-claim|-done|-cancel)
  item_id      TEXT NOT NULL REFERENCES backlog_item(id) ON DELETE CASCADE,
  parent_id    TEXT,                                              -- the entry this one follows (NULL = a root)
  kind         TEXT NOT NULL,                                     -- claim | release | done | cancel | reopen
  agent_id     TEXT NOT NULL DEFAULT '',                          -- the claimer (claim, and the release/done of its work item); '' = the user
  work_item_id TEXT NOT NULL DEFAULT '',                          -- claim: the work item the claim created
  node_id      TEXT NOT NULL DEFAULT '',                          -- the node that wrote the entry (its owner)
  hlc          TEXT NOT NULL,                                     -- the writer's hybrid logical clock: siblings are ordered by (hlc, node_id)
  at           INTEGER NOT NULL,
  lost         INTEGER NOT NULL DEFAULT 0                         -- node-local: 1 = this node's claim lost, not yet handled; 2 = handled
);
CREATE INDEX backlog_claim_item ON backlog_claim(item_id);
CREATE INDEX backlog_claim_lost ON backlog_claim(lost) WHERE lost=1;
ALTER TABLE backlog_item ADD COLUMN claim_head TEXT;

-- A fresh ULID for the entries the triggers below append (time part from the wall clock, 80 random bits).
CREATE VIEW backlog_claim_newid AS SELECT substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>45)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>40)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>35)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>30)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>25)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>20)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>15)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>10)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>5)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',((CAST(unixepoch('subsec')*1000 AS INTEGER)>>0)&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1)||substr('0123456789ABCDEFGHJKMNPQRSTVWXYZ',(random()&31)+1,1) AS id;

-- Seed the log from the existing claim columns (the backlog was node-local, so every entry is this node's).
-- Deterministic ids and hlcs built from claimed_at / done_at / created_at.
CREATE TEMP TABLE seed_node AS SELECT COALESCE(NULLIF((SELECT origin FROM sync_state WHERE id=1),''),(SELECT id FROM node WHERE is_self=1),'') AS id;
INSERT INTO backlog_claim(id,item_id,parent_id,kind,agent_id,work_item_id,node_id,hlc,at)
  SELECT b.id||'-claim', b.id, NULL, 'claim', b.claimed_by, COALESCE(b.work_item_id,''), n.id, printf('%013d-0000-%s',b.claimed_at,n.id), b.claimed_at
  FROM backlog_item b, seed_node n WHERE b.status IN ('claimed','done') AND COALESCE(b.claimed_by,'')<>'';
INSERT INTO backlog_claim(id,item_id,parent_id,kind,agent_id,work_item_id,node_id,hlc,at)
  SELECT b.id||'-done', b.id, CASE WHEN COALESCE(b.claimed_by,'')<>'' THEN b.id||'-claim' END, 'done', COALESCE(b.claimed_by,''), COALESCE(b.work_item_id,''), n.id,
    printf('%013d-0001-%s',MAX(b.done_at,b.claimed_at),n.id), b.done_at
  FROM backlog_item b, seed_node n WHERE b.status='done';
INSERT INTO backlog_claim(id,item_id,parent_id,kind,agent_id,work_item_id,node_id,hlc,at)
  SELECT b.id||'-cancel', b.id, NULL, 'cancel', '', '', n.id, printf('%013d-0000-%s',b.created_at,n.id), b.created_at
  FROM backlog_item b, seed_node n WHERE b.status='cancelled';
UPDATE backlog_item SET claim_head = CASE status WHEN 'claimed' THEN id||'-claim' WHEN 'done' THEN id||'-done' WHEN 'cancelled' THEN id||'-cancel' END
  WHERE status IN ('claimed','done','cancelled') AND (status<>'claimed' OR COALESCE(claimed_by,'')<>'');
DROP TABLE seed_node;

-- The work-item triggers append to the log instead of writing the claim columns: done -> a done entry, cancelled or
-- deleted -> a release entry, each the child of the item's current head (the claim of that work item), and the
-- claim columns follow the new head in the same statement (a local append always becomes the head). They never fire
-- while the sync applier writes a peer's rows. A transfer is refused for claimed items (0031's moved trigger is gone:
-- claimed_by only ever comes from the log).
DROP TRIGGER backlog_work_done;
DROP TRIGGER backlog_work_cancelled;
DROP TRIGGER backlog_work_deleted;
DROP TRIGGER backlog_work_moved;

CREATE TRIGGER backlog_work_done AFTER UPDATE OF state ON work_item
  WHEN NEW.state='done' AND OLD.state<>'done' AND COALESCE((SELECT applying FROM sync_state),0)=0
    AND EXISTS (SELECT 1 FROM backlog_item WHERE work_item_id=NEW.id AND status='claimed')
BEGIN
  UPDATE sync_state SET ms=MAX(ms,CAST(unixepoch('subsec')*1000 AS INTEGER)), ctr=CASE WHEN CAST(unixepoch('subsec')*1000 AS INTEGER)>ms THEN 0 ELSE ctr+1 END WHERE id=1;
  INSERT INTO backlog_claim(id,item_id,parent_id,kind,agent_id,work_item_id,node_id,hlc,at)
    SELECT (SELECT id FROM backlog_claim_newid), b.id, b.claim_head, 'done', NEW.agent_id, NEW.id, n.id, printf('%013d-%04d-%s',s.ms,s.ctr,n.id), CAST(unixepoch('subsec')*1000 AS INTEGER)
    FROM backlog_item b, sync_state s, (SELECT COALESCE(NULLIF((SELECT origin FROM sync_state WHERE id=1),''),(SELECT id FROM node WHERE is_self=1),'') AS id) n
    WHERE b.work_item_id=NEW.id AND b.status='claimed' AND s.id=1;
  UPDATE backlog_item SET status='done', done_at=(SELECT at FROM backlog_claim WHERE rowid=last_insert_rowid()),
    claim_head=(SELECT id FROM backlog_claim WHERE rowid=last_insert_rowid()) WHERE work_item_id=NEW.id AND status='claimed';
END;

CREATE TRIGGER backlog_work_cancelled AFTER UPDATE OF state ON work_item
  WHEN NEW.state='cancelled' AND OLD.state<>'cancelled' AND COALESCE((SELECT applying FROM sync_state),0)=0
    AND EXISTS (SELECT 1 FROM backlog_item WHERE work_item_id=NEW.id AND status='claimed')
BEGIN
  UPDATE sync_state SET ms=MAX(ms,CAST(unixepoch('subsec')*1000 AS INTEGER)), ctr=CASE WHEN CAST(unixepoch('subsec')*1000 AS INTEGER)>ms THEN 0 ELSE ctr+1 END WHERE id=1;
  INSERT INTO backlog_claim(id,item_id,parent_id,kind,agent_id,work_item_id,node_id,hlc,at)
    SELECT (SELECT id FROM backlog_claim_newid), b.id, b.claim_head, 'release', NEW.agent_id, NEW.id, n.id, printf('%013d-%04d-%s',s.ms,s.ctr,n.id), CAST(unixepoch('subsec')*1000 AS INTEGER)
    FROM backlog_item b, sync_state s, (SELECT COALESCE(NULLIF((SELECT origin FROM sync_state WHERE id=1),''),(SELECT id FROM node WHERE is_self=1),'') AS id) n
    WHERE b.work_item_id=NEW.id AND b.status='claimed' AND s.id=1;
  UPDATE backlog_item SET status='open', claimed_by=NULL, work_item_id=NULL, claimed_at=0, done_at=0,
    claim_head=(SELECT id FROM backlog_claim WHERE rowid=last_insert_rowid()) WHERE work_item_id=NEW.id AND status='claimed';
END;

CREATE TRIGGER backlog_work_deleted AFTER DELETE ON work_item
  WHEN COALESCE((SELECT applying FROM sync_state),0)=0
    AND EXISTS (SELECT 1 FROM backlog_item WHERE work_item_id=OLD.id AND status='claimed')
BEGIN
  UPDATE sync_state SET ms=MAX(ms,CAST(unixepoch('subsec')*1000 AS INTEGER)), ctr=CASE WHEN CAST(unixepoch('subsec')*1000 AS INTEGER)>ms THEN 0 ELSE ctr+1 END WHERE id=1;
  INSERT INTO backlog_claim(id,item_id,parent_id,kind,agent_id,work_item_id,node_id,hlc,at)
    SELECT (SELECT id FROM backlog_claim_newid), b.id, b.claim_head, 'release', OLD.agent_id, OLD.id, n.id, printf('%013d-%04d-%s',s.ms,s.ctr,n.id), CAST(unixepoch('subsec')*1000 AS INTEGER)
    FROM backlog_item b, sync_state s, (SELECT COALESCE(NULLIF((SELECT origin FROM sync_state WHERE id=1),''),(SELECT id FROM node WHERE is_self=1),'') AS id) n
    WHERE b.work_item_id=OLD.id AND b.status='claimed' AND s.id=1;
  UPDATE backlog_item SET status='open', claimed_by=NULL, work_item_id=NULL, claimed_at=0, done_at=0,
    claim_head=(SELECT id FROM backlog_claim WHERE rowid=last_insert_rowid()) WHERE work_item_id=OLD.id AND status='claimed';
END;
