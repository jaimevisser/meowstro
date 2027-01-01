# Architecture

## Overview

```
 Flutter app ──HTTP/WS──► Node A (Mac, menu-bar app) ◄──mesh (HTTP/WS)──► Node B (lab box, Docker)
                              │                                              │
                     SQLite (meowstro.db)                            SQLite (meowstro.db)
                     git repos + worktrees                           git repos + worktrees
                     agent processes (ACP / claude headless)         agent processes
```

A **node** is one backend instance. The UI connects to one or more nodes; nodes also connect to each other. Each node owns its own SQLite file and is authoritative for the agents, worktrees and sessions it runs. Connected nodes converge on shared state (projects, canvas, feed, agent metadata) and agents can fail over when a node disappears; see [sync.md](sync.md).

## Backend packages (planned)

| Package | Responsibility |
|---|---|
| `internal/store` | SQLite access (modernc.org/sqlite, WAL), migrations, FTS search |
| `internal/api` | HTTP + WebSocket server for UI and peers; auth; `routeIO` declares each route's bodies |
| `internal/contract` | the generated API and event contract (`docs/contract/api.json`): JSON schemas by reflection from the Go types, the event catalog, payload checks ([api.md](api.md#contract)) |
| `internal/mesh` | peer registry, pairing, capability exchange, remote calls, event relay |
| `internal/git` | clone/fetch/push, worktrees, diffs; upstream drivers |
| `internal/upstream` | `github` (via `gh`), `mesh` (peer node), later gitlab/gitea |
| `internal/provider` | provider accounts, home dirs, login flows, ACP + claude-headless adapters |
| `internal/agent` | agent lifecycle, sessions, transcript normalization, scheduling |
| `internal/mcp` | per-agent MCP server and tool implementations ([mcp-tools.md](mcp-tools.md)) |
| `internal/purrvisor` | orchestration logic behind the Purrvisor-only tools (spawn trees, limits, pokes) |
| `internal/task` | background task PTYs, output ring, wake-up triggers, poke into sessions |
| `internal/eval` | opt-in model evaluation harness (`eval` build tag only; never in CI) ([evaluation.md](evaluation.md)) |
| `internal/canvas` | canvas item/edge CRUD, terminal attach |
| `internal/sandbox` | docker capability detection and per-agent container isolation |
| `internal/feed` | Hairballs (needs-you) and Purrs (updates) feeds, attachments |
| `cmd/meowstro` | entrypoint; `serve`, `token` and `pair` subcommands (`pair` prints the pairing key); `secret` is the cats' on-demand vault helper (`internal/secretcli`) |
| `internal/secretcli` | `meowstro secret run/get`: fetches vault secrets from the node a cat runs under (`POST /cat/secrets`) and runs a command with them |
| `app/mac` | menu-bar wrapper (see [Packaging](#packaging)) |
| `internal/core` | the node runtime (`Manager`): agents, turns, tasks, feed, projects; constructs and wires the services below ([Core services](#core-services-and-lock-order)) |
| `internal/core/vault` | credential vault service: secrets, on-demand fetch and asks, secrets tokens, access log, the values the outbound sink masks |
| `internal/core/issuesync` | issue sync service: tracker issues to backlog items, opt-in comment write-back |
| `internal/core/coreerr` | error sentinels shared by core and its services (`core.ErrBadRequest` is `coreerr.ErrBadRequest`) |
| `internal/core/clock` | the injectable timer clock (`Clock`, `Real()`, a test `Fake`), see [Clock](#clock) |
| `internal/core/keepawake` | the macOS idle-sleep assertion held while the node is busy, see [Keep awake](#keep-awake) |

## Core services and lock order

`core.Manager` is being split into self-contained services; the vault (`internal/core/vault`) and issue sync (`internal/core/issuesync`) are the first two and the pattern for the rest.

**Service pattern.**
- A service is a subpackage `internal/core/<name>` with a `Service` type, its request/response types and its own state and locks. Its exported methods are the whole interface (narrow: what api, mcp and core call, nothing else).
- It never imports `core` (no cycle). It gets what it needs from the node through a `Deps` struct passed to `New`: shared infrastructure as values (`*store.DB`, `*events.Bus`, the node id) and node behaviour as funcs or small interfaces (credential resolution, the approval Hairball waiter, publishing a changed backlog, the outbound mask). Config that may change after start is read through a func on every use.
- Errors use the `coreerr` sentinels (`core.ErrBadRequest`, `ErrConflict` and `ErrForbidden` are the same values), so the HTTP and MCP error mapping does not change.
- `Manager` only constructs and wires: `New` builds each service after the node id and key exist (`core/services.go`) and keeps it in an exported field (`m.Vault`, `m.Issues`). api and mcp call the field directly; `Manager` keeps no forwarding methods. Scheduler hooks call the service (`m.Issues.RunDue(ctx)`).
- Text a service sends out goes through the outbound sink, as a required dependency (`issuesync.Deps.Mask`; `New` panics without it).
- Its locks join the lock order below; prefer a leaf lock (nothing else is locked while it is held).
- Unit tests live in the package; the e2e tests stay in `internal/api` and pass unchanged.
- Next candidates, each its own change: `workq` (heavy-task slots `slotQueue`, jobs, retries), `terms` (canvas terminals and PTYs, `termLocks`) and `placement` (placed tasks on paired workers).

**Outbound sink.** `core/outbound.go` is the one place where cat or user text leaves the node's memory, and it masks every text with the vault values of the cat (or project) it belongs to (`‹secret:NAME›`, `vault.Masker`): search index entries, transcript rows, `message.delta` events, task output (streamed with a held-back tail, and relayed chunks of placed tasks), feed items, issue comments, and MCP calls (`Manager.SinkFor`: the args before the tool runs, the result returned to the provider, the `mcp.call` event). Masking is the default, not opt-in: `TestOutboundOnlyThroughSink` fails on a raw store or bus text write (`DB.Index`, `AddMessage*`, `AppendTaskOutput`, `CreateFeedItem`, `Publish("message.delta"|"task.output")`) anywhere in core, api or mcp outside the sink, unless the line says `// outbound:raw <reason>`. Also covered: tool results (masked, then cut to 8000, so a value at the cut cannot leave its start), mid-turn riders (masked in `TakeMidTurn`, fail closed when the cat cannot be loaded) and live shell output to the websocket (`PTYOut`: a per-viewer `vault.Stream` with a held-back tail of at most longest value - 1 bytes, not per line, because a value can follow a prompt on a line that never ends; a tail still held when the shell ends is dropped; every `StartShell` names its `ShellMask`, a provider login is the only `None`).

**Layering rule.** api and mcp do not write to the store; writes go through core (a `Manager` method or a service), where the sink, events and invariants live. `TestAPIAndMCPDoNotWriteTheStore` (`internal/api/layering_test.go`) parses both packages and type-checks both packages (go/types) and fails on a store write method (verb list in the test) called on any value of type `store.DB`, whatever the variable is called, so `db := s.M.DB; db.X()` is caught too. `internal/api/testdata/store_writes_allowlist.txt` is empty now (it started with 25 entries); it may only shrink, so a new write goes into core (`core/store_writes.go` holds the pass-throughs).

**Lock order.** Take locks top to bottom; never take a higher one while holding a lower one.
1. `Manager.hq.launch` (heavy-task promotion and cancelling a queued task). Held while processes start and while a starting `land_work` check re-merges (`prepareLand`, git plus store calls), so everything below may be taken under it (`hq.mu`, `jobMu`, `Manager.mu`, the services).
2. Feature serialisers, held across store calls and, for issue sync, network calls: `issuesync.Service.runMu` (one run or write-back status update at a time), `workMu` (dispatch), `Manager.catMu` (cat message rate and loop counters), `Manager.retryMu`, `Manager.watch.mu` (watch boops), the per-terminal lock in `termLocks`, `Manager.sy.mu`, `Manager.kn.mu` then `Manager.kn.gitMu`, `deploy.Service.runMu` (restart coordinator: one pass or answer at a time), `keepawake.Service.mu` (one keep-awake check at a time; its busy probe takes `Manager.mu` and the store, and nothing takes it while holding a lock). They may call `Manager` methods that take the locks below; none of them is taken while another of this group is held, except `kn.mu` before `kn.gitMu`.
3. `Manager.mu`: runners, MCP tokens, feed waiters, PTYs, logins, landings, `closed`. Short sections only; under it a `runner.mu` or a `PTY.mu` may be taken (`Close`), nothing else, and no store, bus or network call is made.
4. Leaf locks, nothing else taken under them: `Manager.git.gmu` (the git-info cache, below; never held while git runs), `vault.Service.mu` (secrets tokens, ask timeout), `runner.mu` (may make store calls), the sink's `taskOut.mu` (masking state plus the append and `task.output` publish, then the task's pending-output lock), `slotQueue.mu`, `jobMu`, `placedMu`, `kmu`, `balMu`, model-list and login locks, and `events.Bus.mu` (taken only to fan an already stored event out; never blocks, slow subscribers drop).
5. The store: one SQLite connection (`SetMaxOpenConns(1)`). Any lock above may be held across a store call (and `Bus.Publish` stores its event before it locks), but no lock may be taken inside a store transaction callback (e.g. `WorkTransition`'s `set`): its holder may be waiting for that one connection.

**Git-derived fields** (a cat's change summary and the revision of its cwd, read by list views: `list_agents`, `find_cats`, `GET /agents`, and by `reuse`) come from one cached snapshot per cat (`core/gitinfo.go`): one refresh per cat at a time (single flight), each with its own deadline (`GitInfoTimeout`, 15 s, which kills its git) and at most 8 running at once. A snapshot is reused for `GitInfoTTL` (3 s, wall clock) and dropped at once by `InvalidateGit` (Meowstro's commit, merge and land, a Purrvisor worktree switch, `AgentViewFresh`). List views start every refresh first (`WarmGit`) and wait at most `ListGitWait` (3 s, on the node clock) in total; a cat whose refresh is not done by then gets its last good values, marked stale (`list_agents` `git_stale`), and no revision, so it never verifies on stale state. No git runs under `Manager.mu` or `gmu`. Authoritative reads (verification, `report_done`, diffs) still call git directly.

## Heavy queue

One node-wide queue (`core/taskqueue.go`, `Manager.hq`, a `slotQueue`) runs every heavy run of the node: `task_start {heavy: true}`, a task whose command is a check of the cat's active assignment, every `land_work` check, and inbound jobs of paired nodes. They share `heavy_slots` (node setting `task_limits`, `PUT /settings/task-limits`, default **1**, `DefaultHeavySlots`), so two full gates never run at once on one machine and cats need not coordinate it by messages. Non-heavy tasks, terminals and shells are never queued. Order is FIFO, round-robin across cats; a queued entry is a `queuedTask` whose `start` closure runs under `hq.launch` when it gets a slot (`pumpHeavy` → `promote`).

- **land_work** answers `queued` with `queue_position` when its check has to wait (`checking` when it starts at once); the outcome still arrives as a poke when the check ends. The merge is made at call time (so conflicts are reported at once) and pinned to the commits merged then (`landRun.items`).
- **Re-merge at start**: when a queued landing gets its slot, `prepareLand` compares the default branch with the base its merge was made on; if it moved (typically the landing ahead of it landed), the land worktree is re-checked-out at the new tip and the same commits are merged again (branches that reached the tip meanwhile are skipped; a check chosen from the diff, `chooseCheck`, is chosen again from the new merge's diff and written to the task's command, an explicit one stays), so the check runs on what would land and never needs a manual re-run. A conflict, nothing left to land or a git error ends the task `failed` without running the check and pokes the requester once (through `finishLand`; the start returns `errStartHandled`, so there is no extra "failed to start" poke).
- **Slot hand-over**: a land check frees its slot only after `finishLand` has moved (or left) the default branch, so the next queued landing re-merges onto the real outcome; other heavy tasks free theirs as soon as the process is gone.
- **Remote placement later**: a `landRun` carries everything needed to redo the merge (replica, base, commit shas), and the re-merge happens at promotion, not at enqueue, so a later change can let `promote` place a queued check on an idle paired worker (`core/placement.go`, which already ships a snapshot commit to a worker) instead of starting it locally. Not built yet: land checks always run locally.

## Clock

Timers whose timing a test depends on go through `core.Config.Clock` (`internal/core/clock.Clock`: `Now`, `Since`, `After`, `NewTimer`, `NewTicker`, `AfterFunc`); nil is the wall clock, which is what the node runs on. `Manager` keeps it as `m.clk` (`Manager.Clock()` for api/mcp) and passes it to services in their `Deps` (`vault.Deps.Clock`).

On the clock: the scheduler tick (2s) and the start-boop delay, boop due times (`DueBoops`, `NextBoop`, `create_boop` `in_secs`), task `idle_secs`/`timeout_secs` wake-ups, the vault ask timeout, the backlog gate retry, the memory commit delay, the worker job timeout, the list views' git wait (`ListGitWait`) and the keep-awake grace, recheck and restart timers. Not on it: timestamps written to the store (`store.Now()`), log times, output flush tickers, process grace periods and network polling (placement), which stay on package `time`. Move a timer onto the clock when a test needs to control it; do not convert `time.Now()` wholesale.

Tests pass a `*clock.Fake` (`clock.NewFake(start)`): it only moves on `Advance`/`Set`, firing due timers in deadline order (an `AfterFunc` runs in its own goroutine, a missed tick is dropped as with `time.Ticker`). Sync with the code under test before advancing: `WaitTimer(d, timeout)` waits until a timer armed with duration `d` is pending, `WaitArmed(n, timeout)` until `n` are. In the api e2e tests `newEnvClock(t, clk)` starts a node on a fake clock and `e.tick()` runs one scheduler pass.

## Other test seams in `core.Config`

`Config.CatLoopLimit` (0 = the default of 12, the `CatLoopLimit` constant) is how many messages two cats may exchange without outside input before the pair is paused. Only tests set it (the loop-guard e2e tests use a small one to keep their chains short); there is no setting or API for it.

## Janitor

`Manager.SweepFinished` (`internal/core/janitor.go`) runs every 30 s from the scheduler and closes out finished kittens. It only looks at local `kind=agent` kittens with a worktree (never Purrvisors, never scratch cats) that are `done` or `idle`, have no running/queued tasks and no queued prompts. The countdown starts at the first sweep that sees the kitten in that state (node clock, in memory: a restart restarts it; any other state resets it).

- **Retire**: after `janitor.retire_idle_minutes` (default 30, `0` = off) with a clean worktree and nothing committed that the default branch lacks (`gitx.UncommittedChanges`/`CommittedChanges`, tree based so squash merges count as landed), `ArchiveAgent`, then a poke to the parent.
- **Ready to land**: a done or idle kitten with unlanded commits after `janitor.ready_to_land_hours` (default 6, `0` = off) gets `ready_to_land` (in memory, set on `AgentView`, `agent.updated` patch field `ready_to_land`), and the parent is poked once; the poke is remembered in the node setting `janitor.notified.<agent id>` so a restart does not repeat it. The flag clears when the kitten leaves `done` or lands.
- **Settings** are node-local `setting` rows (integers, no API route yet).

## Worktree lifecycle

A cat's worktree (`<data>/work/<project>/<cat>`, see [Git model](#git-model)) is created at spawn and stays when the cat is retired: `ArchiveAgent` (the janitor's retire, `DELETE /agents/{id}`) only ends the agent row. Deleting a project removes its worktrees with it (`projects_delete.go`), and the landing temp worktrees are removed by `land.go`. Everything else is left to the **worktree sweeper** (`internal/core/worktree_sweep.go`), which runs 2 min after start and then hourly (`core.Config.WorktreeSweeper`, set by `main`; tests call `Manager.SweepWorktrees`). It only looks at this node's `worktree` rows and removes one only when all of these hold, checked in this order (the first that fails is the reported reason):

1. the path is inside `<data>/work` with symlinks resolved (`outside_work`);
2. the agent row exists (`no_agent`) and is not a Purrvisor (`purrvisor`: never removed, archived or not, primary or abandoned);
3. the agent is archived, `ended_at` set (`active_cat`);
4. the folder exists (`missing`: the row is set `removed` and the repo gets `git worktree prune`; an active cat's or Purrvisor's missing folder is only reported);
5. no running or queued task (`busy`);
6. `git status --porcelain --untracked-files=all` is empty, so no modified, staged or untracked file (`dirty`; ignored files such as `build/` do not count);
7. the checked-out `HEAD` and the row's branch are both ancestors of the project's default branch in the replica (`git merge-base --is-ancestor`; `unmerged`, so a squash merge stays and is left to the user);
8. the agent's last activity (latest of its end, last message, last task start/end, and `HEAD`'s commit time) is older than `storage.worktree_grace_hours` (node setting, default 24; `grace`). With the setting at `0` nothing is removed (reported `eligible`).

Removal is `git worktree remove <path>` **without** `--force` (git itself refuses a dirty or locked worktree once more), then `git worktree prune`; the folder must be gone afterwards, then the row is set `removed`. The branch is kept (a merged branch costs nothing and is history). Each removal is logged to `node.log` (`worktree sweep: removed path=… bytes=…`, and a `done` line with `bytes_freed`). Directories `work/<project>/<name>` that no live row points at are reported as `orphan`, never deleted. `GET /storage/worktrees` is a dry run with the same checks (every kept worktree with reason, detail, size, last activity, and the last sweep's removals), for the future Settings → Storage page. A sweep and a report never run at the same time (one mutex).

## Context guard

`internal/core/context_guard.go` keeps kitten contexts small without a Purrvisor resetting them by hand. Node setting `agents.context_guard_tokens` (`core.ContextGuardKey`, integer tokens, default **120000**, `0` = off; a node-local `setting` row like the Janitor's, no API route yet).

- **When**: in the turn loop (`Manager.loop`), after a batch is taken and its work dispatches are claimed, right before its turn starts. Only for `kind=agent` (never a Purrvisor) whose `Agent.ContextTokens` (latest session, the source of list_agents' `reuse`) is above the threshold. The decision is the pure `contextGuardAction`.
- **What**: a batch that starts new work (a prompt that opens an assignment, `queuedPrompt.asgID`, or a work queue dispatch, `workID`) gets a new session with `recap_pending` (`store.CreateRecapSession`; its first turn is prefixed with the account-switch `recap`) and clients get `context_tokens: 0`. Anything else gets a `/compact` turn of its own (`runTurn(ctx, id, "/compact", …)`), or the new session on a provider that cannot compact (`providersWithoutCompact`). A batch that is a `/compact` already is left alone. Then the held batch runs as usual, and a system line says what happened ("Context guard: compacted at 184k before this message.").
- **Concurrency**: the guard never runs mid-turn. `runner.running` stays true across the reset and the prompt, so `loopBusy` (idle boops, janitor) sees the kitten busy throughout; the batch is held by the loop, outside `runner.queue`, so nothing merges into it; a guard `/compact` sets `runner.compact`, so `TakeMidTurn` attaches no rider to it; reset and prompt share one cancel context (`runner.cancel`), and a `Cancel` during the reset drops the held batch (delivery `dropped`). The kitten's status briefly reads `idle` between the compact turn and the prompt turn.
- **Purrvisors** are never reset: `work_complete` adds `hint: "context 150k: consider compact_self / new_self"` to its result when the caller's context is above the threshold (`Manager.ContextHint`).

## Keep awake

macOS idle-sleeps a node that is only waiting on its cats: on 2026-12-31 the Mac slept 5 s after the last `caffeinate` of a gate run ended and an MCP call froze for 899 s. While work runs, the node therefore holds one child, `caffeinate -i -w <node pid>` (`internal/core/keepawake`): `-i` stops idle sleep only (the display may still sleep), and `-w` ends the child with the node, so a crash never leaves the Mac pinned. It is a no-op on other platforms and when `/usr/bin/caffeinate` is missing (`Config.KeepAwake`, set by `cmd/meowstro`, is nil in tests unless they inject a fake starter).

- **Busy** is derived from state that already exists, not counted: any cat's turn loop is running or has prompts queued (`runner.running`/`queue`; `loopBusy`, used by the idle boops, also counts `runner.finishing`, a task exit whose wake is not queued yet), or a local task is in state `running` (`task_start`, heavy tasks, `land_work` gates; queued tasks are not running, placed tasks run on the worker). A cat waiting for an answer is not busy. `Manager.nodeBusy` reads it on demand.
- **Checks**: `Service.Check` compares busy with the held child and acts: take it, keep it, or release it. It runs when a turn loop starts or ends and on every `agent.updated`/`task.updated` event (`Poke`, non-blocking), when a timer fires, when the child exits, and when the setting changes. While a child is held it also runs every 10 s (recheck), so a missed event or a stuck state shows up within seconds and cannot pin the Mac: the assertion is only held as long as the derived state says busy.
- **Grace**: after the node goes idle the child is kept 30 s (turn-to-turn gaps do not flap) and then killed. Turning `keep_awake` off releases it at once.
- **Restart**: a child that exits while the node is busy is started again after 1 s, doubling to 30 s per consecutive failure (a child that ran 30 s resets it); a failed start backs off the same way. One child at a time. `Manager.Close` kills it.
- **Setting**: node-local `setting` key `keep_awake` (`"0"`/`"1"`, absent = on), `GET`/`PUT /settings/keep-awake` and a switch in Settings → Cat Trees. `keeping_awake` (the assertion is held) is in that answer and in `GET /info`. The service logs at info when it takes and releases the assertion.
- Tests: `keepawake` unit tests use a fake starter and `clock.Fake`; `internal/api/e2e_keepawake_test.go` runs a real task and the setting through a node.

## Node mesh

- **Auth**: a local token for the local app, a **pairing key** for node↔node (headless nodes need no identity provider; planned upgrade to signed calls with swapped node keys), optional OIDC (Authentik) for humans on network listeners. See [auth.md](auth.md).
- **Capabilities** are advertised and refreshed on connect (`node.capabilities` JSON):
  ```json
  { "os": "linux", "arch": "arm64", "in_container": true,
    "docker": { "mode": "none|host|isolated", "detail": "…" },
    "git": true, "gh": true, "accounts": ["acct_01H…"], "max_agents": 8 }
  ```
- **Offloading**: a Purrvisor (or the user) chooses a target node when spawning an agent. The scheduler filters by capability (needs docker? has the provider account? has the repo or can fetch it?) and load, otherwise the user's explicit choice wins. The spawning node keeps the parent/child link; the executing node runs the process and streams events back.
- **Event relay**: each node exposes one WebSocket event stream. A node subscribes to peers it has remote agents on and mirrors events into its own `event` table, so the UI only needs one node connection (it can also connect to several).
- **Failure**: a peer going offline marks its agents `unreachable` (not failed); they resume streaming on reconnect since the executing node keeps running.

## Git model

- Each project has one **replica** per node that needs it (`project_replica`): a bare clone under `<data>/repos/<project>.git` (`<project>` is the project name made folder-safe, fixed at creation).
- **Upstream drivers** (`internal/upstream`) implement `Clone`, `Fetch`, `Push`, `ListRepos`. v1: `github` shells out to `gh` (auth, repo list, PR create) and plain `git`. **Repo credentials** (`git_credential`, PATs for GitHub/GitLab, token sealed per node like account tokens): a project uses its explicit `git_credential_id`, else the only credential matching the upstream host, else the node's ambient `gh`/git login (old behaviour). Clone, fetch, push and PRs with a credential go through an in-memory git credential helper (`GIT_CONFIG_*` + `MEOWSTRO_GIT_TOKEN`, never URL or `.git/config`; `gitx.WithEnv`) and the host REST API (GitHub pull requests, GitLab merge requests; no `glab`). Cats working in a project get only that project's credential in their env (`GH_TOKEN`/`GH_HOST` or `GITLAB_TOKEN`/`GITLAB_HOST` plus the helper), added like the attribution env; Purrvisors get none. Projects with `upstream_kind = none` are created locally and the creating node is `is_origin`.
- **Upstream sync never destroys local work**: the replica's `remote.origin.fetch` is `+refs/heads/*:refs/remotes/origin/*` (`gitx.SafeFetchRefspec`), never a mirror into `refs/heads/*`, which would force-reset an unpushed local `main` and, with `--prune`, delete local-only branches (agent/*, purrvisor/*) on any fetch, also a plain `git fetch origin` in a worktree. `gitx.Fetch` (behind `sync_upstream`, `/sync` and `POST /projects/{id}/sync`) fetches with `--prune` into `refs/remotes/origin/*` only, then looks at each local branch against `origin/<branch>`: a strict ancestor is fast-forwarded (compare-and-swap `update-ref`); **ahead** and **diverged** branches stay as they are, and so does a behind branch that a worktree has checked out; all are named in the result (`gitx.SyncResult`, shown by the tool and `/sync`, logged by the node). A local branch is never rewritten or deleted, and a branch that exists only upstream is not created locally (a merged `agent/*` branch deleted here would otherwise come back on every sync; `AddWorktree` falls back to `refs/remotes/origin/<base>` for such a base; the one exception is the unborn default branch of an empty replica). New clones (`gitx.CloneBare`, `gitx.InitOrigin`) get the safe refspec and `refs/remotes/origin/*` seeded from the cloned branches. Older replicas are migrated idempotently by `gitx.EnsureFetchRefspec` (config only, no ref is touched): at node start for every replica (`Manager.migrateFetchRefspecs`), and in `GuardPush`, so also on sync and before every new worktree. A branch's upstream (`branch.<b>.remote=origin`, `merge=refs/heads/<b>`, set by `PushOrigin`) now resolves to `refs/remotes/origin/<b>`, so `@{u}`, ahead/behind in `git status` and `git log origin/main..` in a worktree work. The peer-bundle import (`refs/meowstro/peer/<node>/*`, `refreshReplica`) is unrelated and unchanged.
- **Mesh remotes**: when no upstream is reachable, a node serves its replicas over git smart-HTTP at `/git/<project>.git` (authenticated with the node token via `git http-backend`). Peers add it as remote `mesh-<node>` and clone/fetch/push. Pushes to a peer land on `refs/meowstro/<node>/*` first to avoid clobbering; `meowstro sync` fast-forwards the origin branch.
- **Worktrees**: every agent gets `git worktree add <data>/work/<project>/<cat> -b agent/<name>/<slug>` from the project's bare repo. Parallel agents never share a working directory. A Purrvisor has a mandatory **primary project** (first of its `project_ids`) and one persistent worktree on it (branch `purrvisor/<name>-<shortid>`), which is its cwd; the node never deletes or merges it, and it is not a child for `max_children`/`max_depth`. Changing the primary moves the cat to that project's worktree on the next turn and leaves the old one on disk; Claude's per-cwd project folder (sessions and memory) is moved along without overwriting. Purrvisors that predate this and have no project keep the scratch cwd.
- **Push guard**: worktrees share the replica's config, where `origin` is the upstream (GitHub/GitLab). So a plain `git push origin` from a cat cannot publish without the user's OK, `gitx.GuardPush` sets the replica's `remote.origin.pushurl` to `/meowstro-blocked/publish-with-the-push_branch-or-open_pr-tool` (a path that cannot exist; git's error names the tools). It runs when a replica is cloned, imported or synced, and before every new worktree (so older replicas get it too). Fetching is unaffected. The node's own pushes (`push_branch`, `open_pr`; `sync_upstream` only fetches) go through `gitx.PushOrigin`, which pushes to the real URL (a pushurl the replica had before is kept under `meowstro.pushurl`, else `remote.origin.url`) and records the branch upstream as `origin`, never the URL, so later plain pushes still meet the guard. A cat can still push to an explicit URL on purpose; the guard stops accidents, not intent.
- **Commit attribution** (any repo): every cat process (turn, task and terminal shells, all providers, Purrvisors included) gets `GIT_CONFIG_COUNT/KEY_n/VALUE_n` (appended to any existing entries) setting `core.hooksPath=<data>/hooks` and `MEOWSTRO_TRAILER=<trailer>` (`gitx.AttributionEnv`, `Manager.withAttribution`), so commits in self-made clones, new projects and scratch checkouts carry the trailer too. The shared `commit-msg` hook first chains to the repo's own `commit-msg` (previous `core.hooksPath`, else `<git dir>/hooks`; a rejection still fails the commit), then adds `$MEOWSTRO_TRAILER`, falling back to the per-worktree file below. A `git` wrapper (`<data>/hooks-bin/git`, first on the cat's `PATH`, `MEOWSTRO_HOOKS=<hooks dir>`) re-appends `core.hooksPath` after whatever `GIT_CONFIG_*` the cat exported itself, so a cat replacing `GIT_CONFIG_COUNT/KEY_0` (e.g. for `safe.bareRepository`) still gets the trailer; it steps aside while the hook runs (`MEOWSTRO_HOOK_CHAIN`) and finds the real git as the first `git` on `PATH` that is not a Meowstro wrapper (its own or a stacked one from another hooks dir, which would otherwise exec each other forever). Remaining gaps: a cat that replaces `PATH`, calls git by absolute path, or sets `core.hooksPath` itself via `git -c`/repo config. The worktree mechanism stays as fallback for commits made outside a cat process. Details of that mechanism: before every turn the node installs a `commit-msg` hook for the cat's worktree (`gitx.InstallAttribution`). The hook sits in `<replica>/meowstro-hooks/` (wired by `core.hooksPath` in the node-owned bare replica, so user checkouts and global git config are untouched) and reads the trailer from `<replica>/worktrees/<name>/meowstro-trailer`. It appends `Co-Authored-By: <Cat> (Meowstro) <email>` with `git interpret-trailers --if-exists addIfDifferent` (once, next to any Claude trailer; skips merge/squash and empty messages; never fails the commit). Email = node setting `attribution_email` (`GET/PUT /attribution`, default `cats@meowstro.app`; a GitHub App noreply address gives an avatar). Existing worktrees get it on their next turn. **Merge commits** (`merge_agent_work`, `gitx.Merge`) are authored and committed by the git identity configured for the node process (`git config user.name/user.email`, global config included), so GitHub maps them to the user, and carry `Co-Authored-By: Meowstro (Meowstro) <email>` (same email setting) to show a cat merge made them. Only when no identity resolves does `gitx.Run` force the fallback `Meowstro <meowstro@localhost>` for commit-creating commands (then no trailer). **Gated landings** (`land_work`, `core/land.go`) merge `--no-ff` in a temporary worktree detached at the replica's default branch, always with that trailer; the check runs there as a heavy task of the Purrvisor (see [Heavy queue](#heavy-queue): it may wait, and is re-merged onto a moved default branch when it starts), and the default branch moves only by a compare-and-swap `update-ref` after the check exits 0 (never by push, never to a remote); the worktree is removed whatever the outcome. Existing history is not rewritten.
- **Results**: an agent finishing produces a diff (feed item `diff`), then the user (or Purrvisor, if allowed) merges / opens a PR via the upstream driver / pushes to a mesh peer.

## Docker capability

Each node probes at start and on demand:

| Mode | Meaning | When |
|---|---|---|
| `host` | Agents may use the node's Docker daemon | Bare-metal/Mac nodes where the user opts in |
| `isolated` | Each agent gets its own rootless/sysbox/DinD daemon (`DOCKER_HOST` points at it); agents only see their own containers and networks | Node in a container with a nested runtime available, or a Mac node using a dedicated Colima/Lima VM |
| `none` | Agents cannot run containers | Default when the node runs inside a container without nesting (`/.dockerenv`, cgroup check) |

The Docker image does **not** mount `/var/run/docker.sock` by default. Docker tasks are only scheduled to nodes whose mode satisfies the request; the UI shows the mode as a badge next to each node.

## Providers and accounts

See [providers.md](providers.md). Summary: a `provider_account` = provider + protocol (ACP or Claude headless stream-json) + isolated `HOME`. Launching an agent sets `HOME`, `XDG_CONFIG_HOME`, `CLAUDE_CONFIG_DIR`, `CODEX_HOME` (etc.) to that account's directory, so several subscriptions of the same provider coexist.

## Purrvisors

A Purrvisor is an agent of kind `purrvisor` with access to several projects (`agent_project`, ordered: the first is the primary project it works in, see Worktrees) and, by default, hosted on the always-on node ([sync.md](sync.md#agent-ownership-leases-and-failover)). On start the node injects the `meowstro` MCP server; Purrvisors additionally get the orchestration tools (spawn, message, merge, list nodes/accounts). The full tool catalog, scopes and security rules are in [mcp-tools.md](mcp-tools.md). Spawn depth and concurrency are capped by policy (`max_children`, `max_depth`) to avoid runaway trees.

### Many claims, one active item

A Purrvisor's work queue (`work_item`, [api.md](api.md#work-queue-purrvisors)) has **one active item** at a time (partial unique index `work_item_active`; the dispatch compare-and-set, `work_next`, the "your next item" notification and `work_complete` all assume one focus). The shared backlog sits on top of that queue without changing it: a claim adds a queued work item linked to the backlog item, and a Purrvisor may **hold many claims**. Claims are not refused because the Purrvisor is busy (no occupancy rule; only access, pause/hold, blocked dependencies and the addressee count). Parallel work comes from blocking, not from several active rows: the Purrvisor hands an item to kittens and parks it with `work_block` (`waiting`), which dispatches the next queued item; when the kittens are done it resumes the parked one with `work_next(item)` (once nothing is active) and completes it. Automatic dispatch never resumes a waiting item. Each backlog item stays `claimed` while its work item is queued, active or waiting; `POST /backlog/{id}/release` (or `backlog_release`) gives one back without the cancel hold, so the queue moves on at once.

### Agent context

(The `base` layer ends with a short "Reaching the user" rule: ask through `ask_user`, post purrs at start, milestones, merges and completion, check both before ending a turn.)

Each session's instructions are composed in layers (later layers can refine, not override, earlier safety rules):

1. **Meowstro base prompt**: how to use the MCP tools, don't block on long commands (use tasks), ask via the feed, report done.
2. **Purrvisor role** (`agent.context`, edited in the Purrvisor's settings): its purpose and general role, like an AGENTS.md.
3. **General instructions** (user-editable, node-wide, `GET/PUT /settings/general-context`): omitted when empty.
4. **Agent role** (`agent.context`) and the attached-project note for projectless cats.
5. **Project context** (`project.context`, edited in the project's settings) for every project the agent works on.
6. **Repo files**: the repository's own `AGENTS.md` / `CLAUDE.md`, loaded natively by the provider from the worktree.
7. **Task**: the spawn prompt.

`/context` shows the composed result ([slash-commands.md](slash-commands.md)). Settings that are not prose (limits, permissions, defaults) live in `agent.settings` / `project.settings` JSON.

## Background tasks (non-blocking terminals)

Agents tend to burn time and tokens waiting on long commands (builds, test suites, dev servers). Meowstro gives every agent a **task terminal**, similar to the VS Code task terminal, that runs in the background and **pokes the agent when it reaches a notable state**, so the agent starts something, carries on (or ends its turn), and reads the result later.

Tools (`task_start`, `task_status`, `task_output`, `task_send_input`, `task_stop`, …) are listed in [mcp-tools.md](mcp-tools.md#background-tasks-a).

**Wake-ups** (`wake_on`): process exit (default), output matching a regex (e.g. "listening on", "FAIL"), idle for N seconds, or timeout. When a trigger fires the node delivers a short notification into the agent's session as a user-turn message ("Task `tests` exited with code 1 after 4m12s. Last 40 lines: …"). If the agent is idle it resumes immediately (Claude headless: stream-json input message; ACP: `session/prompt`); if it is mid-turn the notification is queued and delivered at the next turn boundary. Queued input is invisible to the model until then, with one exception: an answer to a kitten's own question and a plain prompt from its live supervisor ride on the result of the kitten's next Meowstro tool call, as a fenced block after the result, and leave the queue (exactly once; see api.md "Cat message delivery"). A cat message's transcript row records whether the model has seen it (`delivery`). Idle boops (`cat_idle`, `project_idle`) count a cat with a running or queued turn as busy, and a task's exit notification is queued before `task.updated` goes out. Output is truncated in the notification; the agent fetches more with `task_output`.

Behaviour:
- Output goes to `task_output` (chunked, size-capped ring) so it survives restarts and is viewable by the user; `task` rows carry state and exit code.
- The UI shows tasks as terminal cards on the project canvas and in the agent's chat header (running/exited badge); the user can attach, type, or kill.
- Tasks run in the agent's worktree and environment (same account home, same sandbox/docker mode). They are killed when the agent ends unless `detached`. They die with their node; a failover agent is told which tasks were lost.
- The default agent system prompt tells agents *not* to sleep/poll or block on long commands, but to `task_start` and continue or end their turn.
- Limits: max concurrent tasks per agent/node, output cap per task, inactivity timeout.

## Canvas

Per-project infinite canvas of typed items (note, diagram, file view, agent terminal, image) plus edges. Stored in `canvas_item` / `canvas_edge`. Terminals attach to an agent's PTY through the node (`/ws/pty/<agent>`). Diagrams are stored as Mermaid source (v1) rendered client-side; a freeform drawing type can follow. Agents may add items through the MCP canvas tools ([mcp-tools.md](mcp-tools.md#canvas-and-project-knowledge-a)).

## Memory repo

Cats' long-term memory is content, kept as plain markdown in one git repo at `<data>/memory/` (`git init` at node start, local commits only for now): `manuals/` (shared how-tos, index `README.md`, each manual starts with a "Use when..." line), `general/log/` and `projects/<project dir>/log/YYYY-MM-DD-<cat>.md` (append-only one-line entries `HH:MM > [Cat] text`). SQLite is only the search index (FTS) over those files, rebuilt at start and updated on write; the files are the truth, so the "all state in SQLite" rule covers state, not this content. Cats write through the `log_note` MCP tool and read manuals through `read_manual` (no filesystem access, works when the repo is on another node); the UI uses `/knowledge/*`. The layout is chosen for a later node-to-node sync (a file is only appended by one node, so merges are trivial); sync itself is not built. Contract: `docs/api.md` "Knowledge", `docs/mcp-tools.md`, `docs/data-model.md`.

## Storage

Single SQLite file per node, WAL mode, `foreign_keys=ON`. Images and other blobs live in `attachment` (sha256-deduplicated) so a single file is a complete backup. Git repos are *not* in SQLite (they are regenerated from upstream/peers); everything else is. Schema: [`backend/internal/store/migrations/`](../backend/internal/store/migrations/0001_init.sql), notes in [data-model.md](data-model.md).

**Data folder layout.** Folders are named after what the UI shows (project and cat names, lowercased, `-2` on a clash), never ids: `repos/<project>.git`, `work/<project>/<cat>`, `scratch/<project>/<cat>` (`scratch/_no-project/<cat>` for cats without a project) and, for new accounts, `accounts/<provider>-<label>`. The folder is fixed at creation and stored in the DB; renames do not move it. Details and the start-up migration of old id-named folders: `docs/data-model.md` ("Data folder names"). The data dir (default `~/Library/Application Support/Meowstro`, or the location chosen in Settings, stored in the pointer file `storage.json`) holds `meowstro.db`, `node.key`, `repos/`, `work/`, `scratch/` and `accounts/` (the isolated provider account homes: credentials and CLI memory such as `<home>/.claude/projects/<git common root of the cwd, else the cwd>/memory`; Claude's sessions are keyed by the cwd). Only the pointer file, the local API token and logs stay in the fixed state dir. `GET /storage` reports `accounts_dir` (always `<data_dir>/accounts`). A moved data dir (`POST /storage`) takes `accounts/` along.

**One-time migration of account homes.** Older nodes kept the homes in `<state dir>/accounts` even when the data dir was elsewhere. At start (before the database is opened), if `<state>/accounts` exists and `<data>/accounts` does not, the node copies it (modes, symlinks and mtimes kept) to `<data>/accounts.migrating`, verifies it (same entries, sizes, modes, link targets), writes the marker `.meowstro-migrated-from` and renames it into place: `<data>/accounts` either does not exist or is complete, and a crash leaves at most a `.migrating` dir that the next start discards. The old folder is never deleted automatically; the log says it can be removed once everything works. If the copy fails the node keeps using the old folder and reports the reason in `last_error`. After a migration the `account_node.home_path` rows that point into the old folder are re-pointed (on every start, only when the marker exists). Credentials caveat: on macOS Claude Code keeps a browser-login credential in the keychain under a name derived from the config dir path, so it does not follow the move. Right after a migration the node therefore sets every login-based account (credential kind `login`, not a token, not a local model) whose home has no `.claude/.credentials.json` to `logged_out` once (marker `.meowstro-relogin-checked`) and logs a warning naming them; the UI then prompts a new login. Keychain entries are never read or edited, token accounts are unaffected, and the old folder stays.

## Packaging

- **Docker**: multi-stage build → distroless/alpine image with `git`, `gh`, provider CLIs optional; volume `/data` holds the DB, repos, worktrees, account homes. `docker compose` example in `deploy/`.
- **Mac app (all-in-one)**: a single `Meowstro.app` containing the Flutter UI and, as a nested login-item helper (`Contents/Library/LoginItems/MeowstroNode.app`), the Go node with a menu-bar icon (`fyne.io/systray`). The helper is registered with `SMAppService` so the node keeps running after the UI is closed or the user logs in; the tray menu has *Open Meowstro*, node status, pair, quit. The UI talks to it over a Unix socket (local trust). The node is a separate process, not linked into Flutter via FFI, so its lifetime is independent of the window. Distribution is outside the Mac App Store (the App Sandbox would block spawning agents); the bundle is Developer-ID signed and notarized, helper included, and updated as a unit (Sparkle) with a UI↔node version handshake. Data in `~/Library/Application Support/Meowstro`.

## Frontend

Flutter, Riverpod, three resizable panes (`multi_split_view`). Canvas via a custom `InteractiveViewer`-style widget with positioned cards; terminals via `xterm`; markdown via `flutter_markdown`; diff viewer is custom. Cat avatars are generated procedurally from `avatar_seed` (see prototype `cat()` for the algorithm: fur colour, eye colour, marking type). See [ui/storyboard.md](ui/storyboard.md).

## Security notes

Agents execute code. Mitigations: worktree-scoped cwd, per-account homes, docker modes above, per-agent MCP tokens, node tokens stored hashed on the receiving side, permission requests (ACP) surfaced as feed items instead of auto-approved by default.

**Vault secrets on demand.** Vault secrets are not in a cat's env by default (mode `on_demand`; `auto` is the opt-in old behaviour). Every cat process gets `MEOWSTRO_NODE_URL` and `MEOWSTRO_CAT_TOKEN` (a per-cat token that can only fetch secrets, separate from the MCP token) and a `meowstro` wrapper in `<data>/hooks-bin` (first on its `PATH`) that execs the node binary's `secret` subcommand. `meowstro secret run NAME -- cmd` asks the node (`POST /cat/secrets`) and starts `cmd` with the values in its env only. The node checks scope, `expose`, `kittens` and the mode on every fetch (so revocation is immediate), asks the user for `ask` secrets through an approval Hairball, and logs each decision in `vault_access` (an ask whose helper went away is closed and logged `abandoned`). Existing secrets became `on_demand` too (migration 0035 default). Masking covers every value the cat could fetch, on every outbound path ([outbound sink](#core-services-and-lock-order)). Honest limit: the token is in the env of every process the cat starts, so a child process can fetch the secrets the cat can (logged, and `ask` still needs the user); the point is that values are no longer inherited silently, a revoke applies at once, and who fetched what is on record.

## Full shutdown

`POST /admin/shutdown {restart?}` (and the Purrvisor toy `shutdown_app`) exist because a cat's sandbox cannot kill the old node or UI after `scripts/install-mac.sh`, while the node itself is not sandboxed. After the 202 reply (0.6s delay) `Manager.ScheduleShutdown` does, in order:
1. `AppControl.QuitUI()` (macOS, `cmd/meowstro/appcontrol.go`): `osascript -e 'tell application "Meowstro" to quit'`, polls `pgrep -f '/Meowstro.app/Contents/MacOS/Meowstro$'` for up to 5s, then `pkill -TERM`, 2s later `pkill -KILL`. The UI only starts the node helper at its own launch (`ensureLocalNode`), it never respawns a node that dies, so quitting it first avoids any race.
2. `Manager.Close()` (cancel turns, kill tasks/terminals, stop the local model it started), then `DB.Close()`.
3. With `restart`: `AppControl.Relaunch()` starts `/bin/sh -c 'sleep 3; open -g <app>'` in its own session (`Setsid`) with a scrubbed environment (HOME, USER, LOGNAME, PATH only), so it survives the node exit and the new node does not inherit a cat's `XDG_CONFIG_HOME`/`CLAUDE_*`. `<app>` is the bundle containing the running helper, else `/Applications/Meowstro.app`. `open` starts the UI, which starts the node helper.
4. `os.Exit(0)`.

Known failure modes: the pkill patterns match every Meowstro copy of the user; `osascript` may need Automation permission for the node helper (the kill fallback covers a refusal); if the 3s sleep is not enough for the port to free up, the new node fails to bind (UI shows offline, start it by hand); a node started without the tray/app bundle (Docker, Linux) just exits and nothing relaunches it. `AppControl` and `Exit` are `core.Config` fields so tests fake them.

## Restart coordinator

`internal/core/deploy` (`Manager.Deploy`, a [service](#core-services-and-lock-order)) replaces the manual restart routine: quiesce the node, tell the peers, back up the DB, fast-forward the deploy checkout, `nohup env -i … scripts/install-mac.sh`, then verify by hand. It exists because every restart took several rounds of peer messages, and one install left the app down for 9 hours without anyone noticing.

- **Request**: the Purrvisor toy `request_deploy(reason)` only stores a `deploy_request` row (tables `deploy`, `deploy_request`, node-local, [data-model.md](data-model.md)). The toy `shutdown_app` stays separate because it stops the app at once and asks nobody.
- **Batch and ask**: `Tick` runs from the scheduler (every 2 s, `TryTick`, off the scheduler loop). When a request no deploy has taken exists and the node is idle, it posts one Hairball on the first requester's feed: "Restart now? N requests; main <sha> vs running <version>", with the reasons in the body and the options **Restart now** and **Later**. The Hairball uses `KeepStatus`, so it does not put the requester in `waiting`. This creates a `deploy` row in state `asking` that takes every pending request. Requests made while the Hairball is open join it on yes.
- **Idle** (`Manager.deployIdle`): no cat is mid-turn (`loopBusy`: a turn is running, prompts are queued, or a task exit is about to queue a wake) and the heavy queue has nothing running or queued. Cats that only wait do not count: a cat waiting for an answer has no running loop, and the deploy Hairball and the pre-install notes (`SystemNote`, transcript only) start no turn.
- **Later** (or dismissing the Hairball): the deploy goes to `later`. Its requests stay attached and count as pending (`pendingWhere`), so they join the next deploy. A new `request_deploy` is what asks the user again; nothing re-asks by timer.
- **Yes**: the deploy goes to `approved` (a compare-and-set, so a late answer cannot revive it). It runs as soon as the node is idle. The yes stands if a cat started a turn meanwhile: the deploy waits, and the user is not asked again. Steps, where any failure ends the deploy `failed` with nothing installed and a loud Hairball:
  1. Resolve the target and `git rev-parse refs/heads/<branch>^{commit}` in the project's bare repo, which is the local default branch `land_work` fast-forwards. The result must be 40 hex characters.
  2. Back up to `<data>/meowstro.db.pre-<sha7>.bak` (`-2`, `-3`, … if the name exists, never overwritten) with `VACUUM INTO ?` through the node's own connection: the same consistent snapshot as `sqlite3 .backup`, with no CLI or shell. Then run `PRAGMA integrity_check` on the copy, opened read-only. Nothing else happens until it answers `ok`.
  3. Fast-forward the deploy checkout without discarding anything. A missing checkout is created with `git worktree add --detach`. A checkout with local changes (tracked files), or one whose HEAD `sha` does not contain, stops the deploy. A branch checkout moves with `merge --ff-only`, a detached one with `checkout --detach`.
  4. Record the deploy as `installing` (sha, backup, worktree, log path, `started_at`) before starting, then tell the requesters with a transcript note and post a purr.
  5. Start `<worktree>/scripts/install-mac.sh` by exec (no shell, nothing interpolated: sha and version are data) with `Setsid` and stdin from /dev/null. Output goes to `<state dir>/logs/deploy-<id>.log`. The environment is exactly HOME, USER, LOGNAME, LANG and the CLI PATH minus any `hooks-bin` dir, plus `MEOWSTRO_STATE`/`MEOWSTRO_URL` so the script can shut this node down through `POST /admin/shutdown` (`installerEnv`). The script's own detach and `verify_restart` do the rest. Its pid is stored.
  If the installer exits while this node still runs, for example a build error, the deploy failed: a Hairball with the log tail, and pokes.
- **Verify on the next start**: an `installing` deploy whose `started_at` is before this process started belongs to the previous node. `Tick` waits until that installer's pid has gone, because it prints the restart lines after the new node is up, or at most `VerifyWait` (5 min on the node clock). Then it checks:
  1. The install log has `restarted node: pid` and `restarted UI: pid` and no `FAILED`.
  2. The version suffix of `0.0.0-local.<short sha>` is a prefix of the installed sha.
  3. `schema_migrations` has every migration built into the binary (`DB.MigrationStatus`).
  4. `gh auth status` passes with the node env minus `XDG_CONFIG_HOME`. A missing gh counts as skipped.

  The checks are stored on the deploy (`checks`, state `verified` or `failed`). Every requester is poked with the result. Success also posts a purr. Failure raises a Hairball ("Deploy <sha7> FAILED verification") and never claims success.
- **Settings** (node-local `setting` rows, no API route yet, like the janitor): `deploy.project` is the project id or name, default the project named `meowstro` with a repo on this node. `deploy.worktree` is an absolute path, default `<data>/scratch/install-main`, the detached checkout the manual routine used.
- **Safety**: nothing installs without the user's yes. The backup must pass its integrity check first. A deploy deletes nothing: no backup is overwritten, a dirty or diverged checkout stops it, and the install itself is the script's usual replacement of `/Applications/Meowstro.app`.
- **Locks**: `deploy.Service.runMu` serialises `Tick`, `Answer` and the installer-exit handling. It is a feature serialiser (group 2 of the [lock order](#core-services-and-lock-order)), held across store, git and Hairball calls and never taken under another lock.
- **Tests**: `core.Config.DeployHooks` (`deploy.Hooks`) fakes the installer, the backup, the gh check and the pid probe. See the unit tests in `internal/core/deploy` and `internal/api/e2e_deploy_test.go`, which restarts a node on the same data to verify.

- **Linux nodes** (`scripts/install-linux.sh [host=deneb] [--dry-run]`): a separate command, not part of the coordinator. It cross-builds from the current checkout (`CGO_ENABLED=0`, version `0.0.0-local.<sha>` like `install-mac.sh`), copies the binary to `~/meowstro/meowstro.new` over ssh and compares sha256, backs up `data/meowstro.db` with python3's sqlite online backup (plus `integrity_check`; `data/backups/`, last 3 kept, as deneb has no sqlite CLI), hard-links the running binary to `meowstro.prev`, renames the new one over it (atomic) and runs `systemctl --user restart meowstro`. It verifies that the unit is active, `GET /api/v1/info` (token from `data/local-token`) reports the stamped version and every built-in migration is in `schema_migrations`; otherwise it restores `meowstro.prev`, restarts and exits non-zero. Re-running with the same build only restarts and re-verifies. Plugging it into `request_deploy` would be cheap later: a `deploy` row with a target node, `Manager.Deploy` running this script instead of `install-mac.sh` (the backup and verify steps then live in the script, not in the node), and the "verify on the next start" part replaced by the script's exit status, because a remote node's restart is not seen by this node. Not done; the coordinator stays as is.
