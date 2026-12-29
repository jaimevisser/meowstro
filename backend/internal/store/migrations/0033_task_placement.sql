-- Explicit worker placement (docs/work-nodes.md W-B). Node-local.
ALTER TABLE task ADD COLUMN node_id TEXT NOT NULL DEFAULT '';          -- worker node of a placed task ('' = local)
ALTER TABLE task ADD COLUMN placement TEXT NOT NULL DEFAULT 'local';   -- local | pinned
ALTER TABLE task ADD COLUMN snapshot TEXT NOT NULL DEFAULT '';         -- commit sha of the worktree snapshot the job ran on
ALTER TABLE task ADD COLUMN base_head TEXT NOT NULL DEFAULT '';        -- HEAD the snapshot sits on
ALTER TABLE task ADD COLUMN snapshot_dirty INTEGER NOT NULL DEFAULT 0; -- files that differ from base_head
ALTER TABLE task ADD COLUMN remote_seq INTEGER NOT NULL DEFAULT 0;     -- last job output chunk mirrored
ALTER TABLE task ADD COLUMN reason TEXT NOT NULL DEFAULT '';           -- why a placed task failed / is unknown / is unreachable (display only)
ALTER TABLE task ADD COLUMN retry_of TEXT NOT NULL DEFAULT '';         -- the task this one replaces (POST /tasks/{id}/retry)
CREATE UNIQUE INDEX task_retry_of ON task(retry_of) WHERE retry_of <> ''; -- a task has at most one replacement

-- Worker side: jobs submitted by paired nodes (job.id = the origin's task id).
CREATE TABLE job (
  id TEXT PRIMARY KEY,
  origin TEXT NOT NULL,
  project_id TEXT NOT NULL,
  base_head TEXT NOT NULL,
  snapshot TEXT NOT NULL,
  dirty INTEGER NOT NULL DEFAULT 0,
  command TEXT NOT NULL,
  cwd TEXT NOT NULL DEFAULT '',
  timeout_secs INTEGER NOT NULL DEFAULT 0,
  state TEXT NOT NULL,            -- queued | running | exited | cancelled | lost
  exit_code INTEGER,
  reason TEXT NOT NULL DEFAULT '',
  unconfirmed INTEGER NOT NULL DEFAULT 0, -- lost at a worker restart: the process may still be running
  created_at INTEGER NOT NULL,
  started_at INTEGER NOT NULL DEFAULT 0,
  ended_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE job_output (
  job_id TEXT NOT NULL REFERENCES job(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (job_id, seq)
);
