-- A backlog item deleted while this node holds a claim on it (docs/sync.md "Shared backlog and the claim log",
-- "Deleted while claimed"). The delete is LWW and wins everywhere; its cascade takes the claim log with it. Before it
-- does, this trigger records each of this node's claims on the item whose work item is still live, so the core can
-- cancel (queued/saved) or unlink (active/waiting) that work item and tell its Purrvisor, once, after the delete
-- committed (store.HandleGoneClaim). Node-local, not synced.
CREATE TABLE backlog_claim_gone (
  entry_id     TEXT PRIMARY KEY,               -- the claim entry (gone with its item)
  item_id      TEXT NOT NULL,                  -- the deleted backlog item
  project_id   TEXT NOT NULL DEFAULT '',
  title        TEXT NOT NULL DEFAULT '',
  agent_id     TEXT NOT NULL,                  -- the claimer (a Purrvisor on this node)
  work_item_id TEXT NOT NULL,                  -- the work item the claim created
  at           INTEGER NOT NULL
);

-- Fires for every delete: a replicated one (that is the point: no applying guard) and a local one (which refuses a
-- claimed item, but can still take a lost claim that was marked and not handled yet). The claim entries are this
-- node's (node_id = this node), not handled as lost already (lost 2 = told), and their work item is still running
-- or waiting to.
CREATE TRIGGER backlog_item_claim_gone BEFORE DELETE ON backlog_item
BEGIN
  INSERT OR IGNORE INTO backlog_claim_gone(entry_id,item_id,project_id,title,agent_id,work_item_id,at)
    SELECT c.id, OLD.id, OLD.project_id, COALESCE(OLD.title,''), c.agent_id, c.work_item_id, CAST(unixepoch('subsec')*1000 AS INTEGER)
    FROM backlog_claim c JOIN work_item w ON w.id=c.work_item_id
    WHERE c.item_id=OLD.id AND c.kind='claim' AND c.lost<>2 AND c.agent_id<>''
      AND c.node_id=COALESCE(NULLIF((SELECT origin FROM sync_state WHERE id=1),''),(SELECT id FROM node WHERE is_self=1),'')
      AND w.state IN ('queued','saved','active','waiting');
END;
