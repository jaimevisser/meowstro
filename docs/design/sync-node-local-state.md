# Design: sync the node-local tables

Status: **in progress**: slices 0, 1 and 2 built (see "as built" below the build plan), 2027-01-01. Extends [sync.md](../sync.md) (stages 0-4b). Written for the `deneb` home-node move.

**Goal (user).** `deneb` becomes the 24/7 home node. Every cat moves there; the MBP keeps the UI and runs extra builds (W-B placed jobs, [work-nodes.md](../work-nodes.md)). Purrvisors should not notice that there are several nodes. **A node that is down must never mean information is missing.**

Today the tables below are node-local (`syncNotSynced` in `backend/internal/store/oplog.go`, sync.md "Not synced"). If deneb is down, the MBP cannot show the backlog, any Purrvisor queue, assignments, account logins or deploy history. This note decides, for each table, how it syncs. It also sets the conflict rules and gives a build plan in slices.

## Summary

- **No new sync engine.** Everything uses the two existing oplog modes: *shared* (per-column LWW on the HLC) and *owned* (pointer mode: only the owner applies, the receiver upserts). There are two engine additions: composite primary keys in LWW mode, and a post-apply hook per table.
- **Cat-owned state follows the cat**: work queues, assignments, reviews and task metadata become owned rows, with the owner `agent.node_id`. Replicas are read-only, like transcripts today.
- **The backlog becomes shared.** The claim is the one real multi-writer conflict. It moves into an append-only **claim log**, owned by the node that wrote each entry. A pure function picks the winner: the earliest claim in each generation, following lineage. So a partitioned node can still claim, and every node settles on the same winner.
- **Local for good reasons**: `event` (a notification stream), `job`/`job_output` (the worker side; results already go to the origin's `task`), `task_output` (v1), and the secret or bookkeeping tables listed in sync.md.
- **A cat moves between nodes by handover**, not failover. The old owner quiesces the cat, then writes one handover record with `epoch+1`. After that the new owner writes. A per-agent handover table lets late ops from the old owner still apply.

## Decisions per table

| Table | Decision | Owner / key | Reason |
|---|---|---|---|
| `work_item` | **owned** (pointer) | agent's node (`ownerOfAgent`, `agent_id`) | A Purrvisor's queue runs where the Purrvisor runs. Only that node dispatches, so there is one writer and no dispatch conflict. Replicas show the queue while the owner is down. |
| `work_queue` | **owned** | agent's node | `paused`/`hold` are part of the queue. |
| `assignment` | **owned** | agent's node (the assignee) | The node that runs the cat binds tasks, counts reports and escalates. Supervisors on other nodes write through forwarding (slice 6). |
| `assignment_review` | **owned** | the assignment's agent node (`SELECT a.node_id FROM assignment s JOIN agent a …`) | The rule "a `return` closes the submission" is transactional on one DB. Reviews therefore have to be written on the assignment's node, never merged. |
| `task` (not in the brief, required) | **owned**, metadata only | agent's node | Verification is derived from the tasks bound to an assignment (`head_*`, `dirty_*`, `exit_code`). If assignments synced without tasks, a replica could not compute verification. Node-local paths (`cwd`) are redacted. |
| `task_output` | **local** (v1) | | A chunked ring buffer of live terminal output, high volume. The verdict a replica needs is on `task`. See open question 4. |
| `backlog_item` | **shared LWW** for the content columns (`project_id, text, title, intent, assignee_agent_id, priority, labels, rank, created_by, created_at`). The claim columns (`status, claimed_by, work_item_id, claimed_at, done_at`) go to `syncExcluded`: each node **materialises them locally from `backlog_claim`** | any node | Anyone edits, reorders and reprioritises from any UI; per-column LWW already fits. The claim is a state machine, and LWW cannot tell a concurrent claim from a later legitimate release. |
| `backlog_claim` (**new**) | **owned**, append-only | the writing node (`node_id` column) | The claim log. One writer per row, so it syncs with no conflict. The conflict is resolved when the log is read. See [Claims](#1-claims). |
| `backlog_dep` | **shared LWW**, composite key `(item_id, depends_on_id)` | any node | A set of edges: insert and delete only, no column edits. A cycle created on two nodes at once is handled at read time (see [Dependency cycles](#dependency-cycles)). |
| `issue_sync` | **shared LWW** (config and last-run columns) + new column `node_id` = the node that runs the poller | config: any node. Run columns: only the poller node writes them | Every node shows the config and the last run. Only one node polls, so there are never two concurrent imports. Git credential tokens already reach every node sealed (4b), so any node can be the poller. |
| `issue_link` | **shared LWW**, with a **derived id** (hash of `project_id, provider, host, repo, number`, the same rule as `vault_secret`). The imported `backlog_item` gets a derived id too | the poller node | Without derived ids, two nodes importing one issue (a poller change during a partition) produce two rows. On apply they hit `UNIQUE(project_id, provider, host, repo, number)` and park forever. With derived ids they are the same row. |
| `account_node` | **owned** (`OwnerCol: node_id`), `home_path` redacted | the login's node | The MBP must know that an account is `ready` on deneb: for spawning there, for handover checks, and for the Accounts page. This is status only. Logins, homes and secrets never leave the node. Every local reader must filter `node_id = self` (slice 1 audits this). |
| `account_usage` | **shared LWW**, composite key `(account_id, window)` | any node that samples | Quota is a fact about the provider account, not the node. The newest sample wins, which is what the usage widget wants. If all cats are on deneb, the MBP would otherwise show nothing. |
| `deploy` | **owned**, new column `node_id` (default self) | the deployed node | A restart is about one machine, so only that node acts on it (`Tick` filters `node_id = self`). Replicating it read-only answers "did deneb's last deploy fail?" while deneb is down, which is exactly when the answer matters. Local paths (`backup_path`, `log_path`, `worktree`) are informative only and contain no secret. |
| `deploy_request` | **owned**, new column `node_id` | the target node | Belongs to a deploy. `request_deploy` targets the caller's node. |
| `event` | **local** (decision 5 stands) | | It is the UI notification stream: autoincrement ids, a resume cursor (`WHERE id>?`). Each node already publishes its own `*.changed` events after applying remote ops. The facts it announces live in synced tables, so replicating it would fire every event twice and lose nothing it protects. |
| `job`, `job_output` | **local** | | The worker side of a placed task (W-B). The origin mirrors exit status and output into its own `task` / `task_output`, and `task` syncs. A worker's job row is scratch state with a TTL. |
| `vault_access` | local (unchanged) | | Not in the brief. It is the access log of the node the cat fetched on. Once the cats are on deneb, it is deneb's. Revisit only if audit from the MBP becomes a need. |

**Work items (the brief's extra question).** They are **not synced today**: `work_item` and `work_queue` are in `syncNotSynced` ("a Purrvisor queue runs on its node"). They become owned rows (table above).

## Conflict rules

### 1. Claims

**Where a claim runs.** A claim runs on the node that owns the claiming Purrvisor, because it creates a `work_item` in that Purrvisor's queue, and the queue is owned data. A claim asked for on another node (the MBP UI claiming for a deneb Purrvisor) is forwarded to the owner (slice 6). Until forwarding exists, it is refused with `409 replica`, like any other write to a replica.

**Why not an arbiter.** Sending every claim to a project "home node" would be linearisable. But no claim could happen while that node is unreachable, and a claim would become a two-node transaction (the arbiter writes the backlog, the claimer writes the work item, and a crash between them leaves a dangling claim). With all Purrvisors on deneb, races between nodes are rare. So we prefer availability with a deterministic merge.

**The claim log.** `backlog_claim(id ULID PK, item_id → backlog_item ON DELETE CASCADE, parent_id (nullable: the entry this one follows), kind claim|release|done|cancel|reopen, agent_id, work_item_id, node_id, hlc, at)`:

- Every change of claim status **appends** an entry. Its `parent_id` is the **current head** (the last entry on the winning path, as this node sees it now), and its `hlc` comes from the local clock (the trigger's `sync_state`).
  - `claim`: `backlog_claim` / `POST /backlog/{id}/claim`. Parent: an open head (`release`, `reopen` or none).
  - `release`: explicit release, or the work item cancelled or deleted (today's `backlog_work_cancelled` / `backlog_work_deleted` triggers).
  - `done`: the work item reached `done` (`backlog_work_done`).
  - `cancel` / `reopen`: the user cancels or reopens the backlog item itself, from any node.
  - A transfer (`backlog_work_moved`) is already refused for claimed items, so it needs no entry.
- The `backlog_work_*` triggers stop updating `backlog_item` directly. They append log entries instead, then the materialiser runs (below).
- **Resolution (pure, the same on every node).** Start at the root, the entries with `parent_id IS NULL`. Among the children of the current node, the winner is the one with the **lowest `(hlc, node_id)`**. Follow winners until there are no children. The last winner is the **head**. The materialised `status`, `claimed_by`, `work_item_id`, `claimed_at` and `done_at` come from the head: after `claim` the item is claimed by its agent, after `done` it is done, after `release`/`reopen`/none it is open, after `cancel` it is cancelled.
- **Lineage, not timestamps, orders the real sequence.** A release always follows its own claim, so it can never overtake a later claim. An entry on a **losing branch** (for example, the loser releasing its lost claim) never affects the head.
- **Earliest wins** (not latest): the first claimer is the one most likely to have started work already.
- **Eligibility during a partition.** Each node checks dependencies, addressee and queue pause/hold locally, against what it can see. A claim that looks eligible on a stale view and wins stays valid. We accept this: after the merge, `backlog_list` shows it like any other claim.
- **Materialisation** runs in the same transaction as applying the log entries (the post-apply hook from slice 0), and again after a local append. It writes only the excluded columns and never emits an op, because they are in `syncExcluded`.

**What the loser sees.** When a node sees that the head no longer contains **its own** claim entry, and that entry's work item lives on this node, then that node, and only that node, acts on the loser's work item:

- `queued` or `saved`: the item is cancelled **without the cancel hold**, with `blocked_reason = "claim lost to <Purrvisor> on <node>"`. Cancelling does **not** append a `release`, because the entry is already off the winning path.
- `active` or `waiting`: the item is left alone. Work may be in progress, and cancelling it would throw that away without asking. It simply stops being linked: `WorkItem.backlog_id` is read from `backlog_item.work_item_id`, which now names the winner. Finishing it later touches nothing.
- In both cases the Purrvisor gets one system notification: "Your claim of *<title>* lost to *<winner>* (claimed first while *<node>* was unreachable). Your item `<id>` was cancelled / is no longer linked; coordinate with *<winner>*." A purr goes on the backlog item's project feed.
- The winner sees nothing. The board shows the winner. `BacklogItem` gains `lost_claims: [{agent_id, agent_name, node_id, at}]` (read from the log) so the card can say "also claimed by X (lost)".

**Cancel against claim.** The rule is the same. If the user's `cancel` (MBP, offline) has a lower hlc than a Purrvisor's claim on deneb from the same parent, the cancel wins and the Purrvisor is told that its claim was lost. The reverse case leaves the item claimed, and the user's cancel shows as superseded on the card.

### Dependency cycles

`backlog_dep` edges merge by LWW, so each node refuses a cycle only against what it sees. Two nodes can still create `x→y` and `y→x` concurrently. Rule: when computing `blocked_by`, a cycle is broken at the edge with the highest `_born` hlc (`crdt_clock`), which is ignored. `BacklogItem` flags `dep_conflict: true` so the UI can ask the user to remove one edge. No row is deleted automatically.

### Work-item dispatch

There is one dispatcher by construction. Only the node where `agent.node_id = self` runs a Purrvisor's scheduler. The dispatch compare-and-set (`WorkTransition`) gains `AND (SELECT node_id FROM agent WHERE id=work_item.agent_id) = <self>`, so a node that just handed the cat over cannot dispatch even with a stale in-memory view. The same item cannot be dispatched on two nodes unless two nodes both believe they own the cat, and handover fencing (below) prevents that.

### 2. Cat handover (a cat moves between nodes)

This is not needed for concurrency, but it is needed for "all cats move to deneb" (see open question 2). The full move design (prepare/commit/activate protocol, worktree and session handover, failure rules, API, slices M0-M7) is in [work-nodes.md](../work-nodes.md#move-a-cat-between-nodes). It adds one rule to the list below: an `agent` row with a higher `epoch` wins.

1. **Quiesce** on the old owner A: no turn running, queued prompts drained or refused, heavy tasks ended or cancelled, memory flushed. Handover to node B is refused with `409` while the cat is busy; an option retries when idle.
2. **Preflight**: B is online, B has a `ready` `account_node` for the cat's account (visible once slice 1 replicates `account_node`), B has a replica of every project in the cat's `agent_project`, and the worktree branch plus a WIP commit (`refs/meowstro/wip/<agent>`) have been fetched into B's replica through `/mesh/repo/{id}/bundle`.
3. **Fence** on A, in one transaction: `agent.node_id = B`, `epoch = epoch+1`, plus a row in a new owned table `agent_handover(agent_id, epoch, from_node, to_node, from_seq, at)`. `from_seq` is A's oplog seq of this very op. A stops its runner for the cat.
4. **Activate** on B when it applies the agent row with `node_id = self`: B recreates the worktree from the branch and WIP ref, starts the cat's loop (Claude resumes natively if its session file moved, otherwise a fresh session seeded with a recap, as in sync.md failover), and takes over the queue. An `active` work item with `dispatched_at = 0` is redelivered; with `dispatched_at > 0` it keeps today's at-most-once guarantee and gets a "moved to B, continue" note.
5. **Ownership rule for late ops.** An op from origin X for a row owned through agent G is accepted iff `X = agent(G).node_id`, **or** an `agent_handover(G, from_node = X)` exists with `from_seq > op.seq`. This covers a third node C that gets A's last ops after the handover op (relay, parked retries). Apply order in a batch: an agent op that moves ownership away from its origin is applied **last** in its batch.
6. **Fencing.** Any write A attempts for G after step 3 fails its local owner check, because the code paths already test `agent.node_id = self`. Any op A emits with a higher seq is rejected everywhere by rule 5.

Everything owned through the agent moves with it: transcript, work queue, assignments, tasks, boops, feed items. Historical rows do not need to be re-emitted, because rule 5 keeps them valid.

### 3. Catch-up and late join

- **Downtime within the horizon**: nothing new. There are per-origin cursors (`sync_cursor`), pointer-mode ops keep one op per row, and a returning node pulls, with each page applied in one transaction. The materialiser runs for every `backlog_item` touched in a page.
- **Beyond the horizon / a new node (4a snapshot)**: the new tables join the snapshot scan in FK order: `backlog_item` → `backlog_dep` → `backlog_claim` → `issue_sync` → `issue_link`, and `agent` → `work_queue` → `assignment` → `work_item` → `assignment_review` → `task`, then `account_node`, `account_usage`, `deploy` → `deploy_request`. The LWW rows carry their `clocks` map, and the tombstones are in `_tombstone`, as today.
- **Deletes of owned rows** are only reconciled for `agent`, `worktree` and `project_replica` today. Add an owner sweep, following the same pattern, for `work_item`, `task` and `deploy_request`, the owned rows that can be deleted without their parent. Assignments and reviews are never deleted without their agent. `backlog_claim` is append-only and is deleted only by cascade.
- **Volume**: work items, assignments and claims are small. `task` adds one row per command. `account_usage` adds one LWW op per sample, pruned by the existing 7-day acknowledged compaction. `sync.history_days` also applies to `task` (`HistCol: started_at`).

### 4. Migration of existing rows

- **Existing rows reach peers through the existing `sync_backfill(tbl)`**: every registry table not yet backfilled gets one `put` per row at the first start of the new binary. This needs no data migration except for the cases below.
- `backlog_claim` is seeded from existing data by a migration (`YYYYMMDDHHMM_backlog_claim.sql`): one `claim` entry for each `claimed` item, plus a `done` child for each `done` item or a `cancel` for each cancelled one. The entries use the local node id, with `hlc` built from `claimed_at` / `done_at`. Ids are deterministic (hashed from item id and kind), so two nodes that both seed the same item (which cannot happen today: the backlog is per node) would produce identical entries.
- The `backlog_work_*` triggers are dropped and recreated in that migration as log appends. They get a `WHEN (SELECT applying FROM sync_state) = 0` guard, so a work-item state change applied from a peer never fires application logic on a replica. **This is a real gotcha**: today every app trigger also fires during apply.
- **Derived ids for `issue_link` and imported backlog items** apply to new rows only. Existing links stay, because one node ran the poller so far, so there are no duplicates. As a safety net, the applier treats a conflict on the unique issue key as "the same issue": it keeps the row with the lowest id and repoints `backlog_item_id`. A test covers this.
- `issue_sync.node_id` and the two `deploy*.node_id` columns are additive, with the default set to this node by a migration `UPDATE`.
- **`TestSyncRegistryCoversSchema` stays the gate.** Each slice moves its tables from `syncNotSynced` into `syncTables`, and every excluded column (the `backlog_item` claim columns, `task.cwd` if it is excluded rather than redacted) into `syncExcluded` with a reason. New tables (`backlog_claim`, `agent_handover`) fail the test until they are classified. The generated sync-tables section of sync.md and the data-model sections are regenerated (`go run ./cmd/gendocs`) in the same commit.

### 5. API, contract and UI

- **Reads need no change**: `GET /backlog`, `GET /agents/{id}/work`, assignments, verification, accounts and tasks answer from local rows on every node.
- **Replica writes**: `ownerKind` in `api/api.go` extends to `/work/{id}`, `/assignments/{id}` and `/tasks/{id}`, and the claim route checks the claimer's owner. They answer `409 replica` until slice 6. Then the node forwards the write to the owner (`POST /mesh/forward`, signed), so the MBP UI works unchanged; `409 replica` with `owner_offline: true` remains only while the owner is unreachable.
- **Contract additions** (additive fields, regenerated): `BacklogItem.lost_claims`, `BacklogItem.dep_conflict`, `IssueSync.node_id` (+ `PUT` accepts it), `WorkItem.replica` / `Assignment.replica` (the same meaning as `Agent.replica`), `Deploy`/`DeployRequest.node_id` once deploys get an API. New route `POST /agents/{id}/move {node}` and event `agent.moved` (slice 7).
- **MCP (Purrvisors)**: no new toys, in keeping with "invisible". `backlog_claim` may return the lost-claim notification later. `find_cats` lists live cats of every node (today "on this node") once forwarding makes cross-node messages work; that is outside this note.
- **UI**: the backlog card shows "lost claims" and dependency conflicts; the Issue sync settings gain "polls on: deneb"; the agent menu gains "Move to…" (slice 7); work queue and assignment panes show the replica badge and disable actions while the owner is offline. The storyboard and prototype are updated in the slices that add each element.

## Build plan

Each slice lands alone, with its tests. Backend slices include the migration, the registry change, regenerated docs and an e2e test in `sync_e2e_test.go` style (two or three in-process nodes from `startNodes`, `provider.Fake`). Ordering: 0 → 1 → {2, 3, 4} → 6 → 7. Slice 5 is independent after 0.

| # | Slice | Contents | Tests |
|---|---|---|---|
| 0 | Engine prerequisites | Composite PKs in LWW mode (`pkExpr` exists; `applyLWW`, `clockOf` and the trigger builder still use `t.PK`); a per-table `AfterApply(tx, pks)` hook; the `applying` guard for app triggers (`backlog_work_*` first). No table changes | Unit: composite LWW insert/edit/delete/resurrect; hook called once per page with the touched pks; an app trigger does not fire while applying |
| 1 | Cat-owned replicas | `work_item`, `work_queue`, `assignment`, `assignment_review`, `task` (metadata), `account_node` (redacted `home_path`) as owned; audit local readers of `account_node` (`storage.go` home scan, `accounts.go` listing) for `node_id = self`; `ownerKind` 409s; owner-delete sweep for `work_item`/`task`; dispatch CAS checks ownership | e2e: a Purrvisor's queue, active item, assignment and verification on A are visible on B with the same ids; B refuses a work or assignment write (`409 replica`); A stopped, B still serves; forged op from C rejected; snapshot late joiner gets the queue |
| 2 | Shared backlog and claim log | `backlog_item` content LWW plus claim columns excluded; `backlog_dep` LWW; `backlog_claim` + materialiser + migration seeding it; triggers to log appends; loser handling and notification; cycle rule; `lost_claims` / `dep_conflict` in the contract | e2e: item on A appears on B; **partition**: claims by Purrvisors on A and on B, heal, same winner on both, loser queued item cancelled without hold and notified, loser active item unlinked; claim → release lineage (a loser's release cannot reopen); cancel against claim; replay and out-of-order arrival give the same head; dependency cycle across nodes flagged; migration seeds the log from existing claimed/done items |
| 3 | Issue sync across nodes | `issue_sync` LWW + `node_id` (poller home, default the enabling node); `issue_link` LWW with derived ids, derived backlog item ids on import; unique-key conflict merge | e2e: only the home node polls (fake tracker); links and status visible on B; poller moved to B during partition, both import one issue, converge to one link and one item |
| 4 | Usage and deploy history | `account_usage` LWW (composite key); `deploy`, `deploy_request` owned with `node_id`; `Tick` filters self | e2e: a usage sample on A shows on B; a failed deploy on A is readable on B while A is down; B never acts on A's deploy |
| 5 | Dispatch and claim fencing hardening | Ownership check inside every queue/claim compare-and-set, `epoch` checked by the runner before each turn | Unit/e2e: a stale owner cannot dispatch or claim after `node_id` changed under it |
| 6 | Write forwarding (**replaced** by slices F1-F3 and F6 of [mesh-one-workspace.md](mesh-one-workspace.md#slice-plan), which also route it over reverse links and relays) | `POST /mesh/forward` (signed): the API layer forwards a write on a replica to the owner and returns its answer; `409 replica {owner_offline}` when unreachable; claims go to the claimer's owner | e2e: from B, add a work item, claim a backlog item for A's Purrvisor, approve A's assignment, with results identical to calling A; owner offline answers `409`; idempotency key prevents a double write on retry |
| 7 | Cat handover | `agent_handover` table (owned), `POST /agents/{id}/move`, quiesce/preflight/fence/activate, late-op ownership rule, apply-order rule, `agent.moved` event, UI "Move to…" | e2e: move a Purrvisor with a queue, an active assignment and a backlog claim from A to B; B dispatches the next item; A can no longer write; a third node C that gets A's last ops after the handover converges; parked old-owner op accepted, post-fence op rejected |
| 8 | Docs and handoff | sync.md status line and table, data-model.md, api.md behaviour, `docs/handoff/backend-to-frontend-…` for lost claims, replica queue and move | |

**Slice 0 as built** (sync.md "Engine rules added for the node-local tables"): composite keys in LWW mode, `AfterApply`, and the applying guard on `backlog_work_*` (migration `202701011500_backlog_work_applying_guard`). What it means for later slices:
- A composite key's values must not contain `/`; the applier parks such inserts. `backlog_dep` (ULIDs) and `account_usage` (`account_id`, `window` such as `5h`) are fine.
- `AfterApply` runs once per apply *transaction*. When a page fails and is retried op by op, it runs once per op, so a materialiser must be idempotent and cheap for a single pk (slice 2).
- Before a slice makes a table sync, check every app trigger it fires for the guard. Today only `backlog_work_*` needed one.

**Slice 1 as built** (sync.md "Cat-owned state (slice 1)"): the six tables are owned rows, with `409 replica` on every write path, owner checks in the queue compare-and-set and startup scans, `BeforePut` displacement for the one-active-row indexes, the owner sweep for `work_item`/`task`, UI events for applied rows, and the synced `primary_node_id` setting in `GET /info` (`PUT /settings/primary-node`). What it means for later slices:
- `task.cwd` is redacted (worktree root → `''`, else `-`) rather than excluded, so verification works on a replica.
- A backlog claim for a replica Purrvisor is refused by `workAgent` today, before slice 2 touches claims.
- The `account_node` readers in `core` already filtered `node_id = self`; `storage.renameClaudeSessions` now skips redacted (`''`) homes.

**Slice 2 as built** (sync.md "Shared backlog and the claim log", migration `202701011600_backlog_claim`): `backlog_item` content LWW with the claim columns materialised, `backlog_dep` LWW, the `backlog_claim` log with the earliest-claim-wins resolution, loser handling and notification, the cycle rule, `lost_claims` / `dep_conflict`. Changes against the text above, and what later slices need to know:
- `backlog_item` gains a node-local `claim_head` (the head entry id): the triggers need the current head as the parent of the entry they append, and a local append always becomes the head, so the triggers set the claim columns themselves (no Go materialiser call from SQL). A test checks they agree with the materialiser.
- `backlog_claim` gains a node-local `lost` column (excluded): the materialiser marks this node's lost claims inside the apply transaction; the core handles them after the apply (the cancel of the loser's work item must be a normal local write, so it replicates). Handling is once per entry and also runs at start.
- The loser is notified by `Poke` (transcript + prompt) and a purr on the loser's own feed (feeds are per cat; there is no project feed).
- Received entries are checked (`checkClaimEntry`): owner = origin, hlc issued by the writer, no rewrite of an existing entry (this also shields the log from backlog item 01MB8QPGR4AEEPBWXS6KCVMY6W, the re-homing put), and a claim/release/done for a Purrvisor only from that Purrvisor's node. The last rule reads `agent.node_id` at apply time: **slice 7 must revisit it**, since after a handover a late op carrying an old claim would be checked against the new owner (use the handover table, rule 5).
- `AppendOnly` owned tables send no delete op (an entry goes with its item's cascade).
- A user's cancel that wins shows on the card as the status; a cancel that loses to a claim is listed in `lost_claims` with `kind: cancel` (added after slice 2).
- An item deleted on one node while another node claims it (added after slice 2, sync.md "Deleted while claimed"): the LWW delete wins; entries arriving for a tombstoned item are dropped, and the claimer's node cancels or unlinks its work item and tells the claimer (`backlog_claim_gone`). The claim check in `ClaimBacklog` no longer repeats the dependency condition in SQL (the transaction holds the database; `blocked` comes from `fillDeps`).

## Open questions for the user

1. **Which node does the MBP app talk to?** Recommendation: the app talks to **deneb directly** as its primary node, and falls back to the local MBP node (read-only replicas) when deneb is unreachable. Then every write is local to the cats' owner, and slice 6 (forwarding) is a nice-to-have. If the app must keep talking to the MBP node, slice 6 is required before the move, or every cat action from the UI gets `409 replica`.
2. **Move existing cats in place, or retire and respawn them on deneb?** Handover (slice 7) keeps ids, transcripts, queues, claims and assignments attached to the same cat. Respawning is possible today: the old cats' history stays readable as replicas. But queues, claims and open assignments would have to be recreated by hand. Recommendation: build slice 7 if Purrvisors with live queues should move. Respawn is enough if the move can wait until the queues drain.
3. **Claims during a partition**: is "both may claim, the earliest wins, the loser is told (queued item cancelled, active item unlinked)" acceptable? The alternative is a project home node that arbitrates every claim, which refuses claims while that node is unreachable.
4. **`task_output`**: keep it node-local (v1 proposal: the verdict syncs on `task`, the output does not), or sync the capped tail of finished tasks (for example the last 64 KiB) so a check's log can be read while its node is down?
5. **`event`**: confirm decision 5 (stays per node). It is a notification stream, and every fact in it is in synced tables.
6. **Deploy history on every node** (slice 4): wanted, or is deploy purely this machine's business?
