# Work-only nodes: run a cat's tasks on a chosen machine

Status: design agreed by Whiskers (task execution owner), 2026-12-29. Source: canvas note "Work-only nodes". Build order: **W-A** local limits (queue), **W-B** explicit remote placement, **W-C** automatic placement. Whole-cat migration is out of scope. Logical Work items (the backlog) belong to the Work queue, not to this track.

The cat, its conversation and its provider account stay on the node it lives on (the *origin*). Only one expensive command (a *job*) runs elsewhere, on a *worker*: a paired node that needs build tools, not a UI, an AI account or provider credentials. An ordinary node can opt in to be a worker too.

## W-A: node-wide heavy-task limits (local)

- `task_start {heavy}`; a command equal to a check of the cat's active assignment is heavy too. Non-heavy tasks, terminals and shells are never queued or counted.
- Node setting `task_limits {heavy_slots}` (node-local, not synced; default `max(1, NumCPU/4)`).
- Queue: FIFO with round-robin across cats. Task state `queued` (no process yet), `queue_position`; wake_on timers start when the task really starts; stop cancels it; archiving a cat cancels its queued tasks.
- Visibility: `GET /tasks?state=`, `GET /node/task-slots`, `task.updated` events, MCP `task_list`/`task_status`.
- Contract: [api.md](api.md), [mcp-tools.md](mcp-tools.md), migration `0030_task_queue`.

## W-B: explicit placement on a worker

**Placement.** `task_start {node}`: `local` (default), a node name or id, later `auto`. Project default `task_placement` (setting). Resolved placement is stored on the task (`node_id`, `placement`) and shown in the UI and every notification.

**Worker side (opt-in).** Node setting `worker {enabled, projects: [project ids], heavy_slots}`; a worker needs no provider account. It advertises in `node.capabilities`: `worker: {enabled, projects, slots_free, queued}`, `os`, `arch`, `toolchains` (probed: go, flutter, node, python, docker mode, plus a configurable list).

**Authorization.** Jobs arrive over signed mesh calls from a paired, pinned node only (existing node keys). The worker accepts a job only for a project in its `projects` allowlist; otherwise `403 project not authorized on this worker`.

**Snapshot** (exact working tree, computed on the origin at submit):
- Temporary index (`GIT_INDEX_FILE`), `git add -A` (respects `.gitignore`), minus the *secret excludes* (`.env*`, `*.pem`, `*.key`, `id_*`, `.git-credentials`, `.netrc`, provider homes such as `.claude/`, `.codex/`, `accounts/`, plus a per-project `snapshot_exclude` list); `write-tree`, `commit-tree` on top of HEAD. Edits, deletions and untracked files are all in it. `snapshot` = that tree sha; the job, its result and the poke carry it plus `dirty` (uncommitted files) and `base_head`, so an old pass is never confused with newer edits.
- Transport: `git bundle` of `base_head..snapshot` (the worker already has history through its project replica, refreshed through the existing `/mesh/repo/{project}/bundle`; if the worker lacks `base_head` it fetches first, else the job fails `base_missing`). Size cap, `413` beyond it.

**Job execution.** Disposable workspace `<data>/jobs/<job>`: clone from the replica, checkout the snapshot, scrubbed env (own `PATH`, `HOME` = job dir, no provider env, no git credential, no node token), own process group, hard timeout, same slot queue as W-A (so a worker is protected too). Workspace deleted when the job is collected or after a TTL.

**Protocol** (signed, idempotent; `docs/api.md` Peer-only when built):
- `POST /mesh/jobs {job_id (= origin task id, the idempotency key), origin, project, base_head, bundle, command, cwd, timeout_secs, requires, artifacts: [glob]}` → `202 {state}`; a repeated `job_id` returns the existing job, never starts a second.
- `GET /mesh/jobs/{id}?since=<seq>` → `{state: queued|running|exited|cancelled|lost, exit_code, output chunks, snapshot, started_at, ended_at, artifacts}`; `POST /mesh/jobs/{id}/cancel`.
- Results go back to the origin: output is mirrored into the task's output, exit status into the task, selected artifacts (size-capped) as task attachments, then the normal wake_on poke ("... ran on *<node>* against snapshot *<sha>* (N uncommitted files)"). **No edits are written back to the origin worktree.**

**Failure rules.**
- Pinned and not possible (worker offline, project not authorized, toolchain or OS missing, no slot ever): the task fails at once with the reason and offers alternatives; **never** a silent switch of machine. A busy pinned worker queues there.
- Disconnect after submit: the origin task goes `unreachable` and keeps polling; if the job's fate cannot be learned the task ends `unknown`. **An unknown outcome is never retried automatically**; retry is an explicit act (`POST /tasks/{id}/retry`), which first asks the worker to cancel/confirm the old job id.
- Cancellation, timeout and origin restart: the origin re-attaches to non-terminal jobs by `job_id` on start.

**Built (slice 2).** Snapshot: the temporary index is seeded from HEAD (tracked files stay tracked even if `.gitignore` now matches them; tracked files matching a secret exclude are removed; deletions work). Inbound jobs share the node's heavy slots with local tasks (one queue). A retry needs the old job confirmed over (a job lost at a worker restart is `unconfirmed`: a node's death does not kill its job's process group and we do not record pid/start time to kill orphans yet, so the origin refuses to retry it); the replacement row is created once, durably (`task.retry_of`, unique); an ambiguous submit followed by lost contact is `unknown`. A placed check passes only on an exact clean match (`snapshot_dirty` 0). Differences from the plan above: the bundle travels inline in the signed call (5 MiB cap); placed tasks support `wake_on: exit` only; artifacts are not collected yet; `unreachable` is a `reason` on a still-`running` task (the only new state is `unknown`); the per-project `snapshot_exclude` is a node-local setting (`PUT /projects/{id}/snapshot-exclude`); a project default `task_placement` is not built; `requires`/toolchain checks wait for W-C (capabilities carry `worker {enabled, projects, slots_free, queued}`, `os`, `arch`). Contract: [api.md](api.md) (Placed tasks, Peer-only), migration `0032_task_placement`.

## W-C: automatic placement

`node: auto` filters workers by `requires {os, arch, toolchains, docker}` and project authorization, then picks the lowest load (`slots_free`, `queued`); the local node competes as a candidate. A job needing macOS stays local on a Mac origin. The choice and the reason are recorded on the task. If no candidate qualifies the task fails (for `auto`, local is just one candidate: it runs locally if it qualifies).

## Testing

Isolated nodes only (never the user's hardware): two or more in-process nodes on temp dirs and loopback, paired as in the existing mesh e2e tests, `provider.Fake` for cats. Cases: snapshot includes an uncommitted edit, a deletion and an untracked file and excludes `.env` and provider homes; two cats and one slot (one runs, one waits); result reaches the originating cat; pinned job with a dead worker fails without running locally; lost submit response does not duplicate the job; unauthorized project refused; macOS-only requirement stays local. A comparison of M3 responsiveness and total turnaround with local-only execution is a manual measurement for later.
