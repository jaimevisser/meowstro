# API (v1)

JSON over HTTP plus one WebSocket for live events. Used by the Flutter client and by peer nodes. All JSON keys are `snake_case`; ids are ULID strings; times are unix milliseconds. Errors: HTTP status + `{"error": {"code": "not_found", "message": "…"}}`.

## Auth

- **Local listener** (default `127.0.0.1:7777`): `Authorization: Bearer <local token>`. The token is generated on first start and stored at `<data>/local-token` (mode 0600); the macOS app reads it from there. Show it with `meowstro token` (Docker: `docker compose exec meowstro meowstro token`); it can be disabled when OIDC is configured.
- **Pairing key**: `Authorization: Bearer <pairing key>` from `<state>/pairing-key` (`meowstro pair`), used by other nodes. Same API access as the local token, except `GET /pairing` and `POST /pairing/rotate` answer `403` to it. 10 wrong credentials from one address within a minute answer `429` for the rest of the minute.
- **OIDC listener**: `Authorization: Bearer <JWT from the configured issuer>` (see [auth.md](auth.md)).
- `GET /healthz` is open. For WebSockets pass `?token=` (browsers/Flutter cannot set headers on every platform).

## Objects

```jsonc
Node     {id, name, is_self, url, status: "online|offline", capabilities: {os, arch, in_container, docker: {mode: "none|host|isolated"}, git, gh, browser}, last_seen_at}
Account  {id, provider, protocol: "claude-headless|copilot-cli|agy-cli|acp|fake|local-llm", label, command, credential_kind: "token|login",
          settings: {} (provider specific, e.g. ollama {model, idle_stop_secs}), nodes: [{node_id, node_name, status: "ready|logged_out|error"}]}
Project  {id, name, upstream_kind: "none|github", upstream_url, default_branch, context, settings: {}, agent_count,
          replicas: [{node_id, node_name, synced_at}]}
Agent    {id, name, kind: "agent|purrvisor", avatar_seed, project_id, project_ids: [], parent_id, parent_name ("" if none; resolves archived/ended parents), node_id, node_name,
          account_id, account_label, status: "idle|working|waiting|done|failed", status_text, branch, worktree_path,
          context, settings: {}, changes: {files, added, removed}, tasks_running, supports_images: bool (the account's provider can take images in chat), created_at,
          context_tokens: int (total input tokens of the LAST model call of the current session = how full the context is; 0 = unknown / no turn yet / after `/new` or an account switch; a turn that reports no context, such as `/compact`, keeps the previous value),
          tokens_total: int (input+output+cache tokens of all recorded turns, last 90 days; 0 = none/unknown)}
Message  {id, session_id, agent_id, seq, role: "user|assistant|tool_call|tool_result|system|usage",
          content: [{type: "text", text} | {type: "usage", input, output, cache_read, cache_write, context, model} | {type: "tool_use", name, input} | {type: "tool_result", text} | {type: "image", attachment_id}], created_at,
          from?: CatRef   // only when another cat sent it (not the user); resolved at read time, also for ended cats}
CatRef   {id, name, avatar_seed, kind: "agent|purrvisor"}
CatMessage {id, from: CatRef, to: CatRef, kind: "prompt|answer|question|report|review|note|flag", text (markdown), reply_to ("" if none),
          chat_message_id ("" if none; the transcript message that delivered it), created_at, cc: [CatRef]}   // cc: supervising Purrvisors that see a copy (always an array); see messaging.md
FeedItem {id, agent_id, agent_name, avatar_seed, kind: "question|message|approval|diff", title (one plain line: the server strips markdown, collapses whitespace and cuts to ~80 chars on creation), body, options: [], diff_ref,
`diff_ref` of a diff item is `{agent_id, base, ...}`; when a Purrvisor asked for a merge (`merge_agent_work` without `can_merge`) it also has `requested_by` (the Purrvisor's agent id) and `action: "merge"`: answering `Approve` on `POST /feed/{id}/answer` then merges the work and pokes the Purrvisor with the result (the item's own cat is not poked); any other answer only pokes the Purrvisor.
          attachments: [attachment_id], state: "open|answered|dismissed", answer, created_at}
CanvasItem {id, project_id, type: "note|diagram|file|terminal|image", x, y, w, h, z, data: {}}    // data: note {title,text}; diagram {title,mermaid}; file {title,path,ref}; terminal {agent_id|task_id}; image {title,attachment_id}
CanvasEdge {id, project_id, from_item, to_item, label}
Task     {id, agent_id, name, command, cwd, state: "running|exited|failed|killed|timeout", exit_code, started_at, ended_at}
Usage    {account_id, label, windows: [{window, used, quota, percent, resets_at}]}
Command  {name, args, description, scope: "both|agent|purrvisor", handler: "ui|node|provider|prompt"}
Provider {id: "claude|copilot|fake", name, description, dev: bool, installed: bool, cli_path, install_hint, models, efforts, contexts: [{id, name}],  // id "" = default; empty list = unsupported
          methods: [{id, name, description, default: bool}]}
Login    {id, provider, method, label, account_id, state: "starting|action|verifying|done|failed|cancelled",
          step, action: null | {type: "open_url", url, paste: bool, prompt}
                             | {type: "device_code", url, code}
                             | {type: "paste_code", prompt}
                             | {type: "install", hint},
          message, error, ws}
```

## REST (`/api/v1`)

| Method & path | Purpose |
|---|---|
| `GET /info` | `{node: Node, version}` |
| `GET /nodes`, `POST /nodes` `{url, key?}` (`token` accepted as an alias; `key` is the peer's pairing key, `url` must be http(s); a wrong key answers `400` "the peer rejected the pairing key"), `PATCH /nodes/{id}` `{name}` | list peers, add/pair a peer, rename a node (the local node keeps its new name across restarts; a peer is only relabelled locally) |
| `GET /accounts`, `POST /accounts` `{provider, protocol, label, command?, credential_kind, token?}` | provider accounts |
| `PATCH /accounts/{id}` `{label?, command?, settings?}`, `DELETE /accounts/{id}` | edit/remove. `Account.settings` (free-form JSON, replaced as a whole) holds provider specific settings. The local model is an account with provider `ollama` (protocol `local-llm`, `command`, `settings {model, idle_stop_secs}`): it needs no login (ready on creation), serves only the `local_llm` tool and is rejected wherever an agent harness is needed (400 when spawning a cat or switching `/account` to it). Removing it stops the server this node started |
| `GET /local-model` | `{account_id: id\|null, state: "stopped\|starting\|ready\|stopping\|error", model, started_by_us, idle_stop_in_secs, error}`; `account_id: null` = no local model account on this node, the service is inert |
| `POST /local-model/start`, `POST /local-model/stop` | start the server now (it still stops after the idle time) / stop it; both return the status. 400 with a one-sentence reason (no account, binary missing, did not come up, in use, not started by Meowstro) |
| `POST /accounts` for a local model | `{provider: "ollama", protocol: "local-llm" (optional, implied), label, command?, settings: {model, idle_stop_secs?}}`: no login, no token; the account is `ready` at once. `400` when `settings.model` is empty or missing, or when `protocol` is not `local-llm` for provider `ollama` (or `local-llm` is used with another provider). Adding it starts and downloads nothing |
| `GET /local-model/setup` | what the "add a local model" UI needs; works with no account. `{binary: {found, path, install_hint}, models: [{name, size_bytes, installed: true}], suggested: [{name, size_gb, note, installed}], state, pull}`. `binary.found` is false when `ollama` is neither on PATH nor at `/opt/homebrew/opt/ollama/bin/ollama` (`path` is then `""`; `install_hint` is always `"brew install ollama"`; Meowstro never runs brew). With the binary found, `models` are the installed models, read through a short-lived lease (starts the server, `GET /api/tags`, releases; the idle timer stops it again); if the server cannot be started `models` is `[]` and `state` is `"error"`. `suggested` is a small built-in list, `qwen3:4b-instruct` ("no reasoning, fits in 4 GB") first and `qwen3:4b` last ("reasoning, slow"), `installed` true when the model is in `models`. `pull` is the current/last pull status (same shape as the `local_model.pull` payload) or `null` |
| `POST /local-model/pull` `{model}` | download a model through Ollama (`/api/pull`). `202` with the pull status `{model, state: "pulling", completed, total}`; one pull at a time. The click on "Download" is the consent: nothing else ever pulls. Progress arrives as WS `local_model.pull`. `400` (one sentence) when `model` is empty, the binary is missing or the server does not come up; `409` when a pull is already running. Uses the account's `command` when an account exists, else the detected binary |
| `DELETE /local-model/pull` | cancel the running pull (partial data stays in Ollama's store and resumes on the next pull); `200` with the pull status (`state: "error"`, `error: "cancelled"`), `404` when no pull runs |
| `POST /accounts/{id}/login` | start login PTY on this node → `{ws: "/ws/pty/<id>"}` |
| `GET /agents/suggest-name` | `{name}`: a random funny cat name not used by a live agent |
| `POST /agents/{id}/project` `{project_id}` | attach a project-less agent to a project (creates a worktree) or detach with `""`; only agents started without a project (`settings.cwd = "scratch"`) can switch |
| `GET /attribution`, `PUT /attribution` `{email}` | the email in the `Co-Authored-By: <Cat name> (Meowstro) <email>` trailer every commit made in a cat's worktree gets → `{email, default}`; default `noreply@meowstro.app`; `""` resets; `400` for an invalid email. Set it to a GitHub App/bot noreply address `<id>+<slug>[bot]@users.noreply.github.com` to get its avatar. Applied from the cat's next turn |
| `GET /pairing`, `POST /pairing/rotate` | this node's pairing key `{enabled, key}`; rotate replaces it (nodes paired with the old key get `401`). Not for pairing-key callers (`403`); rotating while pairing is disabled is `400` |
| `GET /storage`, `POST /storage` `{path}` or `{reset: true}` | data location: `{data_dir, default_dir, accounts_dir (= <data_dir>/accounts), state_dir, configurable, last_error, moves}`; POST schedules a move and restarts the node, which moves `meowstro.db`, `node.key`, `repos/`, `work/`, `scratch/`, `accounts/` before opening anything and repairs worktrees, stored paths and Claude session folders. Not configurable when `--data` / `MEOWSTRO_DATA` is set. |
| `PUT /providers/{id}/defaults` `{kind, model, effort, context_size}` | default model settings per provider for `agent` or `purrvisor` |
| `GET /providers` | provider catalog for the Add account wizard (`installed` says whether the CLI was found on the node) |
| `POST /logins` `{provider, label?, method?, account_id?}` | start a login wizard run → `Login`. Creates the account when it succeeds; `account_id` re-logs-in an existing account |
| `GET /logins/{id}`, `POST /logins/{id}/input` `{text}`, `DELETE /logins/{id}` | poll, send a pasted code, cancel |
| `GET /usage` | `[Usage]` for the usage widget |
| `GET /projects`, `POST /projects` `{name, upstream_kind, upstream_url?}` | list/create (GitHub clones on create) |
| `GET /projects/{id}`, `PATCH /projects/{id}` `{name?, default_branch?, context?, settings?}` | read/edit |
| `GET /projects/{id}/tree?ref=&path=` | one directory level of the project's replica on this node (read-only, lazy: ask again per folder). `ref` = branch, tag or commit (default: the project's default branch), `path` = folder relative to the root (default: root). → `{ref, path, entries: [{name, path, type: "dir\|file\|symlink\|submodule", size}]}`, folders first, then files, each sorted by name; `size` is bytes (0 for dirs) |
| `GET /projects/{id}/file?ref=&path=` | a file's content from the replica. → `{ref, path, size, binary, truncated, content}`. Text only: `content` is UTF-8, cut at 512 KiB (`truncated: true`); a binary file has `binary: true` and an empty `content`. 400 for a missing path or a folder, 404 for an unknown ref/path |
| `GET /projects/{id}/git/graph?limit=` | commit history for the "metro lines" view: all branches and tags, newest first in topological order (a parent always comes after its children). `limit` default 200, max 1000. → `{default_branch, head, commits: [{id, short, parents: [id], author, time (unix ms), subject, refs: [{name, type: "branch\|tag"}]}]}`; `head` is the branch the replica's HEAD points to (may be empty). The client lays out the lanes from `parents` |
| `GET /projects/{id}/git/refs` | every branch and tag of the replica (complete, unlike the graph `limit`), for ref pickers. → `{default_branch, head, branches: [{name, sha, time (unix ms), default}], tags: [{name, sha, time}]}`; branches: default first, then newest tip first; tags: newest first; `sha` is the commit the ref points at (annotated tags resolved). Pass `name` as `ref` to `tree`, `file` and `search` |
| `GET /projects/{id}/git/commits/{sha}` | one commit: `{id, short, parents: [id], author, time (unix ms), subject, body, files: [{path, status: "A\|M\|D\|T", added, removed, binary}]}`. The file list is the diff against the first parent (the empty tree for a root commit); renames show as a delete plus an add. `sha` is a full or abbreviated commit id (400 otherwise, 404 if unknown) |
| `GET /projects/{id}/git/commits/{sha}/diff?path=` | `{path, unified, truncated}`: the unified diff of that commit against its first parent (no `path` = the whole commit). Cut at 1 MiB (`truncated: true`) |
| `GET /projects/{id}/search?q=&mode=files\|content&ref=&limit=` | search the replica at `ref` (default branch). `mode=files` (default): case-insensitive substring match on the path → `{mode, ref, q, truncated, results: [{path}]}`, best first (file-name hits before folder hits, then shorter paths). `mode=content`: case-insensitive fixed-string search in text files (like `git grep -i -F`) → `results: [{path, line, text}]` (text cut at 300 chars). `limit` default 100, max 500; `truncated: true` when there is more. 400 for an empty or over-200-char `q`, 404 for an unknown ref |
| `GET /github/repos?q=` | repos via `gh` for the Add project sheet; each entry: `name` (`owner/name`), `url` (clone URL), `description`, `private`, `updated_at` |
| `GET /projects/{id}/canvas` | `{items: [CanvasItem], edges: [CanvasEdge]}` |
| `POST /projects/{id}/canvas/items`, `PATCH /canvas/items/{id}`, `DELETE /canvas/items/{id}` | canvas items |
| `POST /projects/{id}/canvas/edges`, `DELETE /canvas/edges/{id}` | canvas edges |
| `GET /agents?kind=&project_id=`, `POST /agents` | list / spawn `{name? (default: funny cat name), kind, project_id? (optional for agents), project_ids?, account_id, model?, node_id?, task?, context?, settings?, parent_id?, branch?}` |
| `GET /agents/{id}`, `PATCH /agents/{id}` (settings are merged, `null` deletes a key; `model`, `effort`, `context_size` apply from the next turn) `{name?, context?, settings?, avatar_seed?, project_ids?, account_id?}` (`project_ids` replaces the set of projects the cat may access: every id must exist (400), duplicates are ignored, `[]` is allowed; the project a kitten works in (`project_id`, its worktree) cannot be removed here (400, use `POST /agents/{id}/project`). Tools see the change at once, the project context from the next turn; `agent.updated` is published), `DELETE /agents/{id}` | read/edit/archive |
| `PATCH /agents/{id}` `{account_id}` (switch account) | move a cat of any kind to another provider account. `400` when the account does not exist, has no `account_node` row on this node ("account not available on this node"), is not `ready` there (not logged in: `account "<label>" is not ready on this node`) or is not an agent harness (`local-llm`); `409` "stop the cat first" while the cat is `working` (nothing is cancelled implicitly); the same id is a no-op. Effects: `agent.account_id` changes; `settings.model`/`effort`/`context_size` are deleted when the new provider does not accept them (a full `claude-…` model id is accepted for Claude); a NEW session starts (the provider session belonged to the old account's home), so the cat has no memory of its own: the first turn after the switch gets a compact recap of the last ~20 text messages prepended internally (not stored as a user message); a system note is added to the transcript: "Switched from <old label> (<provider>) to <new label> (<provider>)." plus " Model reset to default." when the model was dropped; `agent.updated` is published. Worktree, branch and tasks are untouched. Answers the updated Agent (`account_id`, `account_label` follow). `account_id` can be combined with other fields in one PATCH |
| `GET /agents/{id}/messages?after_seq=&before_seq=&limit=` | transcript, a plain array ordered oldest first (`seq` is per agent). Without `limit` it returns everything after `after_seq` (unchanged). `limit` (1..500, else `400`) pages: with `limit` alone it returns the NEWEST `limit` messages; with `before_seq` + `limit` the `limit` messages immediately before that seq; with `after_seq` + `limit` the first `limit` messages after it (a forward page, `after_seq` keeps its meaning). `before_seq` without `limit`: all messages with seq < before_seq. `after_seq`/`before_seq` must be non-negative integers (else `400`). When `limit` is used the response has the header `X-Has-More-Before: true\|false`: whether messages older than the first returned one exist (always `false` for a page that starts at the beginning). The body shape never changes |
| `GET /agents/{id}/cat-messages?with=&kind=&before=&limit=` | cat-to-cat messages to and from the agent (both directions, plus copies where the agent is in `cc`), newest first: `{items: [CatMessage], has_more}`. `with`: counterpart agent id (matches either end); `kind`: one kind; `before`: a cat_message id, returns older items; `limit` default 50, max 200. 404 unknown agent, 400 bad kind/limit |
| `POST /agents/{id}/messages` `{text?, attachments?: [attachment_id]}` | send a message (slash commands are handled here and ignore attachments). `text` may be empty when there is at least one attachment. Attachments are uploaded first with `POST /attachments`. The transcript row (role `user`) gets a text block (if any text) plus one `{type:"image", attachment_id}` block per attachment, and `message.created` is published as usual. Limits: at most 5 images per message, 5 MB each, types `image/png`, `image/jpeg`, `image/gif`, `image/webp`. 400 for a violation (clear message) or an unknown attachment id; 400 with code `images_unsupported` when the agent's provider cannot take images (check `Agent.supports_images`; images are never dropped silently). Queued (mid-turn) messages keep their images |
| `POST /agents/{id}/cancel` | interrupt the current turn (kills the provider process group) and drop queued prompts. Idempotent and always leaves a `working` agent `idle` (status_text `cancelled`, system note "Turn cancelled."), even when no process exists. On node start, agents left `working` by a restart are set `idle` (status_text `interrupted`) with the system note "Interrupted by a restart." |
| `GET /agents/{id}/changes` | `{files: [{path, status, added, removed}]}`: what is left to review, i.e. the worktree (committed, uncommitted, untracked) changed since it forked from the project's default branch (`git merge-base HEAD <default branch>`) and not already contained in that branch (compared by content, so squash merges count as merged). `Agent.changes` and `GET /agents/{id}/diff` use the same base; after a merge it is `files: []` |
| `GET /agents/{id}/diff?path=` | `{path, unified}` (no path = whole diff) |
| `POST /agents/{id}/merge` `{strategy?}` → `{merged, nothing_to_merge}` (`merged: false, nothing_to_merge: true` when everything is already in the default branch; nothing is done), `POST /agents/{id}/commit` `{message?}` | git actions on the worktree |
| `GET /agents/{id}/tasks`, `GET /tasks/{id}/output?since=`, `POST /tasks/{id}/input` `{text}`, `POST /tasks/{id}/stop` | background tasks |
| `GET /boops`, `POST /boops` `{name, agent_id, source:"schedule"|"node_start", config, prompt, enabled?}`, `PATCH /boops/{id}` (same fields, partial), `DELETE /boops/{id}`, `POST /boops/{id}/fire` | Boops: automations that activate a cat. `config` for source `schedule`: `{kind:"once", at:<ms>}`, `{kind:"daily", time:"HH:MM", days?:[0-6]}`, `{kind:"weekly", time, days:[0-6]}` (0=Sunday, local node time), `{kind:"interval", every_mins}`. Fires by poking the cat with `Boop! "<name>" ...` + prompt; a one-time boop (`kind: once`) is DELETED after its single firing (event `boop.deleted` with payload `{id}`; the UI should drop it, any `boop.*` event means "re-fetch `GET /boops`"); if it could not be delivered (cat archived) it stays, disabled, with `last_error`. `POST /boops/{id}/fire` does not delete a once boop. `DELETE /boops/{id}` also publishes `boop.deleted`. Source `node_start`: `config` is `{}`; the cat is poked once per node start, about 5 s after the node came up (same message and `last_fired_at`/`fire_count`/`last_error` bookkeeping as a schedule boop); `next_fire_at` is always `0` for it; `enabled: false` stops it; archived cats are skipped (`last_error` says so); `POST /boops/{id}/fire` fires it now. Unknown `source` or an invalid `config` is `400`. Event `boop.updated`. |
| `GET /feed?state=open`, `GET /feed?kind=purr`, `POST /feed/{id}/answer` `{answer}`, `POST /feed/{id}/dismiss` | Hairballs (`question`/`approval`/`diff` items that need the user; the default list) and Purrs (`kind=purr`: progress updates from agents, newest 100, any state; `open` = unread, dismiss = mark read) |
| `GET /attachments/{id}`, `POST /attachments` (raw body + `Content-Type`) | image bytes |
| `GET /search?q=` | `[{kind, ref_id, title, snippet}]` |
| `GET /commands?agent=` | `[Command]` for the composer autocomplete |
| `GET /stats/tools?days=&agent=&kind=` | tool-use stats for the Settings "Tool use" table. `days` default 30, 1..365 (else `400`). `kind=purrvisor\|kitten` limits to cats of that kind (else `400`); `agent=<id>` limits to that cat's calls (`404` unknown cat). Both optional. → `{days, kind?, agent?, tools: [{name, calls, cats, avg_result_chars, max_result_chars, last_used, enabled?}], never_called: [name], enabled_unused?: [name]}`. `name` drops the `mcp__meowstro__` prefix (Meowstro tools count once; provider tools such as `Bash` keep theirs); `calls` = tool_call messages in the window; `cats` = distinct agents that called it; result sizes are the char length of the paired result's text (a call's result is the first `tool_result` after it in the same session; no result counts 0); `last_used` unix ms; `tools` sorted by `calls` desc. `never_called` = the Meowstro tools the MCP server advertises (hidden aliases and `approve` excluded) that were not called in the window, sorted by name: against that kind's profile (Purrvisor or kitten) when `kind` or `agent` is set, else the union of both. With `agent`: `enabled` (bool) is set on each tool whose toy the cat is offered (false when it is turned off for that cat; omitted for provider tools the cat has no toy for), and `enabled_unused` lists the toys on for that cat (its offerable Meowstro tools and native toys, minus the locked essentials) with zero calls in the window, sorted by name; a native toy counts as used when any of its provider tool names was called (`builtin_shell` ↔ `Bash`). Cached 60 s per filter set |

## Streams

- `WS /ws/events?after=<event_id>&token=` — JSON frames `{id, at, type, agent_id, project_id, payload}`. Types: `agent.created`, `agent.updated`, `message.created`, `local_model.state` (payload: the `GET /local-model` status), `local_model.pull` (payload `{model, state: "pulling|done|error", completed, total, error?}`; `completed`/`total` are bytes of the layer Ollama is currently downloading, `total` 0 until known; the terminal frame is `done` or `error` (cancel is `error` "cancelled")), `cat_message.created` (payload: `CatMessage`), `message.delta` (payload `{text}`), `feed.created`, `feed.updated`, `canvas.changed`, `task.updated`, `task.output`, `node.status`, `usage.updated`, `login.updated` (payload: `Login`), `account.updated`. Frames after `after` are replayed first; clients re-fetch objects by id on `*.updated`. `agent.updated` is also published (payload `{context_tokens}`) once after each turn whose `context_tokens` changed, and by `/new` when it reset to 0; never more often.
- `WS /ws/pty/{id}?token=` — raw terminal bytes in both directions (login PTYs, tasks, worktree shells).

## Peer-only

- `GET/POST /git/{project}.git/…` — git smart HTTP (mesh remote).
- `POST /mesh/spawn` — run an agent here on behalf of another node.

## Agent MCP

Per-agent MCP server at `/mcp/{agent_token}`; catalog in [mcp-tools.md](mcp-tools.md).

## Login wizard

The user only chooses a provider (and optionally a label); the node picks the protocol and runs the provider's own CLI login in the background, so no terminal is needed.

1. `GET /providers` → show provider cards. If `installed` is false show `install_hint` and a "Check again" button.
2. `POST /logins {provider, label}` → returns a `Login`; follow it via the `login.updated` event (or poll `GET /logins/{id}`).
3. Render by `state`/`action`:
   - `action.type = "open_url"`: open `url` in the system browser (client side, so it works for remote nodes); if `paste` is true also show a text field (`prompt`) that posts the code the browser displays to `/logins/{id}/input`.
   - `action.type = "device_code"`: show the large one-time `code` with a Copy button and an "Open GitHub" button for `url`.
   - `state = "verifying"`: spinner (`step` has the text). `done`: success, `account_id` is set. `failed`: show `error` with a Retry button.
4. `ws` (`/ws/pty/<id>`) streams the raw CLI output for an optional "Show details" view.

### Toybox, canvas terminals, usage errors
| Endpoint | Purpose |
|---|---|
| `GET /toys` | `{toys: [{name, description, group, purrvisor_only, locked}], defaults: {agent: [disabled…], purrvisor: [disabled…]}}` |
| `PUT /toys/defaults` `{kind, disabled: []}` | default disabled toys for `agent` / `purrvisor` (locked toys are ignored). An agent's own `settings.disabled_toys` (set at spawn or via PATCH) overrides the default, and `settings.enabled_toys` (set by a Purrvisor's `spawn_agent`) is an allow-list that beats both: only those toys plus the locked ones are on; the MCP server hides and rejects disabled tools. |
| `POST /canvas/items/{id}/terminal` | ensure the interactive shell behind a canvas terminal card (starts one if needed) → `{id, ws: "/ws/pty/<id>"}`; the shell runs in the card agent's worktree (for a task card: the task's agent) or the project's work folder; lifecycle is logged (`canvas terminal:`, `pty ws:`, `shell exited`, `terminal_send/read`) with byte counts only, never typed or printed content |
| `GET /usage` | each entry may carry `error` (why the live meter is unavailable). The node also logs it to `node.log` in its state folder. |

`GET /toys` also lists built-in provider tools (`builtin: true`, ids `builtin_shell`, `builtin_read`, `builtin_edit`, `builtin_search`, `builtin_web_fetch`, `builtin_web_search`, `builtin_subagents`, `builtin_skills`, `builtin_todo`, `builtin_ask_user`, `builtin_sql`, with `providers`). They are switched with the same `disabled_toys` lists; the node maps each id to the provider's real tool names when it starts a turn.
