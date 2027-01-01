# Work-only nodes: run a cat's tasks on a chosen machine

Status: design agreed by Whiskers (task execution owner), 2026-12-29. Source: canvas note "Work-only nodes". Build order: **W-A** local limits (queue), **W-B** explicit remote placement, **W-C** automatic placement. Whole-cat migration is a separate track: [Move a cat between nodes](#move-a-cat-between-nodes) (design, not built). Logical Work items (the backlog) belong to the Work queue, not to this track.

The cat, its conversation and its provider account stay on the node it lives on (the *origin*). Only one expensive command (a *job*) runs elsewhere, on a *worker*: a paired node that needs build tools, not a UI, an AI account or provider credentials. An ordinary node can opt in to be a worker too.

## W-A: node-wide heavy-task limits (local)

- `task_start {heavy}`; a command equal to a check of the cat's active assignment is heavy too. Non-heavy tasks, terminals and shells are never queued or counted.
- Node setting `task_limits {heavy_slots}` (node-local, not synced; default `1`).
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

## Move a cat between nodes

Status: **design**, not built, 2027-01-01 (backlog item `01MB8P4EVCJMPVFMDNKSJP2XWS`, label `cat-move`). Extends [sync.md](sync.md#agent-ownership-leases-and-failover) and §2 "Cat handover" of [design/sync-node-local-state.md](design/sync-node-local-state.md#2-cat-handover-a-cat-moves-between-nodes). That note fixed the ownership rules: quiesce, fence with `epoch+1`, the `agent_handover` table and the late-op rule. This section specifies the whole move: preconditions, the handover protocol, the worktree and provider session, what moves and what stays, failure rules, visibility, the API and the slices.

**User direction (2027-01-01).** The mesh is one workspace. Cats live on deneb. A cat can be moved by the user (right-click → *Move to…*) or by the cat itself (`move_self`). W-B is different: it runs one job elsewhere and the cat stays where it is. A move changes the cat's owner: after it, the target node runs the cat's turns, tasks, boops and queue.

**A move is not a failover.** The owner hands the cat over while both nodes are up, so nothing is lost and no quorum is needed. Failover (the owner is gone, another node takes the cat) stays the opt-in path from sync.md. The only overlap is the manual *reclaim* below.

### Terms

- **Source** `A`: the current owner (`agent.node_id`). **Target** `B`: the node the cat moves to. The source drives the whole move. The target never claims a cat on its own.
- **Move id**: a ULID. Every mesh call carries it, so each call is idempotent.
- **Epoch**: `agent.epoch` (exists, default 0). A move sets `epoch = e+1` in the same write that sets `node_id = B`.

### Preconditions

`GET /agents/{id}/move-targets` checks all of these, and `POST /agents/{id}/move` checks them again. A failed check is a *reason* with a code, so the UI can grey out a target and say why.

| # | Check | Code | Notes |
|---|---|---|---|
| 1 | The call runs on the owner | `replica` | `409 replica` like every write to a replica, until forwarding ([sync-node-local slice 6](design/sync-node-local-state.md#build-plan)) passes it on to the owner. |
| 2 | The cat is idle: no running turn, no queued prompt, no compaction, no `land_work` in progress | `busy` | `when_idle: true` waits for idle instead of failing, and `move_self` always does (the cat is mid-turn when it calls it). While a move waits, new prompts are still delivered as usual; the move starts at the first idle moment. |
| 3 | No running or queued task, no open terminal (PTY) | `tasks` | The reason lists the tasks. `stop_tasks: true` stops them (detached ones too). Task rows stay on A; they are node-local history. |
| 4 | B is paired, online, has a pinned key (4b: every move call is signed) and advertises `capabilities.move >= 1` | `offline`, `unsigned`, `old_version` | |
| 5 | The cat's account is `ready` on B, or the request names another account that is ready on B | `account` | Needs `account_node` from sync-node-local slice 1. Until then B answers this in the prepare call (`account_not_ready`). |
| 6 | B has a replica of the primary project, or can clone one from a peer (the sync.md "Project repos" path, done during prepare) | `project` | Secondary projects in `agent_project` are not required: B clones them later on first use. |
| 7 | No live kittens, or cross-node parent links exist | `kittens` | See [Kittens stay](#what-moves-and-what-stays). Until the parent link works across nodes, the reason lists the kittens, and the user retires them or waits. |
| 8 | No node-local work state that cannot follow yet: a non-empty work queue, open assignments (as assignee or reviewer) or a claimed backlog item | `queue` | Lifted once sync-node-local slices 1 and 2 make these owned and shared rows. |
| 9 | B has room: `max_agents` and free disk for the worktree (estimated from the WIP tree size) | `capacity` | |
| 10 | A soft check: B's capabilities satisfy the cat's docker mode and `os` | `warning` only | The move is allowed. The target row carries a warning, e.g. "deneb has docker: none". |

Archived (`retired`) cats cannot move. A harness account cannot move (the same `notAHarness` rule as an account switch).

### Handover protocol

Three phases. Only **commit** changes ownership, and it is one local transaction on A. Before commit, everything can be undone. After commit, nothing is undone automatically. This follows sync.md: data is pulled, never pushed. A *tells* B (a small signed POST), and B *pulls* the bulk (bundle, session file) from A.

**0. Start (on A).** `POST /agents/{id}/move {node, account_id?, when_idle?, stop_tasks?}` runs the preconditions. It writes a node-local `agent_move` row (`id, agent_id, to_node, account_id, epoch_next, state, reason, started_at, updated_at`, state `waiting_idle|preparing|committed|aborted`), sets `agent.status = moving` (`status_text "→ deneb"`) and answers `202 {move}`. While the cat is `moving`, a new prompt answers `409 {code:"moving"}` in the API and is held in the in-memory queue for MCP and pokes. If the move aborts, the held prompts run on A. If it commits, they are dropped from A and re-sent on B (the **handover of queued prompts**: A includes them in the prepare manifest as text, B enqueues them on activation). The window is seconds long.

**1. Checkpoint (on A).**
- Flush: end the runner's idle provider process if one is kept, stop the cat's boop timers for now (the rows stay), close terminals, `kCommitNow` on the memory repo (the cat's last log lines go out with memory sync).
- **WIP snapshot** of each worktree the cat owns: this is the W-B snapshot function. It uses a temporary index seeded from HEAD, `git add -A` (respects `.gitignore`), the secret excludes, `write-tree`, then `commit-tree` with HEAD as parent. The branch does not move and the cat's index is not touched. The commit is stored in A's bare replica as `refs/meowstro/wip/<agent>` (the ref name sync.md reserved for checkpoints). It records `base_head` (the branch tip) and lists the ignored and secret-excluded files that stay behind. Today's `checkpoint` tool commits on the branch itself, which is a different thing. A move never makes a commit on the cat's branch.
- A Purrvisor's primary worktree (`purrvisor/<name>-<id>`) gets the same treatment. It is the cat's cwd, and a Purrvisor moves with it.

**2. Prepare (B, driven by A).** `POST /mesh/agents/{id}/move/prepare {move_id, from_node, epoch_next, account_id, worktrees: [{project_id, branch, base_head, wip}], session: {provider, provider_session_id, size, sha256} | null, queued_prompts: [...]}` (signed).
- B checks preconditions 5, 6 and 9 itself. This is the authoritative check: A's view of B may be stale.
- B pulls the git data: `GET /mesh/agents/{id}/move/bundle?move=<id>&project=<p>` from A, a `git bundle` of `branch` plus `refs/meowstro/wip/<agent>`, minus what B already has (`have=` as in `/mesh/repo/{id}/bundle`). It streams, with no 5 MiB inline cap. B fetches it into **its own bare replica** as `refs/meowstro/move/<move_id>/{branch,wip}`. The bytes are durable in git before B answers.
- B pulls the provider session file, if any: `GET /mesh/agents/{id}/move/session?move=<id>`. It verifies the sha256 and stores the file in `<data>/moves/<move_id>/`, not yet in the account home.
- B writes its own node-local `agent_move` row (`state = prepared`, same move id) and answers `200 {prepared: true}`. If B already has a `prepared` row with this move id, it answers the same without pulling again.
- Nothing owned has changed. The cat is still A's, and B's staging is invisible.

**3. Commit (on A, one transaction).** Re-check that the cat is still idle and that `agent.epoch` is still `e`, then:
- `agent.node_id = B`, `agent.epoch = e+1`, `agent.status = idle`. `status_text` stays `"→ deneb"` until B activates.
- Insert `agent_handover(agent_id, epoch = e+1, from_node = A, to_node = B, from_seq, move_id, at)`. `from_seq` is A's oplog seq of this op (sync-node-local §2 rule 5).
- `agent_move.state = committed`.

After the transaction, A drops the runner, **revokes the cat's MCP token** (deletes it from `agentTok`/`tokens`), cancels the cat's boop timers (they fire only where `node_id = self`, so the next scheduler tick skips them anyway), and `POST /mesh/nudge`s B. A sends no separate "activate" call. Activation follows from sync alone, so it also works when the commit reaches B through a relay or after B restarts.

**4. Activate (on B, triggered by applying the agent row).** When B's applier sees the `agent` row with `node_id = self`, an epoch greater than the stored one, and a matching `agent_move` row `prepared` for that `epoch_next`, it queues activation. This runs after the apply transaction, never inside it, using the `AfterApply` hook to enqueue:
1. Create the branch in B's replica from `refs/meowstro/move/<id>/branch`. A compare-and-swap creates it. If B already has a different tip for that branch (possible when the project has an upstream and the branch was pushed), the moved tip wins only if it is a fast-forward. Otherwise B creates `<branch>-moved-<id6>` and writes a note.
2. Create the worktree: `git worktree add <B data>/work/<project>/<cat> <branch>`, then restore the WIP as uncommitted changes: `git read-tree -u --reset <wip>` followed by `git reset --mixed <branch>`. The files are exactly the snapshot, edits and deletions included, and previously untracked files are untracked again. Staged and unstaged edits are merged into one state (the index is HEAD).
3. Write B's `worktree` row (`node_id = B`). This row is how A learns that activation happened.
4. Install the provider session (next section) and set `session` state: the same `provider_session_id` for a native resume, or a new session with `recap_pending = 1`.
5. Node-local paths: reset `settings.scratch_dir` to B's scratch dir. Re-run `ensureAttribution` and the push guard on the replica.
6. Issue a fresh MCP token (it happens lazily on the first turn: `AgentToken`). Arm the boops (they are already rows owned through the agent). Start the Purrvisor's scheduler.
7. Enqueue the handed-over prompts, add the system note ("Moved from mbp to deneb; session resumed natively" or "…with a recap"), post the completion purr, publish `agent.moved`, set `agent_move.state = done`, and delete the staging dir and `refs/meowstro/move/<id>/*`.

**5. Cleanup (on A).** When A applies B's `worktree` row for the cat, it marks its own worktree rows **retained**: it removes the git worktree registration and keeps the directory as `<data>/moved/<cat>-<move_id>/` for `move.retain_days` (node setting, default 7). It deletes `refs/meowstro/wip/<agent>` and the cat's branch from A's replica when that branch is not the default branch and has no other worktree. Ignored and secret-excluded files are recoverable from the retained directory until then. A's old `worktree` rows are deleted, and the delete syncs because A still owns those rows (`worktree` ownership is the row's `node_id`, not the agent's).

### Provider session: copy or recap

The adapter declares `SessionPortable` (the `provider.Adapter` interface gains `ExportSession`/`ImportSession`). The choice is made at prepare time and shown in `move-targets` as `session: native|recap`.

| Case | Result |
|---|---|
| Same `provider_account` on B, adapter portable (Claude: `<home>/.claude/projects/<slug(cwd)>/<sid>.jsonl`), file ≤ 32 MiB | **Copy.** A exports the JSONL (and the per-cwd `memory/` folder Claude keeps next to it). B imports it into **B's** account home under the slug of **B's** cwd, which differs because the data dir differs. This is the same code path that moves Claude's per-cwd folder when a Purrvisor's primary project changes (`claudeProjectsDir`), never overwriting an existing file. It keeps `provider_session_id`: native resume, with no recap. |
| Another account on B of the same provider, adapter portable | Copy as above, into the other account's home. This is the "keep the exact history" item under *Switch a cat's account* in [features.md](features.md), and it comes for free here. `account_id` changes through the switch code path (`SwitchAccountKeep`, model mapping), minus its "new session" step. |
| Adapter not portable (Codex, Copilot, Agy, Grok in v1), another provider, the file is missing or over the cap | **Recap.** A new `session` row with `recap_pending = 1`, exactly like an account switch. The first turn on B gets `recap()` of the earlier transcript (the transcript is already on B: it is owned data and synced). |

A failed import on B (disk, bad sha) falls back to recap and says so in the note. It never fails the move after commit. A cat whose context is above `agents.context_guard_tokens` is compacted by the context guard on its first turn on B, as on any node.

### What moves and what stays

**Moves with the cat** (owned through `agent.node_id`, so the rows need no re-emission; the late-op rule keeps A's history valid):

- The `agent` row, sessions, transcript (`message`, `turn_usage`), `cat_message`, `cat_pair`, `feed_item` (open asks included: answering one on B pokes the cat on B), attachments (the blobs are fetched lazily by B as for any replica), and **boops** (the `boop` rows are owned; B's scheduler arms them on activation, A's stopped at commit). A boop that was due during the move window fires once on B (catch-up, as after a restart).
- The worktree: branch plus WIP, restored as uncommitted work. For a Purrvisor this is its **primary worktree**, the `purrvisor/…` branch and its cwd. Other worktrees of a Purrvisor (secondary projects) move the same way if they exist.
- The provider session (copy) or a recap.
- Once sync-node-local slices 1 and 2 land: the work queue, assignments, reviews and task metadata (owned), and backlog claims (the claim log entries keep their `node_id = A`; they are history, and the materialised claim names the same agent).
- The **MCP token** does not move. It is reissued: tokens are per-node random values in memory. A revokes at commit and B issues one on the first turn, so a stale provider process on A cannot call tools as the cat.

**Stays on A:**

- **Kittens.** A Purrvisor's kittens keep running on their node with their worktrees and tasks. `parent_id` is unchanged. This needs cross-node parent links. Today `Manager.Poke` drops a poke for an agent this node does not own (`core/agents.go`, `a.NodeID != m.NodeID`), so a kitten's `report_done`, `ask_user` and idle boops would be lost, and the Purrvisor's supervise tools (`send_message`, `land_work` on the kitten's branch, `approve`) act only on local agents. Required before precondition 7 can be lifted (slice M5):
  - **Poke forwarding.** A poke for a non-local, non-retired agent is sent to its owner (`POST /mesh/forward`, sync-node-local slice 6). It is held in a durable outbox while the owner is unreachable, so it is never dropped silently.
  - **Supervise tools across nodes.** A Purrvisor's tool call on a remote kitten is forwarded to the kitten's owner and answered from there.
  - **`land_work` on a remote kitten.** The kitten's branch is in A's replica. Before it merges, B fetches the branch from the kitten's owner (`/mesh/repo/{id}/bundle`, branch filter), so the merge and gate run on B's replica, where the Purrvisor lives.
- Task rows and task output, terminal history, `event` rows, `vault_access`, `account_usage` samples (all node-local, or synced on their own terms).
- Ignored and secret-excluded files in the worktree (retained on A for `move.retain_days`, listed in the note), the scratch dir contents (`settings.scratch_dir` is node-local), and the running processes of detached tasks (stopped by `stop_tasks`, or the move is refused).
- Memory logs need nothing. They sync through the memory repo, and the cat's new log lines on B go to a `-<node6>` file of B's.

### Failure rules

The invariant is **at most one node runs the cat, for each epoch**. Every runner, scheduler, boop and dispatch path already checks `agent.node_id = self`. Sync-node-local slice 5 adds `epoch` to that check before each turn, so a node whose in-memory view is stale stands down.

| When | What happens |
|---|---|
| B offline or refusing at prepare | A aborts: `agent_move.state = aborted`, reason stored. The cat goes back to `idle` on A, held prompts run, purr "Move of Whiskers to deneb aborted: <reason>; still on mbp". |
| B dies during prepare (A's call times out, the injectable clock bounds the timeout, default 2 min) | As above. A sends `POST /mesh/agents/{id}/move/abort {move_id}` best-effort. B also drops a `prepared` staging that has not been committed after `move.prepare_ttl` (default 1 h), checking first that the agent row still says A at epoch `e`. |
| A restarts with a move in `waiting_idle` or `preparing` | A aborts it at startup (`reconcileInterrupted`). It never commits after a restart without a fresh prepare. |
| B dies after commit, before activation | The cat belongs to B and runs nowhere. The UI shows "moving → deneb (deneb offline)". B activates when it comes back: the git data is already in B's replica (prepare made it durable before commit) and the session file is in `<data>/moves/`. If B lost its staging (disk wiped), it activates from the git refs only, with a recap. **A does not take the cat back on its own**: that would make two owners as soon as B returns. |
| A dies after commit, before B pulled the op | Nothing runs the cat until A (or a peer that relayed A's ops) serves the op. B then activates normally. The window is a nudge round. |
| B stays down for good | The only way back is **reclaim**: an explicit user action on any node (`POST /agents/{id}/reclaim`, warning dialog). It writes `node_id = self`, `epoch = max seen + 1` and an `agent_handover` row with `from_node = B`. It starts from whatever git and session state this node has, with a recap. When B returns, it applies the higher epoch and stands down. This is the failover fencing from sync.md, made manual. It is its own slice and not required for v1. |
| Two moves of one cat at once | Impossible by construction: only the owner starts a move, one `agent_move` is active per agent (unique partial index), and commit compares `epoch = e`. |
| A move from A → B, then B → C, while a third node D is behind | D applies A's and B's ops in any order. Agent row rule: **the higher epoch wins**, regardless of origin. An equal epoch is applied only from the stored owner. Child rows follow the late-op rule (`agent_handover` chain, `from_seq`). |

**Apply rule for the `agent` row** (an addition to sync-node-local §2 rule 5): a pointer-mode `agent` op carries `epoch` in its inlined row. Apply it iff `incoming.epoch > stored.epoch`, or `incoming.epoch = stored.epoch` and `op.origin = stored.node_id`. A higher epoch from a node that was not the owner at `epoch-1` is accepted only with a matching `agent_handover` row (move or reclaim) in the same batch or already stored. Otherwise it parks (paired nodes are trusted; this catches bugs, not attackers).

### Visibility (Purrs and UI)

- **Purrs** on the cat's project feed: at start ("Moving *Whiskers* mbp → deneb"), when done ("*Whiskers* now runs on deneb; session resumed natively / with a recap; 3 ignored files stayed on mbp for 7 days"), and on abort (with the reason). A writes the start and abort purrs, B the done purr, because each writes only what it owns at that moment.
- **Transcript** system notes on both sides of the move (A before commit, B at activation), so the cat learns what happened on its first turn on B.
- **Agent JSON**: `status = moving` with `status_text "→ deneb"`, plus a `move {id, to_node, to_name, state, reason, started_at}` field while a move is active (from the node-local `agent_move` on A, or derived on other nodes from `agent_handover` plus a missing target `worktree` row: "moving, waiting for deneb").
- **Event** `agent.moved {agent_id, from_node, to_node, epoch, session: native|recap}` on every node that applies the change (published after apply, like the other `*.changed` events).
- **UI**: right-click → *Move to…* lists `move-targets`, one row per node, greyed with the reason text. On pick, a confirm dialog shows native or recap, the account, the kittens that stay and the warnings. The owner badge changes on completion. The storyboard and prototype are updated in the UI slice.

### API sketch

Public (routes get `routeIO` entries and e2e tests in `e2e_agents_test.go` or a new `e2e_move_test.go` using `startNodes`):

```
GET  /agents/{id}/move-targets
  → [{node_id, name, online, eligible: bool,
      reasons: [{code, text}],            // empty when eligible; code per the preconditions table
      warnings: [{code, text}],
      accounts: [{account_id, label, provider, same: bool, ready: bool}],
      session: "native" | "recap",
      kittens_staying: [{agent_id, name}]}]
POST /agents/{id}/move {node, account_id?, when_idle?: bool, stop_tasks?: bool}
  → 202 {move: {id, to_node, state, reason}}
  409 replica | busy | moving (another move active), 400 {code, text} for a failed precondition
POST /agents/{id}/move/cancel            // only before commit; 409 committed afterwards
POST /agents/{id}/reclaim {}             // later slice; owner must be offline
```

Peer-only (signed, idempotent by `move_id`):

```
POST /mesh/agents/{id}/move/prepare   {move_id, from_node, epoch_next, account_id, worktrees, session, queued_prompts} → {prepared}
GET  /mesh/agents/{id}/move/bundle?move=&project=&have=   git bundle (branch + wip), streamed
GET  /mesh/agents/{id}/move/session?move=                  provider session export, streamed
POST /mesh/agents/{id}/move/abort     {move_id}
```

MCP toys: `move_self {node, when: "idle"}` (any cat with the toy. It always waits for the end of the current turn and returns at once with the move id), and `move_agent {agent_id, node}` (Purrvisor, for its own kittens, same rules). A user's *Move to…* and the toys share one core entry point, `Manager.MoveAgent`. Node capabilities gain `move: 1`.

Schema (new migrations, not frozen ones): `agent_move` (node-local, in `syncNotSynced`), and `agent_handover` (owned, added to the oplog registry with owner = `from_node`; reclaim rows use the reclaiming node). `worktree` gains `retained_until` (node-local column, excluded). The data-model.md and sync.md generated sections are regenerated in the slice that adds each table.

### Slice plan

Each slice lands alone, with its tests on isolated in-process nodes (`startNodes`, `provider.Fake`, injectable clock; never the user's hardware).

| # | Slice | Needs | Contents | Tests |
|---|---|---|---|---|
| M0 | Epoch fencing | sync-node-local slice 0 | `agent` row apply rule (higher epoch wins), `agent_handover` table + the late-op rule, runner/scheduler/boop/dispatch check `node_id = self AND epoch = loaded` (this is sync-node-local slice 5) | unit + 3-node e2e: stale owner cannot run a turn or fire a boop; C applies A's late ops and B's new ones in any order and converges |
| M1 | WIP snapshot and restore | W-B snapshot (built) | `refs/meowstro/wip/<agent>` from the W-B snapshot function; restore with `read-tree -u --reset` + `reset --mixed`; move bundle endpoint | unit: edit, deletion, untracked file survive a round trip; ignored and `.env` files are listed and stay; branch tip untouched |
| M2 | Move a plain cat (no kittens, no queue) | M0, M1 | `agent_move`, `POST /move`, `move-targets`, prepare/commit/activate/cleanup, recap only, purrs, `agent.moved`, `status = moving`, MCP token revoke, boops follow | e2e A→B: transcript, boop fires on B only, MCP token on A refused, worktree content identical; B offline at prepare → aborted, still on A; B killed after commit → activates on restart; A restart mid-prepare → aborted |
| M3 | Native session copy | M2 | `ExportSession`/`ImportSession` for Claude (cwd slug rewrite, per-cwd memory folder), size cap, fallback to recap | e2e with Fake: same `provider_session_id` on B; oversized or missing file → recap with a note |
| M4 | Purrvisors | M2, sync-node-local slices 1 and 2 | primary worktree, work queue, assignments and claims follow; lift precondition 8 | e2e: Purrvisor with a queue and an active assignment moves; B dispatches the next item; A cannot dispatch |
| M5 | Kittens stay | M4, sync-node-local slice 6 (`/mesh/forward`) | poke forwarding with an outbox, supervise tools across nodes, remote-branch fetch for `land_work`; lift precondition 7 | e2e: kitten on A reports done to its parent on B; Purrvisor on B lands it; owner offline → poke delivered on return, never dropped |
| M6 | UI and toys | M2 (M4/M5 extend it) | *Move to…* menu and dialog, owner badge, moving state; `move_self`, `move_agent`; storyboard + prototype; contract test lines | flutter tests for the menu states; MCP golden |
| M7 | Reclaim (optional) | M0 | `POST /agents/{id}/reclaim`, warning UI | e2e: B down, reclaim on A, B returns and stands down |

M2 alone already covers "move my idle kitten-less cats to deneb". M4 and M5 are what "Purrvisors should not notice" needs.

### Open questions

1. **Kittens.** Kittens stay on their node (as asked). Until M5, should moving a Purrvisor with live kittens be **refused** (the proposal) or **allowed with a warning**, knowing that its kittens' reports are lost until forwarding exists? A third option: move the kittens along (each kitten is a move of its own, after the Purrvisor's).
2. **Ignored files.** `.env`, build outputs and `node_modules` stay on A (retained 7 days). Is that right, or should a move copy ignored files too (bigger, and it carries secrets to another node, which the W-B rules avoid)? A middle way: a per-project `move_include` list.
3. **Prompts during the move window.** The proposal holds them and hands them over to B. The alternative is a plain `409 moving` with the UI retrying. Is a seconds-long refusal acceptable?
4. **Staged and unstaged.** The restore merges both into "unstaged". Does any workflow rely on a staged index across a move?
5. **Retention on A**: `move.retain_days` default 7. Enough, or should retention last until the user confirms?
6. **Reclaim (M7)**: wanted at all, given that failover is opt-in and "no double owner" is the priority?
7. **Session copy across accounts** of the same provider (table row 2): allowed by default, or only when it is the same account? Claude ties nothing in the JSONL to the account, but the provider's terms might matter.
8. **Who may move a cat**: the user, the cat itself (`move_self`) and its Purrvisor (`move_agent`). Should a Purrvisor also be allowed to move *itself*, which ends its turn and resumes on B, without the user's OK?
