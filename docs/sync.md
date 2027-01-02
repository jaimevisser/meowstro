# State sync and failover

> **Implementation status:** stages 0 (two-node test harness, `/sync/status`), 1 (memory repo), 2 (oplog for the shared tables), 3 (owned cat data as read-only replicas, blobs, repo bundles) 4a (snapshots for late joiners) and 4b (Ed25519 node keys, sealed secrets) are implemented. Pairing is `POST /nodes {url, key}` (the peer's pairing key is stored as `auth_token`) on one node; its `/mesh/register` makes the peer create the node row for it too (no token, signed calls, the URL it sent), so both sides poll and pull each other (a node without a dialable URL is pulled once R3 lands); `core.pollPeers` keeps `last_seen_at` fresh and triggers pulls; peer routes (`/mesh/*`) accept the local token or the pairing key. No node key exchange yet; a Purrvisor runs on the node it was created on.

**Goal (user):** every node in the mesh holds all data, so a node going offline never makes data unavailable. Connected nodes converge on shared state; work survives a node going away.

## Principles

- **Pull, never push.** Every node pulls from every peer it can reach (cursor per peer). A peer needs no write access to another node's DB or repo; an offline node simply catches up when it (or the peer) returns. A cheap `POST /mesh/nudge` (no body) after a local write makes the peer pull now instead of at the next poll.
- **One writer per datum, or a deterministic merge.** Owned data has one writing node (no conflicts); shared data is per-column last-writer-wins on a hybrid logical clock; memory logs are conflict-free by file layout.
- **Idempotent and resumable.** Every apply is an upsert keyed by primary key; cursors advance only after the batch is committed; replaying any batch changes nothing.
- **Trust model:** a paired node is fully trusted (it already has the whole API via the pairing key). Sync adds no per-row ACL. Since stage 4b `/mesh/*` accepts signed node calls from registered peers only (the pairing key only on `/mesh/register`).
- **Routes (design, not built):** pulls, blobs, bundles and `/mesh/secrets` will go through one mesh transport that reaches a peer directly, over a reverse link (a node behind NAT dials out and is pulled through that link) or through a one-hop relay; the protocols below do not change, and "pull, never push" stays (a reverse link changes who dials, not who pulls). See [design/mesh-one-workspace.md](design/mesh-one-workspace.md).
- Plain SQLite, CGO-free, no CRDT extension. Sync runs on top of the existing `pollPeers` loop (5 s tick, `online` transition triggers an immediate full round).

## Data classes (what syncs how)

| Class | Tables / files | Writer | Strategy | Stage |
|---|---|---|---|---|
| Memory repo | `<data>/memory/**.md` (+ `knowledge_*` index, rebuilt locally) | node of the cat | git merge, append-only files | 1 |
| Shared, multi-writer | `project`, `canvas_item`, `canvas_edge`, `agent` (metadata cols), `agent_project`, `feed_item` (state/answer), `boop`, `git_credential` (no secret), `vault_secret` (no value), whitelisted `setting` keys | any node/UI | oplog, per-column LWW (HLC) | 2 |
| Owned, append-mostly | `session`, `message`, `turn_usage`, `cat_message`, `cat_message_cc`, `cat_pair`, `feed_attachment`, `project_replica` (no `repo_path`), `worktree` (no `path`), `agent` runtime cols (`status`, `context_tokens`, `ended_at` ...), a cat's `work_queue`, `work_item`, `assignment`, `assignment_review`, `task` (metadata), and `account_node` (login status, no `home_path`) | the agent's owner node (`agent.node_id`) | same oplog in *pointer* mode, apply only from the owner, no clock | 3 |
| Blobs | `attachment` by sha256 | owner | on-demand + background fetch | 3 |
| Shared backlog | `backlog_item` (content), `backlog_dep`, `backlog_claim` (the claim log, owned per entry) | any node; a claim on the claimer's node | LWW for content and edges; the claim status is materialised from the log on each node | slice 2 |
| Not synced | see stage 4; plan to sync issue sync and deploys: [design/sync-node-local-state.md](design/sync-node-local-state.md) | | | 4 |

## Table registry

What the oplog registry (`backend/internal/store/oplog.go`: `syncTables`, `syncExcluded`, `syncNotSynced`) syncs today. `TestSyncRegistryCoversSchema` forces a decision for every new table and column.

<!-- BEGIN GENERATED: sync-tables -->
<!-- Generated from the code by `cd backend && go run ./cmd/gendocs`: edit the code, not this section. -->

Synced (oplog registry, apply order):

| Table | Mode | Key | Notes |
|---|---|---|---|
| `project` | shared (LWW) | `id` | redacted: `upstream_url` |
| `canvas_item` | shared (LWW) | `id` |  |
| `canvas_edge` | shared (LWW) | `id` |  |
| `git_credential` | shared (LWW) | `id` |  |
| `vault_secret` | shared (LWW) | `id` |  |
| `setting` | shared (LWW) | `key` | rows: `setting.key IN ('general_context','attribution_email','agent_defaults','toy_defaults','primary_node_id')` |
| `provider_account` | shared (LWW) | `id` | not synced: `env` |
| `account_usage` | shared (LWW) | `account_id`, `window` |  |
| `mcp_server` | shared (LWW) | `name` | not synced: `env`, `headers`; redacted: `url` |
| `agent` | owned (pointer) | `id` | redacted: `settings` |
| `agent_project` | owned (pointer) | `agent_id`, `project_id` |  |
| `worktree` | owned (pointer) | `id` | redacted: `path` |
| `project_replica` | owned (pointer) | `project_id`, `node_id` | redacted: `repo_path` |
| `session` | owned (pointer) | `id` |  |
| `message` | owned (pointer) | `id` | not synced: `delivery`, `delivered_at`; history: `created_at` |
| `turn_usage` | owned (pointer) | `id` | history: `ts` |
| `cat_message` | owned (pointer) | `id` | history: `created_at` |
| `cat_message_cc` | owned (pointer) | `message_id`, `agent_id` |  |
| `cat_pair` | owned (pointer) | `a_id`, `b_id` |  |
| `feed_item` | owned (pointer) | `id` |  |
| `feed_attachment` | owned (pointer) | `feed_item_id`, `attachment_id` |  |
| `boop` | owned (pointer) | `id` |  |
| `attachment` | owned (pointer) | `id` | not synced: `data`, `blob_state` |
| `work_queue` | owned (pointer) | `agent_id` |  |
| `assignment` | owned (pointer) | `id` |  |
| `assignment_review` | owned (pointer) | `assignment_id`, `submission_seq`, `requirement_id` |  |
| `work_item` | owned (pointer) | `id` |  |
| `task` | owned (pointer) | `id` | not synced: `remote_seq`; redacted: `cwd`; history: `started_at` |
| `account_node` | owned (pointer) | `account_id`, `node_id` | redacted: `home_path` |
| `backlog_item` | shared (LWW) | `id` | not synced: `status`, `claimed_by`, `work_item_id`, `claimed_at`, `done_at`, `claim_head` |
| `backlog_dep` | shared (LWW) | `item_id`, `depends_on_id` |  |
| `backlog_claim` | owned (pointer) | `id` | not synced: `lost` |

Not synced:

| Table | Why |
|---|---|
| `account_secret` | secret: travels only as an envelope sealed to each node (4b) |
| `backlog_claim_gone` | local: this node's claims whose backlog item was deleted, until the claimer is told |
| `crdt_clock` | local: sync bookkeeping |
| `deploy` | local: a restart of this machine's app (owned in slice N3) |
| `deploy_request` | local: belongs to deploy (owned in slice N3) |
| `event` | local: per-node UI notification stream (decision 5) |
| `forward_request` | local: idempotency keys and audit trail of writes other nodes forwarded here (mesh F2) |
| `git_credential_secret` | secret: travels only as an envelope sealed to each node (4b) |
| `issue_link` | local: written by the poller (shared in slice N1) |
| `issue_sync` | local: the poller runs on the node that owns the project (shared in slice N1) |
| `job` | local: worker side of a placed task (the origin mirrors it into task) |
| `job_output` | local: worker side of a placed task (the origin mirrors it into task_output) |
| `knowledge_entry` | derived: index rebuilt from the memory repo |
| `node` | local: holds pairing keys (receivers create stubs) |
| `node_key` | local: pinned peer identities (4b) |
| `node_unpaired` | local: node ids the user removed here (no background re-pin) |
| `oplog` | local: sync bookkeeping |
| `oplog_horizon` | local: sync bookkeeping |
| `schema_migrations` | local: which migration files this node's binary applied |
| `secret_envelope` | secret: ciphertext sealed to one peer (4b) |
| `secret_version` | local: which sealed envelope versions this node has |
| `sync_ack` | local: sync bookkeeping |
| `sync_backfill` | local: sync bookkeeping |
| `sync_cursor` | local: sync bookkeeping |
| `sync_parked` | local: sync bookkeeping |
| `sync_peer` | local: sync bookkeeping |
| `sync_snapshot` | local: sync bookkeeping |
| `sync_state` | local: sync bookkeeping |
| `task_output` | local: high-volume live buffer read by cursor on the task's node |
| `vault_access` | local: the access log of the node the cat fetched on (owned in slice N4) |
| `vault_secret_value` | secret: sealed per node, travels only as a vault_secret envelope (4b) |
| `wakeup` | gone: replaced by boops |
<!-- END GENERATED -->

## Engine rules added for the node-local tables (slice 0)

Built for [design/sync-node-local-state.md](design/sync-node-local-state.md). Slice 1 (below) uses composite keys in owned mode; slice 2 uses composite keys in LWW mode (`backlog_dep`) and `AfterApply` (the claim materialiser).

- **Composite keys in LWW mode.** A shared table may set `PKCols`. The op's pk is the key columns joined with `/` (as in pointer mode), the insert op carries every key column, and the applier refuses (parks) an insert whose key columns do not join back to its pk or contain `/` (ULIDs and ids never do). An update that changes a key column is sent as a `del` of the old pk plus an `ins` of the new one (trigger `sync_<t>_k`); a key-only table (a set of edges) has no update trigger otherwise. Single-column tables keep exactly the triggers they had.
- **AfterApply hook.** `syncTable.AfterApply(ctx, conn, pks)` runs inside the apply transaction, once per applied page (an `ApplyOps` batch, a single-op retry or a parked retry, a snapshot page), after all of its ops and while `applying` is still 1, with the pks of that table the page changed (deduplicated; deleted rows included). A replayed page changes nothing and does not call it. An error rolls the page back like a failing op (it is then retried op by op and parked). It is how a node will rebuild local, derived columns from synced rows (the backlog claim materialiser).
- **App triggers.** Application triggers (not the generated `sync_*` ones) must not fire while the applier writes a peer's rows: the peer's own trigger already had its effect, and the rows are its history. Each carries `COALESCE((SELECT applying FROM sync_state),0)=0` in its `WHEN`. The `backlog_work_*` triggers got it in migration `202701011500_backlog_work_applying_guard`; `attachment_set_size` needs none (a replicated attachment arrives `remote`, which its `WHEN` excludes). A new app trigger on a table that syncs, or on a table another trigger touches from one, needs the guard.

## Cat-owned state (slice 1)

A cat's work queue (`work_queue`, `work_item`), its assignments (`assignment`, `assignment_review`), its background tasks (`task`, metadata only) and each node's account logins (`account_node`) are owned rows: the node that runs the cat (`agent.node_id`; for a review, its assignment's cat; for `account_node`, its `node_id`) is the only writer, every other node holds a read-only replica.

- **Replica writes are refused.** The API answers `409 replica` for writes under `/work/{id}`, `/tasks/{id}` and `/agents/{id}/...` of a replica cat; the core paths (`workAgent`, `OpenAssignment`, `AckAssignment`, review decisions) check the owner too, so a local Purrvisor's toys cannot write into a replica queue. `WorkItem.replica` and `Assignment.replica` say so to the UI.
- **Only the owner acts.** The dispatch compare-and-set (`ClaimWork`, `WorkTransition`) and the startup scans (`UndispatchedWork`, `AgentsWithReadyWork`, `RunningTasks`, `RemoteTasks`) carry `store.LocalAgentSQL`: the cat's `node_id` is this node (an unknown cat, or a node whose sync origin is not set yet, counts as local). A replica is never dispatched, redelivered, marked orphaned or escalated, even with a stale in-memory view.
- **Unique indexes the owner keeps.** A queue has one active item (`work_item_active`) and a cat one active assignment (`assignment_one_active`, plus `UNIQUE(agent_id, seq)`). Pointer mode keeps one op per row at its latest seq, so the owner's new active row can arrive before the op that moved the old one out. `syncTable.BeforePut` (run in the apply transaction before the upsert) lets the stale row step aside (`waiting` / `closed`) until its own op lands, and removes an assignment that holds the same `(agent_id, seq)` under another id (a reverted assignment whose seq was reused; its delete op is in the same stream).
- **Paths stay home.** `task.cwd` is sent as `''` when it is the cat's active worktree path (what verification matches a check run against; a replica's `checkRoot` is `''` too) and `-` otherwise; `account_node.home_path` is sent as `''`. `task.remote_seq` (the owner's read cursor into a placed task's job output) is excluded. `task_output` does not sync. Readers that walk homes skip `''`.
- **Late joiners.** `work_item` and `task` can be deleted without their cat, so the snapshot's owner sweep covers them (`Sweep`, matched through `agent.node_id`); `account_node` is swept by its owner column. `sync.history_days` applies to `task` (`started_at`).
- **Events.** Applied rows publish what the local write paths publish: `work.updated` (the queue, once per Purrvisor and page), `assignment.updated`, `task.updated` and `account.updated`. `store.Change.AgentID` names the cat (read before a delete).
- **App triggers.** Only `backlog_work_*` fire on these tables, guarded since slice 0.
- **Primary node.** The synced setting `primary_node_id` (`PUT /settings/primary-node`, shown in `GET /info`) names the node the app should talk to first.

## Shared backlog and the claim log (slice 2)

The backlog syncs: `backlog_item` content merges per column (LWW), `backlog_dep` is a key-only LWW set of edges, and a backlog item's claim status lives in an append-only **claim log**, `backlog_claim`, whose entries are owned rows (the node that wrote an entry owns it, so the log itself never conflicts). Migration `202701011600_backlog_claim`.

- **Local, materialised claim columns.** `backlog_item.status`, `claimed_by`, `work_item_id`, `claimed_at`, `done_at` (and the new `claim_head`) are in `syncExcluded`: every node computes them from the log (`store.materialiseClaims`). It runs in the apply transaction (the `AfterApply` of `backlog_item` and `backlog_claim`, so a page's entries and their item are seen together) and after every local append. It writes only those columns and emits no op.
- **Appending.** Every change of claim status appends an entry `{kind: claim|release|done|cancel|reopen, parent_id: the item's current head, agent_id, work_item_id, node_id, hlc: this node's clock, at}`. A claim (`ClaimBacklog`) and a user status (`PATCH status`, issue sync's cancel/reopen) append in Go; the `backlog_work_*` triggers append `done` (the claimed work item finished) or `release` (it was cancelled or deleted) in SQL. A local append always becomes the head (the head has no children), so the trigger writes the new head's columns itself; a test checks that this equals what the materialiser computes.
- **Resolution** (`store.ResolveClaims`, pure): from the roots (`parent_id` NULL), follow the child with the lowest `(hlc, node_id)` until there are no children; the last entry is the head. Its kind gives the status: claim = claimed by its agent, done = done (claimer kept from the claim it follows), cancel = cancelled, release/reopen/none = open. A release hangs off its own claim, so it can never overtake a later claim, and an entry on a losing branch never moves the head. The same set of entries gives the same head whatever order they arrived in; an entry whose parent has not arrived hangs off nothing until it does. **Earliest wins**, including a user's `cancel` against a claim from the same parent.
- **The loser.** The materialiser marks this node's claim entries that are off the winning path (`lost = 1`; node-local, excluded). Once off the path an entry never returns (siblings only accumulate). After an apply (and at start, `ResumeQueues`), the core handles each marked entry once (`HandleLostClaim`, then `lost = 2`): a `queued` or `saved` work item is cancelled **without the queue hold** and with `blocked_reason = "claim lost to <winner> on <node>"`, appending no release (the claim is already off the path); an `active` or `waiting` one is left alone and simply stops being linked (`WorkItem.backlog_id` reads `backlog_item.work_item_id`, which now names the winner), so finishing or cancelling it touches nothing. The claimer gets one notification and a purr on its feed. The winner is told nothing. `BacklogItem.lost_claims` lists every claim and every user's `cancel` off the path (`{kind: claim|cancel, agent_id, agent_name, node_id, at}`; a cancel has no agent), the same on every node. A lost cancel changes nothing else: nobody is told, the item keeps the status the path gives it.
- **Received entries are untrusted** (`checkClaimEntry`, a `BeforePut` whose `errNotOwner` parks the op as rejected): the entry's `node_id` must be the op's origin (the owner rule), its hlc must end in that node id, its kind must be known, it may not rewrite an existing entry (entries never change), and a `claim`, or the `release`/`done` of a claimer's work item, must come from the node that runs that Purrvisor (`agent.node_id`). An unknown Purrvisor is an ordinary error, retried once its agent row arrives. The user's `cancel`/`reopen`/`done` (no agent) may come from any node.
- **Append-only.** `AppendOnly` tables capture no delete op: an entry goes only by the cascade of its item, whose own (LWW) delete carries it. Otherwise deleting an item on one node would send deletes of entries other nodes own.
- **Dependency cycles.** Each node refuses a cycle against the edges it sees, but two nodes can close one concurrently. `fillDeps` takes a project's edges in `_born` order (the `crdt_clock` insert hlc of the edge, then the key) and ignores an edge that would close a cycle: it stays in `depends_on` but does not block, and every item on that cycle gets `dep_conflict: true`. No edge is deleted automatically. `NextBacklog` and the claim check use the same rule.
- **Writes stay where they belong.** A claim runs on the node of the claiming Purrvisor (`workAgent` answers `409 replica` otherwise, until forwarding in slice 6); content edits, moves, deps and user status changes work on any node.
- **Deleted while claimed** (decision: the delete wins, the claimer's node settles; migration `202701011700_backlog_claim_gone`). A `backlog_item` delete is LWW, and a tombstone beats every concurrent edit, so a delete is final on every node. Locally, a claimed item cannot be deleted (`DELETE /backlog/{id}` answers `409`, as before). That check only covers claims the deleting node has already seen. A claim made on another node before the delete reaches it is handled when the two meet:
  - *On the deleting node (and any node that has the tombstone)*, the claim entries arrive after their item is gone. The `backlog_claim` `AfterApply` drops an entry whose item is missing and has a `_deleted` clock, before the commit's deferred foreign key check, so the op is not parked. An entry whose item is missing *without* a tombstone (the item or its delete has not arrived) still fails and is retried from the parked list; once the tombstone is there, the retry drops it.
  - *On the claimer's node*, the delete arrives after the claim. The trigger `backlog_item_claim_gone` (`BEFORE DELETE`, so it sees the log before the cascade takes it; it fires for replicated and local deletes alike) records each of this node's claims on the item whose work item is still live and that was not already handled as lost, in the node-local `backlog_claim_gone`. After the apply (and after a local item or project delete, and at start) the core handles each row once, like a lost claim (`HandleGoneClaim`): a `queued`/`saved` work item is cancelled without the queue hold, with `blocked_reason = "backlog item deleted on <node>"` (the node in the item's tombstone hlc). An `active`/`waiting` one keeps running, linked to nothing (finishing it completes nothing; the `backlog_work_*` triggers find no item, so nothing is appended). The claimer gets one notification and a purr (`Backlog item deleted: <title>`).
  - Why not option (a), refusing the delete and turning it into a `cancel` entry: the deleting node has already removed the row and its tombstone wins LWW, so turning a replicated delete into a cancel would mean resurrecting the item on that node, which is a soft-delete column and a change to the LWW engine. Letting the delete win needs no engine change, and the only node with work to do is the one that owns the work item. A user who wants to keep the history cancels instead of deleting.
- **Seeding.** The migration seeds the log from the existing columns: a `claim` entry per claimed or done item with a claimer (`<item>-claim`), a `done` entry per done item (`<item>-done`, the claim's child when there is one) and a `cancel` root per cancelled item (`<item>-cancel`), with this node's id and hlcs built from `claimed_at` / `done_at` / `created_at`. `SyncInstall` gives entries written before the node knew its id (no origin, no self node) that id. The existing rows reach peers through the usual `sync_backfill` (e2e: `TestBacklogClaimLogSeededOnUpgrade` takes a node's database back to before the log, restarts it and pairs a new node).
- **Events.** Applied backlog rows publish `backlog.updated` once per project and page.

## Account usage (slice N2)

`account_usage` is shared LWW on `(account_id, window)`: quota belongs to the provider account, so any node that samples writes, and every node shows the newest sample (`GET /usage` is route class `shared`; the account switcher and balancing suggestions read the same rows).

- **A sample wins as a whole.** The table sets `syncTable.WholeRow`: an update op carries `used`, `quota`, `resets_at` and `sampled_at` even when only some changed, so two concurrent samples are never mixed.
- **Skip unchanged.** `PutUsage` writes nothing when `used`, `quota` and `resets_at` equal the stored values and the stored `sampled_at` is less than 5 minutes old (on the node's clock).
- **Deletes.** Deleting a window is an LWW delete; a later sample is a newer insert and brings it back. Deleting an account cascades to its windows. Nothing else removes windows today.
- **Events.** Applied rows publish `usage.updated` once per account and page.
- **Local.** The account-limit marker (`accounts.limited.<account>` setting) and the meter error (`GET /usage` `error`) stay per node. The per-turn cost fallback (no live meter) adds to the synced row, so turns on two nodes at once can lose an increment.

## Wire protocol shared by stages 2-4

Auth: signed node calls (`Authorization: Meowstro-Sig …`, stage 4b; the pairing key bearer was the pre-4b form). Signature v2 (mesh slice R1, built) adds the target node and a nonce, so a call is refused by any other node and cannot be replayed; v1 stays accepted from peers from before R1 while `mesh.accept_v1` is on ([api.md](api.md), [design/mesh-one-workspace.md](design/mesh-one-workspace.md#3-signatures-v2-and-sealing)). All routes are peer-only (`403` for OIDC users is not needed: they have the same rights). Base `/api/v1/mesh`. The routing and forwarding design adds `GET /mesh/ping`, `GET /mesh/routes`, `GET /mesh/link`, `GET /mesh/relay`, `GET /mesh/relay/in`, `POST /mesh/forward`, `GET /mesh/forward/stream`, `GET /mesh/events` and `POST /mesh/poke` (wire formats in that note).

| Endpoint | Purpose |
|---|---|
| `GET /mesh/cursors` | `{node_id, origins: {<origin_node>: {min_seq, max_seq}}, memory_head}`; `min_seq` = oldest op still kept (below it a peer must snapshot) |
| `GET /mesh/ops?origin=<node>&after=<seq>&limit=500&wait=25` | ops of that origin with `seq > after`, ascending, max 500 ops or 1 MiB per response; `wait` long-polls up to 25 s when empty. Returns `{ops: [...], next: <seq>, more: bool}` |
| `GET /mesh/blob/{sha256}` | attachment bytes (`404` if absent) |
| `GET /mesh/snapshot?table=<t>&after=<pk>&limit=500` | paged table scan for late joiners / resync (stage 4) |
| `POST /mesh/nudge` | "I have new data, pull me" (rate limited 1/s per peer) |
| `GET /mesh/memory/bundle?have=<sha,...>` | stage 1 |
| `GET /sync/status`, `POST /sync/run` | for the local UI (not peer-only): per peer last success, lag, error |

Op: `{origin, seq, hlc, table, pk, op: "put"|"del", cols: {col: value}|null}`; `cols` is the changed columns (lww mode) or `null` (pointer mode: the receiver fetches the row through `/mesh/snapshot?table=&after=<pk-1>&limit=1`, or the sender inlines it in the batch as `rows`, the default, to avoid round trips).

Cursors live in `sync_cursor(peer_id, origin, last_seq, updated_at)`: per **origin**, not per peer, so ops relay transitively (A-B-C chain works without A-C pairing; a node also serves ops of origins it has received). Dedup is by `(origin, seq)`; a node never re-appends a remote op to its own sequence.

## Stage 1: memory repo over git bundles

Why bundles instead of smart HTTP: needs only the `git` binary the node already uses (`git http-backend` is missing in minimal images), read-only for the peer, auth is the existing bearer.

- **Files** are already conflict-free by layout: logs are `<date>-<cat>.md`, one writer per cat (a cat lives on one node); manuals are whole files. Add `.gitattributes`: `*/log/*.md merge=union` and `general/log/*.md merge=union` (union keeps both sides' lines; both are append-only, so order is the only thing that can differ). Cat names are unique per node, not across nodes, so *every* new log file is named `<date>-<cat>-<node6>.md` (`node6` = last 6 chars of the node id): one writer per file by construction, including the user's own entries (no migration; old files stay valid). The union attribute is only a safety net for legacy files.
- **Pull** (per peer, on `online` transition, on nudge, else every 60 s): `GET /mesh/memory/head` = included in `/mesh/cursors`; if it differs from `refs/peers/<node>`: `GET /mesh/memory/bundle?have=<our refs/peers/<node> tip>` (peer runs `git bundle create - HEAD ^have`, or a full bundle when no `have`; max 32 MiB, else `413` and the pull fails with an error in the status; chunked pulls are not implemented, the repo is small), `git fetch <bundle> HEAD:refs/peers/<node>`.
- **Merge** under the existing `gitMu`: first `kCommitNow` (flush pending local writes), then `git merge --no-edit --allow-unrelated-histories refs/peers/<node>` (first sync joins two independent `git init` histories; seeded manuals must be byte-identical so add/add is clean, which holds when the seed is deterministic: fixed content, no timestamps). A real conflict can only be a manual edited on both sides: resolve with the newer commit time winning and save the loser as `manuals/.conflicts/<name>.<node>.md` (not indexed), log a feed note. Merge commit author `Meowstro`, message `sync: <peer>`.
- **Reindex**: `git diff --name-only <old HEAD> <new HEAD>`; for each changed log file reparse it and replace its `knowledge_entry` rows (`file` column) and `knowledge_fts`; changed manual: reindex/drop. Publish `knowledge.updated`. Full rescan stays as the repair path.
- **Push-equivalent**: `kFlush` (the existing 2 s debounce commit) ends with `POST /mesh/nudge` to every online peer.
- **Offline node returns:** it simply pulls (peer has `have` = our last known tip), merges; its own commits made while away are pulled by the others from it. History never rewritten, so a `have` always exists; if the peer's repo was recreated (no common commit) the unrelated-history merge handles it.
- **Limits:** bundle 32 MiB, one sync per peer at a time, 60 s timeout per call to the peer (answer body included; `peerCallTimeout`), memory repo `git gc --auto` weekly. A pull round has no deadline of its own: a long catch-up that keeps making progress page by page finishes in one round (applying a page is local work and is not timed); the round stops when the node closes, and `Manager.Close` waits for running rounds.
- **Failure modes:** peer mid-commit (bundle of HEAD is consistent); merge fails -> `git merge --abort`, keep `refs/peers`, error in `sync_peer.last_error`, retry with backoff (10 s ... 10 min); disk full -> same.
- **Migration 0018:** `sync_peer(node_id PK, memory_tip, memory_ok_at, ops_ok_at, last_error, updated_at)`.
- **UI:** Settings -> Cat Trees: per node "memory synced 12 s ago" / error; Knowledge page shows `node` (origin) per entry later (git author of the line is the owner; not needed in v1).
- **Tests (two in-process nodes):** helper `startNodes(t, n)` in `sync_e2e_test.go` (own data dir + DB + `httptest.Server` each, paired via `POST /nodes`; refactor the current single-node setup, 1 commit): (a) log on A appears in B's `GET /knowledge/logs` and search; (b) both write different cats concurrently -> both see both; (c) same-file append on both sides (union merge); (d) manual edited both sides -> winner + `.conflicts`; (e) B stopped (server closed), A writes 3 entries, B returns -> catches up; (f) first sync of two independently seeded repos.
- **Size:** ~5 commits (harness; `.gitattributes` + user-log file name + reindex-by-diff; bundle endpoint + pull loop; merge/conflict rules; status API + UI field).

## Stage 2: oplog + HLC for shared tables

- **Capture:** SQLite triggers, generated in Go at startup from a table/column registry (`syncSpec`: table, pk, mode lww/owned, excluded cols), so every existing write path and FK cascade is covered without touching call sites. Triggers append to `oplog(origin, seq, hlc, tbl, pk, op, cols)` in the same transaction; `UPDATE` triggers store only changed columns. A trigger guard `WHEN (SELECT applying FROM sync_state) = 0` silences them while applying remote ops. Triggers are regenerated when the registry hash (`setting sync_schema`) changes; a unit test fails if a column of a synced table is neither in the registry nor excluded (forces a decision on every new migration).
- **HLC:** `hlc = <13-digit wall ms>-<4-digit counter>-<node id>` as text (sorts correctly). Local clock = `max(now, last)`+counter; on receive `last = max(last, remote)`. Remote hlc more than 10 min ahead of now is quarantined (op skipped, warning on `/sync/status`, cursor not advanced) so a broken clock cannot win forever.
- **Apply (LWW, per column):** `crdt_clock(tbl, pk, col, hlc)`; a column applies iff `hlc > stored` (tie: higher node id). `put` of an unknown pk inserts. `del` writes a tombstone (`crdt_clock col='_deleted'`), wins over older puts, loses to a newer `put` (resurrect). Whole batch in one transaction with `PRAGMA defer_foreign_keys=ON`; rows whose parent is still missing stay in the batch (FK checked at commit); if the commit fails the batch is retried op by op and the failing op parked in `sync_parked` (shown in `/sync/status`) instead of blocking the cursor forever.
- **Why per-column:** a rename on node B and a status/context update by the owner on A both survive; whole-row LWW would revert one of them. Canvas note text is one column: concurrent edits of the same note lose one side (v1; a text CRDT is later).
- **Settings:** whitelist only (general context, attribution email, default account, ...); `node_id`, `node_name` of self, data location, pairing, `scratch_dir` and anything path-like are node-local.
- **Secrets in shared tables:** `mcp_server.env/headers`, `git_credential_secret`, `account_secret` are *not* in this stage (stage 4b).
- **Node rows:** `node` is not synced (it holds `auth_token`). Pairing on one node is enough: the node it paired with creates the row from `POST /mesh/register` (the URL the caller sent, no pairing key, signed calls; refused for a node id in `node_unpaired`, checked in the insert itself). Each node re-registers once per process start (v2-signed), so pairs made before this (the peer pinned the key but has no row and no `sync_peer`: deneb and the MBP) heal at the first poll after an upgrade. A node that listens on loopback or `0.0.0.0` only (the MBP, default `--listen 127.0.0.1:7777`) sends no URL: the peer stores its row without one and does not poll it, so its data is **pulled once R3 (reverse link) lands**; until then data flows only from the reachable node to it. The `sync_peer` row appears with the first pull.
- **Compaction:** ops of an origin are deleted once every known peer's cursor passed them and they are 7 days old; ops per `(tbl,pk,col)` older than the newest are droppable once all peers passed them. A peer silent for 30 days stops blocking compaction and will resnapshot (stage 4). `/mesh/cursors.min_seq` tells a returning peer it is behind the horizon.
- **Migration 0019:** `oplog`, `sync_state`, `crdt_clock`, `sync_cursor`, `sync_parked`; backfill: for every row of a synced table write a `put` op with hlc = now (bootstrap) so a node that existed before sync takes part (merged by LWW; ULID pks never collide; the same git upstream in two nodes' projects is offered as a merge, not auto-merged).
- **UI:** `sync.updated` WS event; status in Settings -> Cat Trees (`synced 3 s ago`, `N ops behind`, `needs resync`, parked count); canvas/feed update live through the existing `*.changed` events after apply (the apply publishes them).
- **Tests:** (a) project/canvas item created on A appears on B; (b) concurrent edit of two different columns of one agent merges, same column -> higher hlc wins, deterministic on both nodes; (c) delete vs concurrent edit; (d) replay of the same batch is a no-op; (e) B offline during 100 writes, returns, converges; (f) skew: op 1 h in the future is quarantined; (g) relay A->B->C with A, C unpaired; (h) trigger-registry drift test; (i) FK order: feed_item before its agent in one batch.
- **As built (deviations from the text above):**
  - *Registry:* `project`, `canvas_item`, `canvas_edge`, `git_credential` (no secret) and the settings `general_context`, `attribution_email`, `agent_defaults`, `toy_defaults`. `agent`, `agent_project`, `feed_item` and `boop` are **not** in stage 2: they point (FK) at `node`/`provider_account`/`agent` rows that only exist on a peer once stage 3 replicates the owner's agents, so their ops would just park. They move to stage 3 together with the agent replicas. Consequence for the UI: a project created on a peer shows up here (it is a shared row) without a `project_replica`, so no agent can work in it on this node until the repo is available (stage 3).
  - *Cursors* are per origin (`sync_cursor(origin, last_seq)`), not per `(peer, origin)`: an origin's seqs are contiguous, so any peer serving that origin continues it.
  - *Op shape:* `op` stays `put|del`; an extra `ins: true` marks a whole-row insert. A partial `put` of a row that does not exist is ignored; a `del` wins over every concurrent partial edit (a newer `ins` of the same pk resurrects). Both nodes end the same whatever the arrival order.
  - *HLC* is computed inside the capture triggers (SQL), so every write path is covered; the applier advances the local clock past every remote hlc it sees.
  - *Compaction:* own ops need every active peer's acknowledgement (the `after` of its `/mesh/ops` calls, `peer=` param) and 7 days; nothing is dropped while no peer is paired; received ops are dropped after 30 days; per-column "superseded" pruning and `crdt_clock` cleanup are not done yet.
  - *Not built:* `wait=` long-poll on `/mesh/ops` (the puller runs on nudge/online/60 s), the `sync_parked` retry only runs at the start of each pull round, a late joiner behind the compaction horizon is flagged `needs_resync` but can only be served by stage 4's snapshot, the migration's "same git upstream in two projects" merge offer.
- **Size:** ~7 commits (registry + trigger generator; HLC + clock; oplog tables + migration; `/mesh/ops` + cursors + puller; LWW applier + parking; compaction; status API/UI event).

## Stage 3 plan (agreed scope, 2026-12-18)

Replaces the table lists below where they differ. Same oplog engine as stage 2; two new row modes.

**Row modes**

| Mode | Tables | Writer / owner | Apply rule |
|---|---|---|---|
| lww (stage 2 engine) | `project`, `canvas_item`, `canvas_edge`, `git_credential`, `setting` (whitelist), **new: `provider_account`** (non-secret columns: provider, protocol, label, credential_kind, command, env, settings) | any node | per-column LWW; secrets stay out (`account_secret`, `account_node` are never synced) |
| owned (pointer mode) | `agent`, `agent_project`, `worktree` (no `path`), `project_replica` (no `repo_path`), `session`, `message`, `turn_usage`, `cat_message`, `cat_message_cc`, `cat_pair`, `feed_item`, `feed_attachment`, `boop`, `attachment` (metadata) | the node that owns the agent: `agent.node_id`; `worktree`/`project_replica`: the row's `node_id`; `attachment`: its origin | op carries `(tbl, pk)` only; the serving node inlines the current row; the receiver upserts, no clock; **rejected unless `op.origin` is the owner** (counted in `/sync/status`, parked as `rejected`) |
| node stub | `node` | none | never synced; when an op references a node id we do not know, the receiver inserts a stub row (`id`, name `node <id8>`, no url, no token) so the FKs hold; the name is refreshed from `/mesh/cursors.node_name` |
| not synced | `account_node`, `account_secret`, `account_usage` (synced since slice N2), `mcp_server`, `git_credential_secret`, `vault_secret_value`, `vault_access`, `task`, `task_output`, `event`, `knowledge_*`, `search_index` | | |

Why `provider_account` is shared: `agent.account_id` is a FK; a replica agent needs its account row to display "claude · personal". Only the logical, non-secret row syncs; whether a node can *use* the account is still `account_node` (local login).

**Owned-mode details**
- Capture: AFTER INSERT/UPDATE/DELETE triggers like stage 2 but `cols` is NULL; an older pending op for the same `(origin, tbl, pk)` is deleted when a newer one is written (the oplog keeps one op per row, so a chatty `agent.status` does not grow it).
- Serving: `OpsAfter` replaces a NULL-cols put with the current row (`cols`, `ins:true`; `worktree.path`, `project_replica.repo_path` blanked, `attachment.data` omitted and sent with its `size`); if the row is gone by then it sends the put with `cols: null` and the receiver ignores it (the `del` follows).
- Receive: ownership check (**Ownership of owned rows** below), node stub, upsert `ON CONFLICT DO UPDATE` (parent missing -> deferred FK -> parked and retried, like stage 2). `del` deletes the row (cascades). A later local-origin `crdt_clock` is not used for owned rows.
- Backfill: a new `sync_backfill(tbl)` table; every registry table not yet in it is backfilled once at startup (existing nodes only add the new tables).
- Local-only behaviour on replicas: the scheduler, boop firing, startup `reconcileInterrupted`, runners and the MCP server only ever touch `agent.node_id = self` rows.
- Read-only replicas: every API call that changes an agent owned elsewhere (`PATCH/DELETE /agents/{id}`, `messages`, `cancel`, `commit`, `merge`, `pr`, `terminal`, `project`, boops of that agent, feed `answer`/`dismiss`) answers `409 {code:"replica", owner_node, owner_name}`; `Agent` JSON gains `replica: bool` and `owner_node_status`.
- `sync.history_days` (setting, node-local, default 0 = all): the receiver skips `message`, `turn_usage` and `cat_message` rows older than that; the cursor still advances.

**Ownership of owned rows.** Incoming ops come from a peer and are untrusted: the ownership check fails closed (`checkOwner` in `store/oplog_owned.go`, run for every owned op, from `/mesh/ops` and from a snapshot alike, before `BeforePut` and the upsert).
- *Two owners are checked.* The owner of the row as this node holds it (a `put` or `del` of an existing pk: resolved from the stored row's owner column, e.g. `work_item.agent_id` -> `agent.node_id`), and for a `put` the owner the incoming row names (its owner column as sent). Both must be the op's origin. Checking only the incoming row would let a peer take over any row, even on the node that owns it, by sending it with an owner column that names itself (a `session` moved onto its own cat, an `agent` row with `node_id` = itself).
- *Outcomes.* A mismatch parks the op as **rejected** (kept in `sync_parked`, never retried): `X is not the owner of <tbl> <pk> (Y is)`, or `X cannot re-home <tbl> <pk>: Y owns it here`. A row with no owner (the owner column missing or empty) is rejected too. An owner that cannot be resolved yet (the cat's `agent` row has not arrived) writes nothing: the op is parked and retried, and judged by the same rule once the cat is known (a retry that rejects keeps the op parked as rejected). A `del` of a pk this node does not hold is a no-op.
- *The owner itself* may change a row's owner column only within what it owns (a work item moved between two of its own cats). Giving a row to another node with a plain put is rejected by every peer: a cross-node transfer of a row (work, an assignment) is a delete by the old owner plus a new row written by the new owner (through forwarding), not a re-home.
- *Re-homing* (a row changing owner node) has one explicit path: `syncTable.Rehome`, a hook called only when the stored owner differs from an origin that is also the owner the put names. No table sets it today, so every re-home is rejected. Cat move (slice M0 of [work-nodes.md](work-nodes.md#move-a-cat-between-nodes)) will set it on `agent` only: accept the put when its `epoch` is higher than the stored one and an `agent_handover(agent_id, epoch, from_node = stored owner, to_node = origin)` row, written by the old owner, is stored or in the same batch (reclaim: the reclaiming node's own handover row, by the user's explicit action). Child rows never re-home: their owner resolves through `agent.node_id`, so they follow the cat once its row moves; late ops from the old owner are handled by the `from_seq` rule of [sync-node-local §2](design/sync-node-local-state.md#2-cat-handover-a-cat-moves-between-nodes), which extends this check rather than `Rehome`.
- *Gap (not handled yet):* `attachment` has no owner column (the origin of each op owns the row), so a peer can still overwrite an existing attachment's metadata, `sha256` included, under a pk it knows. A fix needs a recorded owner (or an immutability rule) for attachments.
- Tests: `TestOwnedRejectsHostileRehomePut`, `TestOwnedRejectsHostileDelete`, `TestOwnedTrueOwnerPutStillApplies`, `TestOwnedUnknownOwnerFailsClosed` (`store/oplog_rehome_test.go`).

**Migration bookkeeping.** `schema_migrations` (data-model.md "Migrations") is in `syncNotSynced`: which migration files ran is a fact about this node's binary and database, not shared state; each node applies the same files itself.

**Message delivery.** Migration 0036 adds `message.delivery` and `message.delivered_at`, the node-local delivery state of a queued cat message (queued, turn, mid_turn, dropped; data-model.md "message delivery"). They are in `syncExcluded`: a replica's copy of the row keeps the defaults (untracked), because only the node that runs the cat knows its in-memory queue.

**Blobs.** Migration 0020 adds `attachment.size` and `attachment.blob_state` (`local|remote`). A replicated attachment arrives as `remote` with an empty `data`. `GET /mesh/blob/{sha256}` serves the bytes of any attachment with that sha that is `local`. Fetching: lazily on `GET /attachments/{id}` and by a background fetcher (<= 2 in parallel, files over 25 MiB only when viewed) that asks the online peers in turn; the bytes are verified against `sha256` before the row becomes `local`.

**Project repos.** Project rows already sync (stage 2); a node that has no `project_replica` of its own for a project **clones it from a peer**:
- `GET /mesh/repo/{project_id}/bundle?have=<sha,...>` (peer-only): streams `git bundle create - --branches --tags` of the serving node's bare replica minus what `have` already holds (204 if nothing new, 404 if it has no replica).
- The puller, after each ops round, looks for projects without a local replica and for a peer whose `project_replica` row exists: creates `repos/<dirname>.git` (same folder-name rule as `CreateProject`), fetches the bundle into `refs/heads/*`, sets `remote origin` when the project has an upstream URL (so push/`SyncProject` keep working with the node's own credentials), records `project_replica(project, self, repo_path, is_origin=0)`; that row then replicates to the others.
- Refresh (existing replicas of projects without an upstream): fetched into `refs/meowstro/peer/<node8>/*` and local branches are only fast-forwarded (never forced); diverged branches are left alone and listed in `/sync/status.repos`. Projects with an upstream keep using `SyncProject` (git fetch from the upstream).
- Worktrees stay node-local; checkpoints (`refs/meowstro/wip/<agent>`) are stage 5/failover and not part of this stage.

**As built (deviations from this plan):**
- *Gaps are normal.* Pointer-mode ops replace older ones of the same row, so an origin's seqs have holes; the compaction horizon is stored in `oplog_horizon` and `min_seq` = horizon + 1 (stage 2's "min stored seq" would have flagged every hole as needing a snapshot).
- *Batch order.* A batch is applied parents first (registry order; deletes last, children first): the ownership check of a message needs its session, and a pointer op moves to the end of the sequence whenever its row changes. A parent from another origin that arrives later parks the child; `RetryParked` runs again at the end of each pull.
- *Secrets (decision 6).* `provider_account.env` never syncs (excluded); `project.upstream_url` loses userinfo and query on send and on receive. A replica cat is never run, resumed, poked or reconciled by this node (`Send`/`Poke`/`enqueue`/`runTurn`/`reconcileInterrupted` check `agent.node_id`). Tests: `TestSyncStripsSecretsFromSharedRows`, `TestOwnedCatHistoryReplicatesAndIsReadOnly`.
- *Scratch path.* `agent.settings.scratch_dir` is removed from the replicated settings (node-local path).
- *Stub nodes* have no URL and are not listed as sync peers.
- *Repo replicas.* Clone from the first online peer whose `project_replica` row exists; `remote origin` is added when the project has an upstream URL. Refresh is only for projects without an upstream (`upstream_kind none`); others keep `SyncProject`. Diverged branches are listed in `/sync/status.repos`.
- *Not built:* the background blob fetcher has no token bucket (max 2 parallel, 25 MiB cap, 40 per round), no rate limit on backfill, no `POST /mesh/forward`, no `/mesh/spawn`, no owner-side nudge on blob arrival; `agent_project` ordering (`pos`) is replicated but a replica never uses it for work; `GET /agents/{id}/changes|diff` of a replica answer 400.

**Not in this stage:** forwarding a write to the owner (`POST /mesh/forward`), failover/leases, snapshot/late join (stage 4), sealed secrets (4b). `event` and `task*` stay per node (`account_usage` too, until [slice N2](#account-usage-slice-n2)).

**Commits:** (1) this plan; (2) contract (`api.md`, `data-model.md`) + migration 0020; (3) pointer mode in the store + ownership + stubs + tests; (4) serving/pulling wiring, node-local guards, replica 409s; (5) blobs; (6) repo bundles; (7) e2e + handoff.

## Stage 3: owned append-mostly data and blobs (original design)

- Same oplog in **pointer mode**: triggers on `session`, `message`, `turn_usage`, `cat_message*`, `cat_pair`, `feed_attachment`, `project_replica`, `worktree`, runtime columns of `agent` log only `(tbl, pk, put)`; the sender inlines the current row (so an updated `session.ended_at` is re-sent, an immutable `message` is sent once; no payload duplication in `oplog`, ~80 bytes per op).
- **Ownership rule:** apply a pointer-mode op only if its `origin` equals the owner of the agent the row belongs to (`agent.node_id`; for `project_replica`/`worktree` the row's `node_id`). Otherwise reject (counted in status). Applied as `INSERT ... ON CONFLICT DO UPDATE` (no clock). Replicas are **read-only**: the API refuses write calls (`409 replica`, `owner_node` in the error) on agents owned elsewhere, except those the owner can be asked to do (see `POST /mesh/spawn`, later); `agent.node_id` + a new `replica: true` flag in the API drive the UI.
- **Not replicated:** `event` (per-node UI stream and audit; ids are node-local autoincrements; **open question**), `task`/`task_output` (terminal buffers, node-local), `message.delta` (transient), `account_usage` (synced since [slice N2](#account-usage-slice-n2)).
- **message.seq** is per owner; replicas keep the owner's `(session_id, seq)`. Ownership never moves under a live session (failover starts a *new* session on the new owner, see below), so no seq collision.
- **Blobs:** `attachment(sha256, mime, bytes)` rows are owned-mode metadata; a replica row with `blob_state = 'remote'` has no bytes until fetched: lazily on first view (`GET /mesh/blob/{sha}` from the owner, or any peer that has it) plus a background fetcher (max 2 parallel, 8 MiB each, skip > 25 MiB until viewed). Verified by sha256 before insert. Migration 0020 adds `attachment.blob_state` (`local|remote`).
- **Volume and limits:** messages store tool results capped at 8000 chars, so a heavy day is a few MB. Backfill rate limit 2 MiB/s per peer (token bucket), batches 1 MiB / 500 ops, per-peer concurrency 1. `turn_usage` keeps its 90-day prune locally and independently (pruning does not emit `del` ops: pruning is a local retention decision; replicas that never saw old rows do not fetch them below the retention horizon). Setting `sync.history_days` (default 0 = everything) lets a small node (laptop) skip older transcripts.
- **Failure modes:** parent agent not replicated yet (stage 2 op later in the same round) -> FK deferred, parked and retried next round; blob peer offline -> row stays `remote`, UI shows "image not available (owner offline)"; owner deleted agent -> stage-2 tombstone cascades locally.
- **UI:** agent list shows an owner node badge on replicas (`lab-box`, greyed + "owner offline" when `node.status` is offline, transcript still readable); per-agent "replicated up to <time>"; Settings sync card shows messages/blobs pending.
- **Tests:** (a) a Fake-provider turn on A appears in B's transcript with identical ids/seq; (b) B refuses a message POST on A's agent (`409`); (c) B rejects a forged op from C for A's agent (ownership rule); (d) A stopped mid-session, B still serves the full transcript; (e) blob lazy fetch + sha mismatch rejected; (f) replay no-op; (g) `history_days` honoured.
- **Size:** ~5 commits (pointer mode + ownership rule + read-only guards; attachments/blob fetcher + migration; limits/token bucket/`history_days`; API `replica` flag + handoff note; UI work is the frontend's).

## Stage 4: not synced, and late joiners

**Never synced:** account homes / provider logins (`account_node`), worktree and repo contents (git moves those: mesh remotes + `refs/meowstro/wip/<agent>` checkpoints, below), `node.key`, pairing key, local token, `node` rows with `auth_token`, `task`/`task_output`, `local-model.pid`, `event`, `setting` outside the whitelist, `knowledge_*` (rebuilt from files), `search_index` (rebuilt after apply).

**Secrets (4b, needs the Ed25519 exchange first):** `account_secret`, `git_credential_secret`, `mcp_server` env/headers sync **only as ciphertext sealed to the receiving node's public key** (X25519 derived from its Ed25519 identity; the sender opens with its `node.key`, re-seals per peer). A peer never gets plaintext in the oplog; a node without the secret cannot use the credential (already today's behaviour). Until 4b the user re-enters tokens per node.

**Late joiner / node returning beyond the compaction horizon:**
1. Pair (`POST /nodes`). `GET /mesh/cursors` from the peer; if for an origin `last_seq < min_seq` (or no cursor) -> snapshot.
2. Record the peer's `max_seq` per origin **first**, then page `GET /mesh/snapshot?table=&after=<pk>&limit=500` over every synced table in FK order (projects, agents, sessions, messages, ...), applying rows as `put` ops with the snapshot-time hlc of their clocks (the response carries `crdt_clock` per row so LWW stays correct).
3. Set `sync_cursor` to the recorded `max_seq` and continue with ops; ops that raced the scan are idempotent (LWW/upsert).
4. Memory repo: a full bundle; blobs: lazy.
A snapshot is resumable (`sync_snapshot(peer, table, last_pk)`) and runs under the backfill rate limit. Estimated first sync of a year of heavy use: tens to a few hundred MB; the UI shows a progress bar per table.

**As built (4a):** see `GET /mesh/snapshot` in [api.md](api.md). Deviations: no per-row `crdt_clock` objects but a `clocks` map per row (one insert at `_born` plus one partial put per later column clock, through the normal LWW code); tombstones are a separate pseudo table `_tombstone`; the scan runs inside the normal pull round (a pull timeout just resumes it next round) and needs no rate limit yet; deletes of owned rows are only reconciled for `agent`, `worktree` and `project_replica` (swept by owner; children cascade); no UI progress bar (`ops.needs_resync` is true only while a snapshot fails). Snapshots carry no secrets: the rows are the redacted ones `/mesh/ops` sends.

**Standalone -> connected:** a node that ran alone has only its own rows; ids are ULIDs, so first connect just exchanges everything (bootstrap `put` ops from migration 0019, then snapshot both ways). Projects with the same upstream URL on both nodes are *offered* for merge (one project, two `project_replica` rows); never merged automatically.

**Size:** ~5 commits (snapshot endpoint + resumable client; horizon detection + compaction interplay; 4b key exchange + sealed secret sync; joiner tests; docs/UI progress).

## Stage 4b plan (approved, built)

**As built (deviations from the plan below):** no `/mesh/secrets/have` and no `after` cursor: `GET /mesh/secrets` returns every envelope for the caller, sealed on demand (any node holding plaintext, including one that received it, can seal; the holder must be online). Node keys live in table `node_key`, not in `node` columns; identity file is `<data>/node-identity`. Envelopes are deduped by `secret_version`. Decisions (a) TOFU, (b) rotation = re-pair, (c) `mcp_server` shared LWW table are as approved. Caveats: a v1 signed call can be replayed within its 5-minute window (mesh calls are idempotent reads; signature v2, mesh slice R1, closes this for peers that both run it); `mcp_server.args`/`command` sync verbatim; an unpaired node keeps what it already opened, so rotate secrets and unpair on every node. Tests: `nodekeys_e2e_test.go`, `secrets_e2e_test.go` (A-B-C plaintext-marker test covers every `/mesh/*` route).


Goal: secrets sync **only as ciphertext sealed to each receiving node's key**; nothing plaintext in any `/mesh/*` response, the oplog or a peer's DB. Today `node.key` (AES-GCM, never leaves the node) encrypts `account_secret` / `git_credential_secret` rows per holder node (`node_id` = holder); that stays the at-rest format. 4b adds identity + an envelope transport.

**1. Node identity.** On first start each node generates an Ed25519 keypair `<state>/node-identity` (0600, separate from `node.key` and the pairing key); public key in `GET /info` (`node_pubkey`, base64) and stored per peer in `node.pubkey`. The X25519 key for sealing is derived from the same seed (`ed25519 -> curve25519`, as in libsodium `crypto_sign_ed25519_pk_to_curve25519`; Go: `filippo.io/edwards25519`, or `golang.org/x/crypto` if already vendored; otherwise a second independent X25519 key published next to the Ed25519 one, signed by it: simpler, no conversion, chosen).

**2. Key exchange at pairing.** `POST /nodes {url, key}` (pairing key authenticates, as today) then, over that authenticated call, each side `POST /mesh/register {node_id, name, ed25519_pub, x25519_pub, sig}` where `sig` signs `"meowstro-register\0"+node_id+pubkeys` with the Ed25519 key (proves possession). Trust-on-first-use: the pairing key is the introduction, the first keys seen are **pinned** in `node.pubkey`/`node.sealkey`. A later different key for the same node id is refused (`409 key_changed`, shown in Settings -> Cat Trees with the fingerprint); the user re-pairs (remove + add) to accept it. Rotation = new identity + re-pair (rare; no automatic rotation). Relayed/stub nodes (no URL) have no key and never receive secrets.
After registration, node-to-node calls are signed (`Authorization: Meowstro-Sig node=<id>, ts=<ms>, sig=<ed25519 over method|path|sha256(body)|ts>`, 5 min skew window, replay not an issue for idempotent GETs/pulls); `/mesh/*` then accepts signed calls only from registered peers (pairing key accepted only on `/mesh/register`, `GET /info`). This also lets the pairing key be rotated/disabled afterwards, closing the "Upgrade" item in [auth.md](auth.md).

**3. Sealing.** `seal(plaintext, recipient_x25519_pub)` = X25519 ephemeral key + HKDF + XChaCha20-Poly1305 (or AES-GCM; stdlib `crypto/ecdh` + `crypto/aes`, no new deps), associated data = `kind|owner_id|recipient_node|version` so an envelope cannot be replayed onto another row or node. Only the holder of the recipient's X25519 private key can open it; the sender needs the recipient's pinned public key and the plaintext (it opens its own at-rest copy with `node.key`).

**4. Where the ciphertext lives.** A new table `secret_envelope(kind, owner_id, env_name, recipient_node, sender_node, version, ciphertext, updated_at)` PK `(kind, owner_id, env_name, recipient_node)`, **not** the oplog and not `account_secret`: envelopes are per recipient (the oplog would broadcast every envelope to every node and relay it through third nodes), and the oplog is compacted/relayed, which is the wrong lifetime for a secret. `kind` = `account_secret|git_credential_secret|mcp_server|account_env`; `version` = hlc of the secret's last change (the plaintext's logical row stays LWW-less: highest version wins). A new `GET /mesh/secrets?for=<recipient>&after=<cursor>` serves **only envelopes where recipient_node = the authenticated caller**; the receiver opens them with its X25519 key, re-encrypts with its own `node.key` into the existing tables (`account_secret`, `git_credential_secret`) and drops the envelope (it keeps no copy). Relay: a node never forwards envelopes it opened or holds for someone else.
Which rows: `account_secret` and `git_credential_secret` (by id of the owning shared row, which already syncs), `mcp_server` (new shared table `mcp_server` in the oplog with `env`/`headers` **excluded**, those two columns travel as `mcp_server` envelopes), `provider_account.env` (excluded from the oplog today; envelope kind `account_env`). Accounts' provider *logins* (`account_node`, home dirs) still never sync.

**5. Late / new node and re-sealing.** A node can only seal what it holds in plaintext. When node C is registered (or comes back with a new pinned key), each online peer that holds a secret enqueues envelopes for C at the next pull round (`secret_envelope` rows for recipient C; idempotent, same version = no-op). If the only holder is offline, C gets the secret when that node returns (its pull round notices C lacks version >= its own: `GET /mesh/secrets/have?for=C` lists `(kind, owner_id, env_name, version)` without values). A secret entered on node A after C joined is sealed to every registered peer at write time (in the same transaction as the at-rest write; offline recipients pick it up from `GET /mesh/secrets`). A secret nobody currently holds online simply waits; nothing is ever sent unsealed or to an unregistered node.

**6. Revocation / what a node never gets.** Removing a peer (`DELETE /nodes/{id}`) deletes its pinned key, all pending `secret_envelope` rows for it, and its signed calls are refused from then on; the removal is final until the user pairs the node again by hand (`node_unpaired`, see [auth.md](auth.md)). Honest limit: it keeps whatever it already opened, so removing a compromised node also means rotating the secrets (UI: "rotate" = re-enter token; envelopes are re-sealed to the remaining nodes with a higher version; a new *rotate secrets* hint in the unpair confirmation). Never sent to: unregistered/pairing-key-only peers, relay stubs, an id whose pinned key changed, a node whose `/mesh/secrets` call is unsigned. Never synced at all: `node.key`, `node-identity` private keys, pairing key, local token, `account_node` login homes.

**7. Commits (each gated).**
1. Identity: keypair generation + `/info.node_pubkey`, `node.pubkey/sealkey` columns (migration 0022), fingerprint helper. Tests: stable across restarts, 0600.
2. `seal`/`open` package `internal/seal` + tests (round trip, wrong recipient, tampered AD/ciphertext, replay onto another row fails).
3. `POST /mesh/register` + TOFU pinning + `409 key_changed` + status in `/sync/status` and Settings line (handoff note for the frontend). Tests: two nodes pin; a third node impersonating a node id with a new key is refused.
4. Signed node calls: signer/verifier middleware, `/mesh/*` accepts signed calls from registered peers (pairing key only for register/info); pairing key rotation no longer breaks existing pairs. Tests: bad sig, skew, unregistered caller, old pairing key still works for existing pair.
5. `secret_envelope` (migration 0023) + enqueue on secret write and on peer registration + `GET /mesh/secrets` + receive/open/store; `mcp_server` into the oplog without `env`/`headers`; `provider_account.env` as envelope. Tests: A's token usable on B after sync; late joiner C gets it from A; offline holder; same version replay no-op; recipient filter.
6. Revocation: unpair drops key + envelopes; rotate re-seals. Tests: removed node gets 401 and no envelopes; rotation reaches remaining nodes only.
7. Docs/handoff: `api.md`, `data-model.md`, `auth.md` (Upgrade section becomes "as built"), roadmap, `docs/handoff/backend-to-frontend-node-keys.md` (fingerprint, `key_changed` state, unpair/rotate wording).

**Required test (commit 5, kept in the e2e suite afterwards):** with secrets present on A (account token, git credential token, MCP env, account env, all with a recognizable marker), drive a full A-B-C sync (pair, snapshot, ops, secrets) while recording **every response body of every `/mesh/*` route** on every node (a test middleware/recorder around the `httptest` servers) and assert the markers never appear in plaintext (also not base64 of the plaintext), that every `secret_envelope` body is addressed to the caller, and that B's and C's DBs contain no marker outside the `node.key`-encrypted tables.

**Open decisions for the lead:** (a) TOFU with the pairing key as introduction is assumed sufficient (no out-of-band fingerprint compare in v1; the fingerprint is shown in the UI for those who want it); (b) rotation of a node identity = re-pair; (c) `mcp_server` joins sync in 4b (needed for its secrets to matter) as a shared LWW table without env/headers.

## Open questions (need the user's decision)

1. **Does a Purrvisor's session move?** Default proposal: no. Purrvisors stay on the always-on lab node (as decided); other nodes hold a read-only replica. Failover (below) would start a *new* session seeded from the replicated transcript, never continue the old one.
2. **Who owns writes on a replica?** *Answered (user, 2027-01-01; design in [design/mesh-one-workspace.md](design/mesh-one-workspace.md#4-forwarding)):* the owner node only. A replica's UI actions are forwarded to the owner through `POST /mesh/forward`; when the owner has no route the action is refused (`409 replica`, `owner_offline: true`, with the reason), **never queued**. Only node-originated messages (pokes, a kitten's report to a Purrvisor elsewhere) use a durable, visible outbox.
3. **Full history on every node?** Laptop disk vs "all nodes hold all data": default everything; `sync.history_days` per node and per-node opt-out of blobs. OK?
4. **Retention/deletion:** do deletes and pruning (90-day `turn_usage`, archived agents, project delete) propagate (current proposal: project/agent deletes yes via tombstones; pruning no)? Is a right-to-forget needed (delete everywhere, even offline peers on return)?
5. **`event` table:** replicate for a mesh-wide audit trail (new ids, `origin` column, +1 commit) or keep per-node?
6. **Secrets:** accept sealed-ciphertext sync of tokens (stage 4b), or never sync secrets and re-enter per node?
7. **Trust:** is "paired = fully trusted, can write any shared row and (as owner) its own agents' rows" acceptable, or do we want per-node read-only peers (a node that only receives)?
8. **Topology:** require full-mesh pairing, or allow chains with relay (designed for relay; discovery of unpaired nodes is manual)?
9. **Two-node failover** has no quorum (opt-in per agent with fencing epochs, unchanged below): still wanted after sync lands, or drop it?
10. **Same-note concurrent edit:** LWW per note is fine for v1?

## Decisions (lead, 2026-12-18; open ones go to the user)

Defaults taken so the stages can start; change any of them in this file when the user decides otherwise.

| # | Decision |
|---|---|
| 1 | A Purrvisor's session does not move between nodes. Other nodes hold a read-only replica; failover starts a new session seeded from the transcript. |
| 2 | v1 refused writes on a replica with `409 replica` (+ `owner_node`). Since mesh slice F2 writes on a replica cat are forwarded to the owner (`POST /mesh/forward`, [api.md](api.md#forwarded-writes)), without a queue for user writes; the other classes follow in [design/mesh-one-workspace.md](design/mesh-one-workspace.md) slices F3-F6. |
| 3 | Every node holds all history by default; `sync.history_days` and a blob opt-out are per-node settings for small nodes. |
| 4 | Project/agent deletes propagate (tombstones); pruning does not. No right-to-forget in v1. |
| 5 | `event` stays per node in v1. |
| 6 | **Decided by the user (2026-12-18):** secrets sync only as ciphertext sealed to each receiving node's key (stage 4b, after the Ed25519 key exchange). Until 4b ships, no secret syncs. |
| 7 | A paired node is fully trusted in v1. |
| 8 | Chains with relay are fine; no auto-discovery of unpaired nodes. (Op relay through chains stays; routing adds direct, reverse and relayed routes between nodes. Introducing unpaired nodes through a shared peer, with mesh-wide revocation, was decided by the user on 2027-01-01 (decision 1 of [design/mesh-one-workspace.md](design/mesh-one-workspace.md#decisions-user-2027-01-01), slice R5).) |
| 9 | Opt-in two-node failover stays as designed; revisit after stage 3. |
| 10 | Last-writer-wins per canvas note is fine for v1. |

## Staging summary

| Stage | Ships | Needs | Commits | Two-node test |
|---|---|---|---|---|
| 0 | `startNodes` harness, `GET /sync/status` skeleton | - | 2 | pair + status |
| 1 | memory repo sync | 0 | ~5 | logs/manuals converge, offline return |
| 2 | oplog + HLC LWW, shared tables | 0 | ~7 | concurrent edits, relay, skew |
| 3 | owned data, blobs, replicas read-only | 2 | ~5 | transcript on B, owner offline |
| 4 | snapshot/late join, compaction horizon, (4b secrets) | 2, 3 | ~5 | third node joins late |

Stages 1 and 2 are independent and can be built in parallel; roadmap M3's "oplog sync" line becomes stages 2-4.

## Agent ownership, leases and failover

- Each agent has `owner_node`, `epoch` (fencing counter) and a lease the owner renews while connected.
- **Decision: Purrvisors are hosted on the always-on homelab node.** They keep running while the Mac sleeps and spawn agents on any connected node (including the Mac when it is up). The Mac is for agents that need local resources. Because Purrvisors never live on a laptop, Purrvisor failover is not needed; failover applies to ordinary agents only. A Mac-only setup (no homelab) can still host Purrvisors locally.
- If the owner is unreachable past the lease TTL and the agent has `failover = true`, another node that (a) holds a ready login for its account and (b) holds a replica of the project claims it: `epoch += 1`, resumes the session, continues. When the original node returns it sees the higher epoch, stops its copy and syncs back (**fencing**). With only two nodes there is no quorum, so failover is opt-in per agent and always visible in the feed ("Whiskers moved to lab-box").
- **Resuming on a new node**: the normalized transcript is replicated, but a provider's native session state (e.g. Claude's session file) lives in the account home. Order of preference: (1) replicate the provider session file as part of the session (Claude: small JSONL), resume natively; (2) otherwise start a fresh session seeded with the transcript summary + last N turns. Adapter declares which it supports.
- **Work in flight**: worktrees are node-local, so agents **checkpoint**: periodic WIP commits to `refs/meowstro/wip/<agent>` pushed to a peer replica (`mesh` remote). A failover agent starts its worktree from the latest checkpoint; uncommitted changes since then are lost (documented, and the checkpoint interval is configurable).
- **Planned move** (both nodes up, no failover): [work-nodes.md](work-nodes.md#move-a-cat-between-nodes) (design).
- A sleeping laptop is just "offline": the lab node keeps its own Purrvisors and agents running. Other nodes pull the laptop's data again when it returns (through its reverse link when it is behind NAT, once routing ships).

## UI implication

*Superseded (design, not built): [design/mesh-one-workspace.md](design/mesh-one-workspace.md).* The app talks to **one** node, its entry node (the local node on the Mac). Reads come from that node's replicas; writes to resources another node owns are forwarded to the owner along the best route (direct, reverse link, or one relay hop); transient events and terminals of remote cats are relayed through the entry node. When an owner has no route its agents show an *unreachable* badge (transcripts still readable) and writes are refused with the reason, never queued; *moved* if failed over. Each peer shows its route in Cat Trees (direct, relayed via X, unreachable).

**Until then** (built): the Mac app talks to the node named by the synced setting `primary_node_id` directly (URL and key from `GET /nodes/{id}/credential`) and falls back to the local node, where cats owned elsewhere are read-only (`409 replica`). The "Log in on: <node>" wizard uses the same credential route. Both stay until slice F5 is installed on the user's app and are removed one release later. The earlier plan of an app that connects to several nodes and merges their views is dropped.

## Vault secrets (credential vault)

`vault_secret` (id, project_id, name, description, expose, mode, kittens, timestamps) is a shared LWW table in the registry; it carries no value. The access log `vault_access` stays on the node where the cat fetched (not synced). The id is derived from (scope, name) and the name is immutable: concurrent creates of one name on two unpaired/offline nodes are the same row, so the unique `(scope, name)` index never makes an op fail to apply; description/expose merge per column. Delete then re-create (on any node) reuses the id: the re-create is an insert newer than the tombstone, which the applier honours (a delete wins only over older edits), so the secret comes back everywhere. Both nodes may hold a different value after a concurrent create; the envelope with the higher version (write time) replaces the other, so they converge on the later write (an exact-millisecond tie keeps each node's own until the next rotation). `vault_secret_value` is node-local (sealed with `node.key`, never in the oplog or a snapshot). The value travels as a 4b `secret_envelope` of kind `vault_secret` (owner = secret id, env_name empty), sealed to each paired node, applied only when the `vault_secret` row has arrived (else deferred, like `git_credential_secret`). Deleting the secret drops the value and the envelopes; a peer that already opened a value keeps it until the delete syncs (rotate = replace the value). Placed tasks run on a worker without vault secrets.
