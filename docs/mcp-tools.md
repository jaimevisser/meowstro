# MCP tools

Every agent session gets a **`meowstro` MCP server** injected by the node (stdio proxy or loopback HTTP; see [providers.md](providers.md#protocols) for how each adapter registers it). It is how agents talk to Meowstro instead of to the user's terminal. Tools are identified by name, e.g. `mcp__meowstro__ask_user` in Claude.

Status: **design, not final.** Parameter lists show intent, not a frozen schema.

## Scope and security

- **A** = every agent. **P** = Purrvisors only (agent kind `purrvisor`). The tool list a session sees is filtered by kind; calls outside scope return `forbidden`.
- A per-agent random token binds each connection to one agent, its project set (`agent_project`) and worktree; it is valid only while the agent runs ([auth.md](auth.md#agents--node)). Project, worktree and task arguments are checked against that binding.
- Policy limits apply server-side: `max_children`, `max_depth`, concurrent tasks, output sizes, attachment sizes, rate limits.
- Every call is written to `event` (audit + UI stream). Tools never return secrets (account tokens, node keys).
- Errors are structured `{code, message, hint}` so agents can recover (`not_found`, `forbidden`, `limit_reached`, `node_unreachable`, `needs_user`).

## Notifications ("pokes")

Agents should **not** block, sleep or poll. Instead the node *pokes* an idle agent by sending a short message into its session (Claude headless: stream-json user message; ACP: `session/prompt`), or queues it until the next turn boundary if the agent is mid-turn. Pokes are generated for:

| Source | Poke |
|---|---|
| background task trigger | "Task `tests` exited 1 after 4m12s. Last 40 lines: …" |
| user answered a feed question | "User answered: Approve" |
| child agent changed state (Purrvisor) | "Biscuit finished: summary …" / "Pixel is asking: …" |
| watched cat boop | "Boop! \"Gearbox done\": Gearbox reached 112,000 context tokens (limit you set: 100,000)." / "Gearbox finished its turn, no tasks running." + prompt |
| scheduled boop (wake-up) | "Boop! \"Boss wake-up\" was scheduled for you." + prompt |
| peer node lost / failover | "lab-box unreachable; tasks lost: dev-server" |

Pokes are truncated; the agent pulls details with the read tools below.

## Context and status (A)

| Tool | Purpose |
|---|---|
| `whoami(include?)` | slim by default: `id, name, kind, context_tokens, context_window` (the model's window; omitted when unknown, never 0), `capabilities {git, gh, browser, in_container, docker only in a container}`, `permissions {can_merge, can_spawn, can_message, can_add_projects}`, `projects[{id,name}]`, `model {provider, model, effort}`, `limits {max_children, max_depth}` (Purrvisor only; the effective numbers `spawn_agent` enforces), `branch`/`worktree_path`/`changes` (kittens), and `parent`/`children`/`siblings` (`{id,name}`) only when non-empty. `include: ["context"]` adds your role text (`context`), `include: ["all"]` returns the full legacy shape (`agent`, `model` incl. `model_source`, `node`, `capabilities`, `max_children`, `max_depth`, `relations`) |
| `set_status(text, state?)` | short status line shown under the agent in the left pane (`working`/`waiting`/`blocked`) |
| `report_done(summary, needs_review?)` | declare the work finished and mark the agent `done`. The report keeps two parts apart: **reported** (your `summary` and `needs_review`, as you said them) and **observed** (what Meowstro saw: the worktree's branch and HEAD, uncommitted files, files changed against the base with +/- lines, and your recent finished background tasks as `task_id`, `state`, `exit_code`, `started_at` and `assignment_id` when bound). Task commands are never included, since they can carry secrets. An unreadable part is marked, not hidden: `git_unavailable` (reason) when the worktree state cannot be read, `checks_unavailable` (reason) when the tasks cannot be read; an empty `checks` list means none was observed. Observed is never a verdict: a task exit code is not "verified". The delivered text lists tasks bound to the verified assignment apart from other tasks (informational), and omits empty reason parentheses, and an empty diff is reported as `0 files changed`, never as "no need to review". Start times are facts only; nothing infers verification from commit times. The reply carries `reported`, `observed` and `verification` (`{state, reasons}`; `escalate`/`escalate_reason` when the assignment keeps failing). `verification` is the cat's active assignment's verification (`state` none \| verified \| unverified \| reviewed, `reasons`, per-check `checks`, `revision`): see `GET /agents/{id}/verification` in [api.md](api.md). `verified` needs every declared check to pass at the clean HEAD it ran on, for this assignment, with the worktree clean now; `review` and `research` are only `reviewed` after `ack_assignment`. Verification is separate from the agent's status and approvals, which do not change. The summary is also stored on the assignment as `reported` (with `at` and `head`, the clean HEAD only): a claim shown beside the verification, never a verdict, written to the assignment active when your current turn started. With a live Purrvisor parent nothing is posted to the user's feed: the Purrvisor gets a `report` cat message (poked per `notify_on`) with the summary and the observed lines, and reviews it itself. Without one: a feed `purr` whose body is the summary and the observed block (and a diff item if there are changes) Its `verification` is that of the assignment the summary was recorded on. If a newer assignment has since become active, that verification carries `superseded: true` (and `assignment_seq`) and the delivered text says `Assignment #n superseded`; the newer assignment's verdict is never shown with it. |

| `send_message(to, text, kind?, reply_to?)` | message another cat (name or id; an ambiguous name is refused with the matches listed). `kind`: `note` (default) or `answer`; `prompt` only to your own children. Reach: parent/child and siblings always; a Purrvisor to any Purrvisor and to kittens on projects it can access; a kitten to others only on a shared project (else "ask your Purrvisor <name> to relay"). Refused for yourself and ended cats. Recorded as a cat message, delivered attributed ("Message from X: …") with a trailing `[message id: <id>]` line (use it as `reply_to`); the supervising Purrvisor of a kitten gets a read-only copy (API only, not in its chat). At most 10 per sender per minute ("slow down", no record). Two peers (not parent/child) that exchange 12 messages without outside input (user chat, their Purrvisor, a third cat) are paused and the user gets a "look stuck in a loop" Hairball (`Let them continue` / `Keep paused`); hierarchy traffic is never paused |
| `local_llm(prompt, system?, max_tokens?)` | ask the small local model (Ollama, free, slow, 4B): `{text, model, ms}`. Only offered on a node with a local model account (provider `ollama`); on by default for Purrvisors, off for kittens until the user enables it in the Toybox. Starts the server on demand and stops it after the idle time; one request at a time (a second caller waits up to 60 s). `max_tokens` defaults to 512 and is capped at 2048; the context is fixed at 4096, a prompt that does not fit is an error, never truncated. Never falls back to a cloud model: a missing account, binary, server or model (`ollama pull <model>` hint) is a one-sentence error |
| `find_cats(project?, name?)` | directory of live cats: `id, name, kind, status, status_text, parent {id,name}, projects [names], branch, files_changed, relation (parent\|child\|sibling\|same_project\|other), can_message` |
| `list_agents(project?)` | other agents on the same project (name, branch, status, files touched) to avoid collisions. Rows add `context_tokens` (last call's input of the current session) and `context_window` (the model's window, when the provider reports it). Both are omitted when unknown (0), so an absent key means unknown, never zero. The window is the stored value only, without `whoami`'s model-name fallback. Rows of cats with an active assignment add `verification` (state) and `verification_reason` (its first reason); both are omitted otherwise. Rows also carry `reuse` (`fresh` \| `reuse` \| `compact` \| `new` \| `busy`; omitted when the size is unknown) and `reuse_reason` (only for `compact`, `new` and `busy`): what to do with the kitten's context before new work. `compact` and `new` appear only for an idle or done kitten with a committed tree (otherwise `busy`), and a provider that cannot compact (Copilot) gets `new`. Send `/compact` or `/new` through `message_agent` as advised. The field is omitted when the context size is unknown or, for `compact`/`new`, when the worktree's git state cannot be read. Thresholds: see `GET /agents/{id}` `reuse` in [api.md](api.md) Rows of a cat whose active assignment is review, research or has no checks are decided from the assignment alone (no git or task reads). |

The toys `send_message` (group Talking) and `find_cats` (Basics) are on by default for both kinds. A kitten spawned with an explicit `enabled_toys` allow-list (or an existing one) only gets them when they are listed: edit its settings to add them.

## Talking to the user (A)

| Tool | Purpose |
|---|---|
| `ask_user(question, options?, attachments?, blocking?)` | a kitten with a live Purrvisor parent sends the question to that Purrvisor (poke; it answers with `message_agent` or escalates); the question is recorded as a `question` cat message; otherwise creates a Hairball `question` feed item; returns immediately — the answer arrives as a poke (`blocking: true` only for short waits) |
| `post_purr(markdown, title?, attachments?)` (alias `post_to_feed`) | progress update with optional images, shown in the user's Purrs feed (never blocks, no notification). `markdown` is required (the schema says so and forbids other properties); `text`, `body` or `message` are accepted as aliases (logged), and no usable body is rejected with an error and logged (a purr used to be stored with an empty body titled "Message"). `title` is plain text; the server strips any markdown from titles (of purrs and questions), collapses them to one line and cuts them to ~80 characters |
| `request_review(message?)` | review of the current worktree changes. With a live Purrvisor parent the Purrvisor gets a `review` cat message with the message and changes summary (no feed item); otherwise a feed `diff` item; user can approve, comment, discard (comments are poked back) |
| `attach_file(path, mime?)` | store an image/file from the worktree as an `attachment`, returns `attachment_id` for use in the tools above |
| `screenshot(target, wait?)` | capture a rendered page/app: `target` is a URL, a task port (`task:<id>:3000`) or a window; returns an `attachment_id`. Needs a headless browser; capability-gated |
| `preview_url(task_id, port)` | proxy a port of a background task through the node and return a URL the user can open (works across nodes) |

## Background tasks (A)

Long-running CLI work that must not block the agent. Behaviour and wake-up semantics: [architecture.md](architecture.md#background-tasks-non-blocking-terminals).

| Tool | Purpose |
|---|---|
| `task_start(name, command, cwd?, env?, wake_on?, detached?)` | run in a PTY in the worktree, return immediately with `task_id`. `wake_on`: `{exit, match: regex, idle_secs, timeout_secs}` |
| `terminal_send(text, enter?, wait_secs?, item_id?)` | type into the agent's **shared canvas terminal** (a real shell in its worktree that the user sees and can type in too; created on first use) and return the output once it goes quiet. Raw control characters (`\u0003`) with `enter=false` |
| `terminal_read(lines?, item_id?)` | recent scrollback of that terminal, including what the user typed |
| `task_list()` | the agent's tasks with state, exit code, runtime |
| `task_status(task_id)` | state, exit code, runtime, last N lines |
| `task_output(task_id, since?, tail?, grep?)` | cursor-based incremental read; returns the next cursor |
| `task_send_input(task_id, text)` | answer a prompt, send Ctrl-C |
| `task_stop(task_id, signal?)` | terminate |
| `task_wait(task_id, timeout)` | bounded wait (capped; discouraged) |

## Git and worktree (A)

Agents use plain `git` in their worktree for everyday work. These tools cover what needs the node (credentials, mesh, upstream drivers) so agents never see upstream tokens.

| Tool | Purpose |
|---|---|
| `checkpoint(message?)` | WIP commit + push to the mesh checkpoint ref so work survives node loss ([sync.md](sync.md#agent-ownership-leases-and-failover)) |
| `get_diff(agent_id?, path?, stat?, patch?, exclude?)` | diff of the worktree vs base (also for a child's worktree if Purrvisor). Default: when the whole patch is small (<= 3 KB) it is returned as plain text; otherwise only `{files: [{path, added, removed}], hint}` ("N lines changed in M files; pass `path` ... or `patch: true` ..."). `path` (file or directory): that path's patch as plain text (cap 60 KB). `patch: true`: the whole patch as plain text, capped at 20 KB; a cut says how many lines are left. `stat: true`: only `{files}` with +/- counts. `exclude`: list of paths or globs (`*.lock`, `docs`) left out of any mode. No changes: the text `no changes`. The diff covers only what is not yet in the default branch (merge-base based, same as `Agent.changes`). The UI uses `GET /agents/{id}/diff`, unchanged |
| `sync_upstream()` | fetch from the upstream or a mesh peer and report divergence |
| `push_branch(remote?)` | push the agent's branch via the node's upstream driver |
| `open_pr(title, body, base?, draft?)` | open a PR through the upstream driver (GitHub PR or GitLab MR through the project's repo credential, else `gh`); returns URL. Policy may require user approval first |
| `rebase_onto(ref)` | rebase the worktree onto a ref, reporting conflicts rather than leaving a half-done state |

## Canvas and project knowledge (A)

| Tool | Purpose |
|---|---|
| `canvas_list(project?, id?, type?, q?, layout?)` | **index** of the canvas, two-step read: `{items: [{id, type, title, bytes}], edges?}` with no content and no geometry. `title` is the item's title, else the first line of a note, a file's name, a diagram's first line or the type (max 60 chars); `bytes` is the size of a note's text or of the item's data. `type` filters by item type, `q` by title substring (case-insensitive). Then `canvas_list(id)` returns that one item in full (notes `{id, type, title, text}`, others keep their `data`; `layout: true` adds x/y/w/h/z and `project_id`); an unknown id is an error. `edges` and `terminal_note` appear only when there are some. `updated_at` is not exposed (not in the item model). The UI uses the REST canvas routes, unchanged |
| `canvas_add(type, data, x?, y?, w?, h?)` | add `note` / `diagram` (Mermaid) / `file` (path+ref) / `image` (attachment) / `terminal` (task or agent) |
| `canvas_update(id, data?, pos?)`, `canvas_remove(id)` | edit or remove items |
| `canvas_link(from, to, label?)` | add an edge |
| `project_info(project?)` | upstream, default branch, replicas per node, recent agents; canvas notes tagged `memory` are returned as project knowledge |
| `search(query, scope?)` | FTS across transcripts, feed, canvas for the agent's projects, plus the memory logs (`kind: log`) and manuals (`kind: manual`) |
| `log_note(text, scope?)` | all cats. Append one line `HH:MM > [Cat] text` to today's file of the memory repo: `scope=project` (default) → `projects/<project dir>/log/YYYY-MM-DD-<cat>.md` of the cat's project (a Purrvisor: its primary project; no project at all → `general`), `scope=general` → `general/log/`. One fact per line, at most 400 characters: newlines become spaces and a longer text is cut, the result says `truncated: true` and the kept length. Empty text is an error. → `{logged: true, scope, project, id, truncated, kept_chars?}` (`scope` is `general` when the cat has no project; `id` is the entry id `<file>:<line>`; `kept_chars` = 400 only when cut). For decisions, gotchas, "this failed because...", not every interaction. Kittens log before they finish or are `/new`'d |
| `read_manual(name?)` | all cats. No name: the index, one line per manual `name: description` (generated from the files, so it is always complete, plus the repo's `manuals/README.md` text at the top). With a name: that manual's markdown. Unknown name: an error listing the known names. No filesystem access needed, so it works when the repo lives on another node |

## Time (A)

| Tool | Purpose |
|---|---|
| `create_boop(prompt, in_secs?, name?, source?, config?)` | poke myself later instead of sleeping: `in_secs` seconds from now makes a one-time boop (`schedule` source, `{kind: once, at}`), **deleted after it fires** (re-check CI, wait for a task). Without `in_secs`/`config` it is a standing `node_start` boop that pokes me about 5 s after every node start (e.g. to check which cats need to continue); `source: schedule` + `config` (same as `POST /boops`) makes a recurring one. `source: cat_context` + `config {agent, tokens}` pokes me when that cat reaches `tokens` context tokens (re-arms below the limit); `source: cat_idle` + `config {agent}` when it ends its turn with no background tasks running (fires at once if it already is idle). Both are one-time by default (`once: false` keeps them); `agent` = id or name, only myself or my own children (use these instead of polling `list_agents`). Delivered as `Boop! "<name>" was scheduled for you.` + prompt (name defaults to "<cat> wake-up" / "<cat> boop"). Returns the boop. `list_boops()` lists mine, `delete_boop(id)` removes one of mine (cancels a pending wake-up). Boops are also managed in the UI (Purrs > Boops) |

## Orchestration (P)

| Tool | Purpose |
|---|---|
| `list_projects()` | projects the Purrvisor may access, with replicas and open agents |
| `list_nodes()` | peers with status, capabilities (docker mode, browser), load, accounts available |
| `list_accounts()` | provider accounts usable on each node, with current usage/headroom ([providers.md](providers.md)) |
| `spawn_agent(project, task, assignment?, preset?, enabled_toys?, mcp_servers?, name?, node?, account?, branch?, model?, effort?, context_size?, failover?, notify_on?)` | `assignment` is opened before `task` is delivered; its goal defaults to `task`, its kind to `code`. `scope` (what the kitten may touch) and `acceptance` are delivered in its brief. Declare `checks` (`{label?, command}`): the kitten verifies by running exactly those commands at the worktree root with `task_start` (a run under another command or cwd does not count). Create a kitten in its own worktree on a chosen/auto-selected node. **Give `preset` and/or `enabled_toys`** (one is required). `preset` is a least-privilege toy set: `researcher` (reads code and the web, no edits, no shell), `implementer` (edits, shell and background tasks, no web), `tester` (shell and background tasks, no edits), `reviewer` (reads code and changes, no edits, no shell), `documenter` (edits docs, no shell). Each preset is **capped by the user's kitten policy**: a tool the user switched off for kittens is dropped, not granted, and listed back as `dropped_by_policy` in the reply. `enabled_toys` is an explicit allow-list of the toys (Meowstro tools and `builtin_*` provider tools) the kitten gets; it is **unchanged** and, when a preset is also given, **combined with it by union** (preset ∪ enabled_toys, both capped by the policy; an explicit toy the user does not offer is refused, as before). Without a preset, `enabled_toys` works exactly as before. The locked essentials (`whoami`, `set_status`, `report_done`, `ask_user`, `log_note`, `read_manual`) are always on, so `[]` means essentials only. The result is stored as the kitten's `settings.enabled_toys` and beats `disabled_toys` and the Toybox defaults; toys added in later versions stay off. `model`/`effort`/`context_size` are checked against the account's provider (see `list_models`); left out they come from the node's defaults. `mcp_servers` is an optional list of names from the node's user-defined MCP server registry (e.g. `playwright`), stored as the kitten's `settings.mcp_servers`; unknown names are refused with the list of known ones. A Purrvisor can only enable servers, never define them (no tool exists for that; the user manages them in the UI, see [api.md](api.md) `/mcp-servers`). Their tools show up in the kitten's chat as `mcp__<server>__<tool>` and are not governed by `enabled_toys`. `notify_on: done \| question \| all \| none` controls pokes back to the Purrvisor |
| `shutdown_app(restart?, force?)` | shut down the whole app (UI and node, same as `POST /admin/shutdown`); `restart: true` relaunches it afterwards (use after `scripts/install-mac.sh --no-open`). Refused with `{status: "refused", busy: [{id, name, status}]}` while any other cat is `working`/`waiting`, unless `force: true`. Your own turn is cut off with everything else: `post_purr` first, call it last. Purrvisor-only toy (on by default, not offered to kittens). |
| `list_toys()` | the toys a kitten may be given through `enabled_toys` (name, group, description, providers), the always-on essentials, and the `presets`: each with its full `toys` and `granted` (the toys the user offers kittens; the rest are dropped by spawn_agent) |
| `list_models(account?)` | models, effort levels and context sizes available on an account (default: the Purrvisor's own), plus the node's kitten defaults |
| `list_agents(filter?)` | all agents it spawned (or any in its projects) |
| `compact_self()` / `new_self()` | Purrvisor only (kittens do not see them). Queues `/compact` resp. `/new` for the calling Purrvisor to run right after its current turn ends (and after any prompts already queued), through the normal slash-command path. Refused (one sentence, "commit and write your notes first") while the Purrvisor has a running task or a pending approval. Calling again before the turn ends keeps one queued command (the last call wins); `/stop` or a cancel drops it. The result says plainly that the command runs after this turn: finish with a short note, and keep what you must remember in docs, the canvas or memory |
| `message_agent(agent, text, kind?, reply_to?, assignment?)` | send a message into a child's session (queued if mid-turn). Stored as a cat message from you (`kind`: `prompt` default \| `answer` \| `note`; `reply_to`: a cat message id). `assignment` (`{goal?, kind?: code \| review \| research, scope?, acceptance?, checks?: [{label?, command}]}`, `prompt` only; goal defaults to `text`) opens the child's next assignment before the message is delivered and closes the previous one; without it nothing changes the assignment. After 3 failed or interrupted check runs or 3 reports in a row on a checked code assignment without passing checks, you get one `flag` message from the child saying so: re-scope the assignment, replace the kitten, or `ask_user`, instead of sending it back again. After 3 failed or interrupted check runs or 3 reports in a row on a checked code assignment without passing checks, you get one `flag` message from the child saying so: re-scope the assignment, replace the kitten, or `ask_user`, instead of sending it back again. A child's runs bind to the assignment active when they start; the child's chat shows you as the sender. The `spawn_agent` task is a `prompt` from you the same way. If `text` starts with a known slash command (`/new`, `/compact`, …) it runs as that command in the child, as `POST /agents/{id}/messages` does; an unknown `/x` is sent as a normal message |
| `ack_assignment(agent, note?)` | acknowledge a child's active `review` or `research` assignment after reading its result: state `reviewed`, recording you and the time. Refused for `code` assignments (they verify on checks) and for closed ones. Your name is the `by` |
| `read_agent_transcript(agent, before?, since_seq?, limit?, full?)` | a child's chat, oldest first: the last 30 messages by default. `before` (a seq) pages back to older messages; tool results are cut to 500 characters unless `full` |
| `stop_agent(agent_id, reason?)` | cancel a child |
| `merge_agent_work(agent_id, strategy?)` | merge or open a PR for a child's branch, or for your own (`agent` = your own name or id: the Purrvisor's primary-project worktree branch) (policy: may require user approval). Without `can_merge` it returns `{status: needs_user_approval, feed_id}` and a diff hairball for the child (`diff_ref` has `requested_by` = your id and `action: "merge"`). **You do not need to call again**: when the user answers, Approve runs the merge and you are poked with the outcome ("User approved; merged <child>'s work into <default> (<branch>)", or the merge error / "nothing to merge"); any other answer (e.g. Request changes) does not merge and you are poked with the answer. Calling again while that request is open returns the same `feed_id`; after it is answered a new call asks again. When nothing is left to merge it returns `nothing_to_merge` and does nothing; `report_done`/`request_review` notifications to a Purrvisor say "nothing unmerged (all merged to <branch>)" in that case |
| `add_project(upstream\|node_project)` | import a project (always raises a feed approval first) |

## Delivery notes

- Tool output is compact JSON. List tools (`list_agents`, `find_cats`, `canvas_list`) leave out empty fields, and long status text is cut to 120 characters.
- `post_to_feed` is a hidden alias of `post_purr`: it still works if called, but is not listed in `tools/list`, which keeps every cat's context smaller.
- The server is stateless per call; state lives in SQLite. for a remote agent/node is forwarded over the mesh, so Purrvisors on the homelab can drive agents on the Mac.
- `ask_user`/`post_to_feed` also fire OS notifications through the UI when configured.
- Adapters that cannot take MCP servers can use the same operations through a small CLI shim (`meowstro-tool <name> <json>`) placed on the agent's PATH; same auth, same scopes.

## Memory tools (`log_note`, `read_manual`)

Both are on for every cat (kittens too) and locked (not toys that can be switched off, also with an `enabled_toys` allow-list), and descriptions stay one short line each (the size guards in `compact_test.go` apply; a raise is called out in the commit). The base context carries one line for all cats: log decisions/gotchas/failures with `log_note` (kittens before finishing or being `/new`'d), `search` before rediscovering something, `read_manual` (index) when a task or error matches. Manuals are not loaded by default. Storage and sync layout: `docs/architecture.md` "Memory repo".
