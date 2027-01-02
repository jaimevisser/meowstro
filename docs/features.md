# Planned features

Legend: `[ ]` planned · `[~]` implemented but not fully verified (see notes) · `[x]` implemented and covered by automated tests. Milestone tags refer to [roadmap.md](roadmap.md).

**Verification notes.** Backend packages are covered by Go tests (`go test -race ./...`, including an end-to-end suite that drives the HTTP API with a scripted `fake` provider). Not yet verified: the real Claude CLI flags (no `claude` on the dev machine), GitHub clone/PR via `gh`, OIDC against a real Authentik, the Flutter app against the running backend and `flutter build macos` (no Xcode on the dev machine), the Docker image build, and the GitHub Actions workflows (linted with actionlint only). `[~]` also marks features that are only partly built, e.g. `docker: isolated` is reported but per-agent isolation is not implemented.

## Backend

### Core / storage
- [x] SQLite store with migrations, WAL, FTS5 search (M1)
- [x] Blob attachments in DB (images, screenshots) (M1)
- [x] Event log + resumable event stream (M1)

### Node mesh
- [x] Pairing key: headless nodes pair by URL + key (`meowstro pair`, `POST /nodes {url,key}`), key rotation, constant-time check, per-address failed-attempt limit, refuse credential-less non-loopback listen (tests: `TestPairingKey`, auth tests)
- [~] OIDC (Authentik) auth for network listeners, optional; loopback TCP with local token for standalone Mac (M3)
- [ ] Peers swap Ed25519 public keys after pairing; signed node↔node calls; pairing key only for the first exchange (M3)
- [ ] Oplog + HLC last-writer-wins sync of shared state between connected nodes (M3)
- [ ] Agent leases, fencing epochs, opt-in failover, WIP checkpoints to peers (M3)
- [ ] Move a cat between nodes: handover with epoch fence, worktree + WIP restore, session copy or recap, *Move to…* and `move_self` (design: [work-nodes.md](work-nodes.md#move-a-cat-between-nodes))
- [x] Capability advertisement (os, docker mode, accounts, load) (M3)
- [ ] Offload agents to a peer node; event relay back (M3)
- [~] Peer offline handling (`unreachable` state, reconnect) (M3)
- [ ] mTLS between nodes (later)

### Git
- [~] Upstream driver: GitHub via `gh` (list repos, clone, push, PR) (M2)
- [ ] Other upstreams: GitLab, Gitea (later)
- [ ] Mesh remotes: serve/clone/fetch/push repos node↔node via smart HTTP (M3)
- [x] Per-agent worktrees on generated branches (M2)
- [~] Diff / changed-file API, merge, push, open PR (M2)

### Agents and providers
- [~] Layered context composition (base + Purrvisor role + project + repo AGENTS.md + task) (M2)
- [~] Slash-command registry: node commands, provider passthrough, prompt templates, custom markdown commands (M2)
- [x] Provider accounts with isolated HOME per node login (M2)
- [~] Portable-token credentials synced encrypted to nodes (Claude setup-token, Copilot/GitHub tokens) (M3)
- [x] Credential vault with on-demand secrets: `meowstro secret run NAME -- cmd` (only that command gets the value), modes on_demand (default) / ask (user approves each fetch) / auto (env at spawn), kittens switch, immediate revocation, per-secret access log (tests: `TestVaultOnDemandRunAndScope`, `TestVaultAskApprovedAndTimedOut`, `TestVaultRevokedMidSession`, `secretcli`, `test/secrets_test.dart`)
- [ ] Copilot provider (M4)
- [~] Login wizard: pick a provider, node runs the CLI login (claude `auth login`/`setup-token`, gh device flow for Copilot), client opens the browser; no protocol choice, no terminal (M2). Parsers unit-tested, fake provider e2e-tested; real CLI flows unverified on this machine
- [~] Claude headless stream-json adapter (M2)
- [ ] ACP adapter (M4)
- [x] Normalized transcript + session resume (M2)
- [x] No approval prompts by default: agents run with bypass permissions inside their worktree; kittens ask their Purrvisor when in doubt, Purrvisors escalate to the user as a Hairball (`permission_mode: ask` stays opt-in)
- [~] Per-account usage / credit tracking (windows, resets) feeding the UI widget; feed alert at 90% / rate-limit (M4)

### Agent MCP server (see [mcp-tools.md](mcp-tools.md))
- [x] Per-agent MCP server with scoped tokens, kind-based tool filtering, audit via `event` (M2)
- [x] Context/status/feed tools: whoami, set_status, report_done, ask_user, post_purr (alias post_to_feed), request_review, attach_file (M2)
- [x] Boops: scheduled automations (once/daily/weekly/interval) that activate a cat; list/edit view under Purrs (more boop sources later)
- [x] Purrs feed: progress updates posted by agents (mainly Purrvisors) shown in the main pane, with unread badge
- [x] Agent chat renders built-in shell calls as terminal blocks (`$ command` + output)
- [x] Shared canvas terminal: `terminal_send` / `terminal_read` let an agent type into and read the same shell the user sees
- [~] Git tools via node: checkpoint, get_diff, sync_upstream, push_branch, open_pr, rebase_onto (M2)
- [ ] screenshot + preview_url (proxied task ports) (M4)
- [x] Pokes: notifications into sessions from tasks, answers, children, wake-ups (M2)
- [x] Wake-ups are one-time boops: `create_boop(in_secs, prompt)` / `delete_boop(id)` (the old schedule_wakeup/cancel_wakeup tools and `wakeup` table were merged into boops)
- [x] Boop source "On node start" (`node_start`): a boop that pokes its cat once per node start; `create_boop` / `list_boops` / `delete_boop` tools for cats
- [x] Boop source "Cat context size" (`cat_context`): pokes me when a watched cat reaches N context tokens, re-arms when it drops below N; one-time by default
- [x] Boop source "Cat idle" (`cat_idle`): pokes me when a watched cat ends its turn with no background tasks running; one-time by default (Purrvisors watch themselves and their own children via `create_boop`)
- [ ] CLI shim (`meowstro-tool`) for adapters without MCP support (later)

### Background tasks
- [x] `task_start/status/output/stop` MCP tools: run long CLI commands in a PTY without blocking the agent (M2)
- [x] Wake-up triggers (exit, regex match, idle, timeout) that poke the agent's session, queued if mid-turn (M2)
- [x] Persisted, size-capped task output readable incrementally (M2)
- [ ] Heavy-task limits and queue across cats; run a task on a chosen headless worker with an exact snapshot; automatic placement by capability: [work-nodes.md](work-nodes.md)
- [ ] Task terminals visible/attachable in UI and on the canvas; user can type or kill (M5)
- [x] System-prompt guidance to avoid sleeping/polling on long commands (M2)
- [x] Janitor: a kitten done/idle for `janitor.retire_idle_minutes` (node setting, default 30, 0 = off) whose work is all in the default branch (clean worktree, nothing unlanded) is retired and its Purrvisor poked; a done/idle kitten with unlanded commits for `janitor.ready_to_land_hours` (default 6, 0 = off) gets `ready_to_land` on the agent (badge in the chat header) and its Purrvisor is poked once ([architecture.md](architecture.md#janitor))
- [x] Worktree sweeper: the worktree of a retired kitten whose branch is in the default branch, clean and idle for `storage.worktree_grace_hours` (node setting, default 24, 0 = off) is removed hourly; unmerged, dirty, active, Purrvisor and orphan worktrees are kept and listed with a reason by `GET /storage/worktrees` and in Settings → Storage ([architecture.md](architecture.md#worktree-lifecycle))
- [x] Storage usage and clean-up (Settings → Storage, `GET /storage/usage`, `POST /storage/cleanup`, `PUT /storage/settings`): size per category (DB, backups, repos, worktrees, scratch, accounts), the preview of what a clean-up removes and why the rest stays, Clean up now; old pre-migration backups are pruned to `deploy.backups_keep` (default 3) at clean start, never a pending or failed deploy's ([architecture.md](architecture.md#storage-clean-up))
- [x] Context guard: a kitten whose context is above `agents.context_guard_tokens` (node setting, default 120000, 0 = off) is compacted (or, before a new assignment or work dispatch, given a new session with a recap) before its next prompt is delivered, with a system line in its chat; a Purrvisor over it gets a hint in `work_complete`'s result ([architecture.md](architecture.md#context-guard))
- [x] Keep awake: a macOS node holds `caffeinate -i -w <pid>` while any cat turn or local task runs, releases it 30 s after idle; `keep_awake` setting (default on, Settings → Cat Trees), `keeping_awake` in `GET /info` ([architecture.md](architecture.md#keep-awake))

### Purrvisors
- [x] Work queue: a Purrvisor has an ordered queue of captured thoughts (Send now / Do next / Queue / Save for later, intent, source link), advanced only by explicit completion with a receipt; Work tab with drag reorder, edit, transfer, pause after current; "Queue this" on messages, Purrs and Hairballs; boop sources `project_idle` and `queue_drained`
- [x] Queue this selection: selecting text in a chat message, Purr or Hairball offers "Queue this selection" with the exact selection as an editable brief and a `source_ref` carrying the message's chat (`agent_id`) and the quoted excerpt (`quote`, `quote_truncated`); no backend change, the ref is free-form JSON. Selection menu on chat messages, chip under the text everywhere (Purr and Hairball cards keep their own right-click menu)
- [x] Open the source: a work item's source chip (row and receipt) opens the original message, Purr or Hairball, scrolled to and highlighted with its quote, read-only (never sends, patches or dispatches); old refs, a missing source and unopenable refs get a plain note. Not yet: highlighting the exact selected words inside the source (the whole message or card is highlighted and the quote shown above it); shared project backlog
- [~] Purrvisor settings: role/purpose context (AGENTS.md-like) with templates, project access, account, host node, limits and permissions (M4)
- [x] Purrvisor agent kind with multi-project access (M4)
- [x] Purrvisors have a primary project (first of their projects, at least one required) and an automatic worktree on it that is their cwd: small edits and commits happen there, it is never auto-merged or deleted. Changing the primary moves the cat on its next turn and keeps the old worktree and its memory. Untried against a real `claude --resume` after the move
- [x] Knowledge: a memory git repo (`<data>/memory`, markdown) with per-project and general logs (`log_note`, one line per entry, cat name on each) and shared manuals (`read_manual`); SQLite only holds the search index; `/knowledge/*` API, `log` and `manual` kinds in search, a Logs tab per project and a Knowledge page (brain icon) in the UI. Node-to-node sync of the repo is not built yet. Untried against real cats and a macOS build
- [x] Orchestration MCP tools: spawn_agent, message_agent, read_agent_transcript, merge_agent_work, list_nodes/accounts (M4)
- [x] Gated landing: `land_work` merges kittens in a temp worktree, runs the gate as a heavy task, fast-forwards local main only when green and unmoved; code kittens get `scripts/gate.sh` checks by default
- [x] One node-wide heavy queue (default 1 slot) for `land_work` checks and heavy runs: `land_work` answers "queued, position N" and re-merges onto a moved main when its check starts
- [x] Purrvisors pick each kitten's tools (`enabled_toys`, required allow-list, limited to what the Toybox offers kittens) and model/effort/context size at spawn; `list_toys`/`list_models`; `whoami` reports the model
- [x] Spawn limits (depth, children, budget) (M4)
- [~] Feed messages with images / rendered app screenshots (M4)

### Messaging between cats (see [messaging.md](messaging.md))
- [x] Phase 1: `cat_message` records and `from` attribution for the Purrvisor ↔ kitten traffic, `GET /agents/{id}/cat-messages` + `cat_message.created` event
- [x] Phase 2: `send_message`, `find_cats`, relations in `whoami`, reach rules, loop guard that raises a Hairball
- [ ] Phase 3: answer from the Messages tab, search, `flag` messages

### Images in chat (user → cat)
- [x] `POST /agents/{id}/messages` accepts `attachments: [attachment_id]` next to `text` (upload first with `POST /attachments`); the transcript row gets `image` content blocks
- [~] The provider adapter passes the images to the model (Claude: image content blocks); adapters without image input say so instead of dropping them silently (verified live with Claude and Copilot)
- [x] Composer: paste an image from the clipboard, drag and drop, and an attach button; thumbnails with a remove button above the input, kept in the per-cat draft
- [x] Chat shows the user's images in their bubble (click to enlarge); size and type limits with a clear error
- [x] Hairball reply field: `POST /feed/{id}/answer` accepts `attachments`; the reply field has paste, drop and an attach button with thumbnails (same widgets and limits as the composer); the asking cat gets them like a user message, or the answer is refused when its provider cannot take images
- [x] Uploaded png/jpeg images larger than `image_max_side` (default 1568 px) are downscaled on `POST /attachments`; the row records original and stored size
- [x] `send_message` accepts `attachments: [attachment_id]` (a screenshot a cat made can go to another cat); refused when the recipient's provider cannot take images
- [x] Spawn tasks: `POST /agents` and `spawn_agent` accept `attachments: [attachment_id]`; the kitten's first prompt row carries the images and the provider gets them. Unknown ids, too many or bad images, or a provider without image input are refused before the kitten is created (the UI spawn dialog has no image field; API/MCP only)

### Local models (see [local-models.md](local-models.md))
- [~] Phase 1: `ollama` provider account (protocol `local-llm`, added by the user, not a default); on-demand `ollama serve` with fixed memory settings (lease counting, idle stop, stop on quit), `GET/POST /local-model`, MCP tool `local_llm` that never falls back to a cloud model
- [~] Log in on a paired headless node from the app: "Log in on: node" in the wizard talks to the peer directly with a client built from `GET /nodes/{id}/credential` (memory only), shows its device code / paste-back field and install, falls back to this node with the reason (403/404/409); account cards show each peer's own `account_node` status. Widget-tested with fake nodes; not yet run against a real peer (deneb)
- [~] Sign in on a node (login once, slice 2): a **needs sign-in** chip on an account card is a button, "Sign in on <node>", that opens the login wizard on that node (a peer through its own client from `GET /nodes/{id}/credential`, never `?node=`). Widget-tested with fake nodes; not yet run against a real peer
- [~] Claude setup-token by default, with a meter node (login once, slice 3, Hybrid): the wizard's Claude default is the long-lived token (syncs sealed, every node with the CLI is ready); "Meter node: <node>" (on by default) adds a browser sign-in on the same node, which becomes the account's meter node (`meter_node_id`) and runs on that browser login; the other nodes copy its usage over `GET /mesh/usage/{account_id}` and run on the token. A ready chip of a Claude token account offers "Use <node> as the usage meter"; the meter node's chip says "· meter". Copilot's gh token syncs sealed (unchanged); agy and grok stay per-node logins. e2e-tested (two nodes, meter pull) and widget-tested; not yet run with real CLIs
- [~] Per-node account readiness (login once, slice 1): each node writes `ready` / `logged_out|error` (needs sign-in) / `token_pending` / `cli_missing` for every CLI account on itself (CLI lookup on that node, re-checked on `GET /accounts` and `GET /providers`, so an install needs no restart); the rows sync and the account card shows one colour-coded chip per node with the install hint or reason as tooltip. e2e-tested with two nodes and a fake CLI lookup; not yet seen on a real deneb
- [~] Add-account wizard installs a missing provider CLI: shows the exact `brew` command (macOS with Homebrew; grok, claude, copilot; agy has none), **Install** runs it via `POST /providers/{id}/install` from a fixed server table, then restarts the login. Tested with a fake runner; real brew runs untried
- [~] Add flow: pick "Local model" and a model; detects the binary (copyable `brew install ollama` hint + Check again), lists installed models, offers a confirmed download with progress, then adds the account; state chip, start/stop
- [ ] Later: provider/protocol for cats that run on the local model; credit-saving routing

### Switch a cat's account
- [~] `PATCH /agents/{id} {account_id}` switches the provider account (idle cats only, new provider session, system note, recap of the recent conversation in the first turn, model reset if invalid for the new provider)
- [~] Account chip next to the model chip on every cat, with a confirm dialog and a Stop-and-switch path
- [x] Balancing suggestions: deterministic Go ranking (no LLM) proposes moving idle cats off nearly spent accounts, credits that expire soonest used first; `GET /usage/suggestions`, `usage.suggestions` event, thresholds in `GET/PUT /settings/balance` (backend; UI by Pixel is a separate step)
- [x] Cross-provider moves when the cat keeps the same model (model-equivalence table: Claude alias/id → Copilot `claude-<family>-<major>.<minor>`; `keep_model` on the PATCH)
- [x] Automatic account at spawn: a new cat/kitten without an explicit account gets the account with the nearest usage reset that still has `spawn_min_free_pct` (default 25) free; the reason is returned (`account_choice`) and posted to the feed; the spawn dialog defaults to Automatic
- [x] Purrvisor tools `usage_suggestions` and `switch_account` for its own kittens
- [x] Weighted token cost per cat (`weighted_tokens`: input 1, output 5, cache read 0.1, cache write 1.25) as a dim "wtk" label in the kitten row; `spawn_agent` defaults code kittens to Sonnet (Opus for design/concurrency/flaky) and reports `model_reason`
- [x] Automatic switch on a usage limit: a turn that fails with `account_limit` (detected per provider, reset time parsed for Claude) moves the cat to the best other account (spawn ranking, same provider first) and runs the turn again; one switch per turn, never back onto a limited account, with no room the cat waits for the reset; purr + Purrvisor poke; opt-out `auto_switch` in `settings/balance` ([providers.md](providers.md#usage-limits); tests: `TestAutoSwitchOnAccountLimit`, `TestAutoSwitchNoHeadroomWaits`, `TestAutoSwitchOncePerTurn`)
- [ ] Later: keep the exact history when switching between two accounts of the same provider (copy the session file)

### Sandbox
- [~] Docker capability probe (`none` / `host` / `isolated`) (M3)
- [ ] Per-agent isolated docker daemon (rootless / sysbox / DinD) (later)
- [x] Container-detection default: no docker when node itself is in a container (M3)

### Canvas
- [~] Per-project canvas items: note, diagram (Mermaid), file view, agent terminal, image (M5)
- [~] Edges between items (M5)
- [~] Agents can add/modify canvas items via MCP (M5)

### Packaging
- [~] Docker image + compose example (M1)
- [~] All-in-one Meowstro.app: Flutter UI + Go node as login-item helper with tray icon (M6)

## Frontend (Flutter)

- [x] Project browsing API: file tree, file content and commit graph (branches/tags) of the replica on this node, for the project view's Files and Git tabs (M5)
- [x] Project view tabs (Canvas · Files · Git · Settings) with a lazy file browser and a metro-line commit graph; icon-only canvas toolbar; typing `/` in a chat no longer drops focus (the popup used to rebuild the input)
- [x] Project tabs round 2: branch/tag picker, commit details with per-file diff and "browse files at this commit", file-name and content search with line jump
- [x] Project browsing API, round 2: all branches/tags (`git/refs`), commit details and per-commit diff, search by file name or content (M5)
- [x] Edit the projects a cat has access to (`PATCH /agents/{id}` `project_ids`) (M4)
- [~] Project settings (cog on each project row): context, upstream/replicas, agent defaults, setup/test commands (M2)
- [~] ＋ buttons on Projects / Purrvisors / Kittens headers: add project, new Purrvisor, spawn agent (M2)
- [~] Composer with slash-command autocomplete, `@` mentions and `!` shell; custom commands from markdown (M2)

- [~] macOS app shell with three-pane layout (resizable) (M1)
- [~] Left pane: search, Hairballs and Purrs entries (each opens a feed in the main pane), projects, Purrvisors, kittens (M1)
- [~] Procedural cartoon-cat avatars (colors, markings, eyes) from seed (M1)
- [~] Center: chat view for agents/Purrvisors (M2)
- [~] Center: infinite canvas for projects (M5)
- [~] Usage/credit monitoring widget pinned at bottom of left pane (M4)
- [~] Right pane: diff / changed files for agents and feed items (M2)
- [~] Feed: answer questions, approve, view images (M4)
- [~] Node switcher / status badges (docker mode, online) (M3)
- [~] Settings (⚙ top-left of left pane): Accounts (add, log in per node, tokens) and Nodes (pairing key card with copy/rotate, add by URL + key, capabilities, docker mode) (M2/M3)
- [~] Account management and login terminal (M2)
- [ ] Android layout (single pane + bottom nav) (later)
- [ ] Windows / Linux / iOS / web (later)

- [x] Messaging UI phase 1: Chat / Messages tabs on every cat screen, sender avatar and name above cat-to-cat prompts in Chat (see [messaging.md](messaging.md))

## Ideas / backlog

- Notifications (macOS, Android push) for feed items
- Agent templates / role prompts
- Cost dashboards per account
- Cat adoption screen: re-roll an avatar, keep favourites
- Import/export a project (DB + repo bundle)
- [x] Configurable storage location (`GET/POST /storage`, Settings → Storage): move DB, repos, worktrees and scratch dirs to e.g. `~/meowstro`; worktrees, stored paths and Claude session folders are repaired (tested with real git; Claude session-folder rename unverified)
- [x] Repair after a manual move (copy, rsync, Docker volume remount, backup restore): `serve` re-points stored repo/worktree paths at the current data dir and runs `git worktree repair` at every start; `meowstro repair` does the same on demand (tested with real git)
- [x] Toybox: per-kind default toys (MCP tools) in settings, per-cat override on the new-cat screen
- [x] Interactive xterm canvas terminals (real shell over `/ws/pty`)
- [x] Copilot model list (via ACP) and reasoning effort
- [x] Google Antigravity (`agy`) provider: headless stream-json turns with `--dangerously-skip-permissions`, conversations as sessions, `agy models` list, login via `agy login --no-browser` (file token storage, no keychain), usage meter from `agy usage --json`. Verified with a real kitten on agy 1.5.31 (Meowstro MCP tools, shell, background-task wake-up); the stream shape for long turns and tool errors is only partly seen (see providers.md)
- [x] Grok Build (`grok`) provider: per-turn headless `streaming-messages-json` turns (session id chosen with `-s <uuid>`, resume with `-r`), Meowstro MCP via a project `.grok/config.toml` + `--trust`, login wizard on a PTY (`grok login --device-auth`, done when `grok whoami --format json` says authenticated), `grok models` list, Litter box row with the meter from `grok usage --json` (or the reason it is unavailable). Built and tested against a fake `grok` and what the real 2.0.31 binary does signed out; **never run signed in** (see providers.md for the unverified list)
- [x] Blue pulsing status dot for cats with running background tasks
- [x] Litter box (usage meter) shows why a meter is unavailable; node.log
- [x] MCP servers: a node-local registry of the user's own MCP servers (stdio or http, e.g. Playwright for a personal browser), defined in Settings → MCP servers or via `/mcp-servers`; enabled per cat or as a project default (`settings.mcp_servers`); supported on Claude and Copilot cats. The UI refreshes on `mcp_servers.changed`. Verified end to end with a Playwright server on both providers (see [mcp-tools.md](mcp-tools.md), [api.md](api.md))
- [x] Project activity dot: a project row shows orange (a cat has a hairball), green (a cat is thinking), blue (tasks running) or grey (idle)
- [~] Restart coordinator: the Purrvisor toy `request_deploy(reason)` queues a deploy. The node batches requests and asks the user once ("Restart now?") when no cat is mid-turn and the heavy queue is empty. On yes it backs up the DB (`VACUUM INTO` plus integrity check; it aborts if that fails), fast-forwards the deploy checkout and starts `scripts/install-mac.sh` detached. The next node start then checks the install log, version, schema and `gh auth` and reports to the requesters, raising a Hairball on failure ([architecture.md](architecture.md#restart-coordinator)). Tested with a fake installer; the first real run is untried
- [~] One-call full shutdown: `POST /admin/shutdown` and the Purrvisor tool `shutdown_app` quit the UI and node (optionally relaunching); `scripts/install-mac.sh` uses it. Tested with fakes only; the real kill and relaunch is untried (see [architecture.md](architecture.md))
