# External MCP endpoint and outbound webhooks (Grok Bot / Nova)

Status: proposal, not built, not reviewed by the team. Written by Grok Bot against the code at `33fe5fe` (2026-12-29). Migration numbers below (0031, 0032) are stale: `main` is already past them, so take the next free number when building. Where a doc and the code disagree, this spec follows the code (see [Caveats](#caveats-found-in-the-code)).

Goal: an external assistant (Grok Bot, the user's bot "Nova") can see and steer the user's cats, often by voice from a Tesla, and Meowstro can poke that assistant when something needs attention.

## Summary

- **Part 1:** a second Streamable HTTP MCP endpoint, `/mcp/external`, next to the per-agent `/mcp/{agent_token}`. It has its own client credentials (hashed, revocable, scoped, optional project allowlist) and a small voice-friendly tool set. Every call is audited in `event`.
- **Part 2:** an outbound webhook sender that POSTs selected events to a Grok Bot webhook routine, with batching, dedupe, retry, a rate cap and loop prevention.
- Both are configured by the admin only (local token or OIDC), never through MCP, and never with the local token or the pairing key as the client credential.

## What exists today (code facts the design builds on)

| Area | Fact | Where |
|---|---|---|
| Routing | `/mcp/` is mounted outside `auth.Middleware` and authenticates by the per-agent token in the path | `backend/internal/api/api.go` `Handler()` |
| Agent MCP | Streamable HTTP, POST only, JSON responses (no SSE), batch supported, notifications get `202`; `initialize` echoes the client's `protocolVersion` (default `2025-03-26`); tools only, no annotations | `backend/internal/mcp/server.go` |
| Agent tokens | Random per agent, kept in memory (`m.tokens`), valid while the agent runs | `core/agents.go` `AgentToken`, `AgentForToken` |
| API credentials | Local token, pairing key, optional OIDC JWT, signed node calls. `auth.Token` also accepts `?token=` | `backend/internal/auth/auth.go` |
| Failed auth | 10 wrong credentials per address per minute, then `429` | `auth.go` `maxFails` |
| Admin check | `/admin/shutdown` and the pairing routes refuse the pairing key (`auth.KindOf(ctx) == auth.KindPairing` → `403`) | `api/routes_admin.go`, `routes_nodes.go` |
| Replicas | A cat owned by another node is a read-only replica; writes answer `409 {code:"replica", owner_node, owner_name}`. `core.Send` refuses replicas itself; `Manager.RequireOwner(ctx, "agent"\|"boop"\|"feed", id)` checks ownership. Forwarding writes to the owner (`/mesh/forward`) is an open question in sync.md and is **not implemented** | `core/replica.go`, `core/agents.go` `send`, `docs/sync.md` |
| Remote spawn | `SpawnAgent` refuses `node_id` other than this node ("remote spawn is not available yet") | `core/agents.go` |
| Secrets at rest | AES-GCM with `<data>/node.key` via unexported `(*Manager).seal` / `open` | `core/manager.go` |
| Sync registry | Every table must be in `syncTables` or `syncNotSynced`, else `TestSyncRegistryCoversSchema` fails. `setting` syncs only whitelisted keys | `store/oplog.go` |
| Events | `Bus.Publish` stores every event except `message.delta` and `task.output`; `mcp.call` is already published per agent tool call | `events/events.go`, `mcp/server.go` |
| Migrations | Last is `0030_task_queue.sql`, so the next is **0031** | `store/migrations/` |

## Part 1: external MCP endpoint

### Endpoint and transport

- `POST /mcp/external`, registered on the root mux in `api.Handler()` **before** the `/mcp/` prefix (Go 1.22 patterns: the more specific pattern wins; add a test that `/mcp/external` never reaches the agent-token handler).
- `GET` and `DELETE` answer `405` with `Allow: POST` (stateless server, no SSE stream, no sessions). No `Mcp-Session-Id`.
- Methods: `initialize`, `ping`, `tools/list`, `tools/call`; notifications → `202`. Reuse `rpcReq`, `rpcErr`, `render` from `mcp/server.go` (export or move to shared helpers). Batches are accepted like the agent endpoint, but each element is authorized and audited separately.
- Body limit 256 KiB. `serverInfo: {name: "meowstro-external", version}`. Capabilities: `{"tools": {}}` only.
- `tools/list` returns only the tools the client's scopes allow, so a read-only client never sees write tools.
- New package `backend/internal/mcp/external/` (or `mcp/external_*.go`) so the agent tool registry and the external one cannot leak into each other.

### Client credentials

New table, migration `0031_external_client.sql`:

```sql
CREATE TABLE external_client (
  id           TEXT PRIMARY KEY,            -- ULID
  name         TEXT NOT NULL,               -- e.g. "Nova"
  token_prefix TEXT NOT NULL,               -- first 12 chars of the token, for display
  token_hash   TEXT NOT NULL UNIQUE,        -- hex SHA-256 of the token
  scopes       TEXT NOT NULL,               -- JSON array: read | message | spawn | cancel | answer
  project_ids  TEXT NOT NULL DEFAULT '[]',  -- JSON array; [] = all projects
  rate_per_min INTEGER NOT NULL DEFAULT 30, -- tool calls per rolling minute
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,
  expires_at   INTEGER,                     -- NULL = no expiry
  revoked_at   INTEGER
);
```

- Token: `mxe_` + 32 random bytes, base64url. Shown **once** at creation or rotation. Stored only as SHA-256 (the token is high-entropy, so a slow hash is not needed); lookup by hash, constant-time compare of the stored hash.
- Sent as `Authorization: Bearer <token>` only. `?token=` is **not** accepted on this endpoint.
- The local token, the pairing key and OIDC JWTs are **not** accepted here, and an external token is **not** accepted by `auth.Middleware` on `/api/v1` or `/ws/*`. Never reuse or derive from the local token, pairing key or agent tokens.
- Revoked or expired → `401`. Wrong token → `401` and counted by the existing per-address failure limiter (share the limiter or copy its rule: 10 per minute, then `429`).
- Scopes:
  - `read`: `overview`, `get_cat`, `read_transcript`, `list_feed`.
  - `message`: `message_cat`.
  - `spawn`: `spawn_cat`.
  - `cancel`: `cancel_turn`.
  - `answer`: `answer_question`. Off by default when creating a client.
- Project allowlist: a cat is in scope when its `project_id` or any of its `project_ids` is listed (or the list is empty). A cat with no project (scratch) is visible only with an empty allowlist. Out-of-scope ids answer `not_found` (do not reveal that the cat exists).
- Per-client call rate: `rate_per_min` (default 30). Over it → tool error `rate_limited`.

### Audit

Every `tools/call`, including refused ones, publishes `external.mcp_call` through `Bus.Publish` (stored in `event`):

```json
{"client_id": "…", "client_name": "Nova", "tool": "message_cat", "agent_id": "…", "project_id": "…", "args": {"text_len": 84, "idempotency_key": "…"}, "result": "ok|error", "code": "", "ms": 12}
```

- Arguments are summarized, not copied: lengths, ids, booleans. Never the token. Message text is not stored in the audit row (it is already in the transcript).
- Failed authentication publishes `external.auth_failed` `{addr, prefix}` (prefix only if the token had the `mxe_` form).
- `agent_id` and `project_id` go in the event columns when the call names a cat.

### Tools

All outputs are compact JSON: empty fields omitted, `status_text` cut to 120 characters, names instead of full objects. Errors are tool results with `isError: true` and `{"code","message","hint"}`, codes `not_found`, `forbidden`, `limit_reached`, `rate_limited`, `replica`, `needs_user`, `bad_request`, `conflict`.

A `cat` argument is an id or a name (case-insensitive). An ambiguous name is refused with the matches (`{id, name, project}`).

| Tool | Scope | Annotations | Arguments | Result |
|---|---|---|---|---|
| `overview` | read | `readOnlyHint: true` | `project?` | `{node, counts: {working, waiting, failed, done, idle}, attention: [cat…], open_questions: n, replicas_hidden?: n}` |
| `get_cat` | read | `readOnlyHint: true` | `cat` | one cat row plus `open_feed: [{id, kind, title}]`, `last_reply?` (last assistant text, ≤ 400 chars) |
| `read_transcript` | read | `readOnlyHint: true` | `cat, limit? (default 10, max 30), before?` | `{messages: [{seq, role, from?, text, at}], more_before?: seq}` |
| `list_feed` | read | `readOnlyHint: true` | `state? (default open), kind?, limit? (default 10, max 30)` | `[{id, cat, kind, title, options?, answerable, created_at}]` |
| `message_cat` | message | `readOnlyHint: false` | `cat, text, idempotency_key?` | `{status: "sent"\|"queued", cat}` |
| `spawn_cat` | spawn | `readOnlyHint: false` | `project, task, kind? (default agent), name?, purrvisor?, idempotency_key?` | `{id, name, kind, project, status}` |
| `cancel_turn` | cancel | `readOnlyHint: false, destructiveHint: true` | `cat` | `{status: "cancelled"\|"nothing_running", cat}` |
| `answer_question` | answer | `readOnlyHint: false` | `feed_id, answer` | `{status: "answered", feed_id, cat}` |

Cat row: `{id, name, kind, project, status, status_text?, parent?, node?, replica?, tasks_running?, updated?}`.

Behaviour, reusing existing logic:

- **`overview`**: `DB.ListAgents(ctx, "", "", false)`, filtered by allowlist. `attention` = cats that are `waiting` or `failed`, plus `done` cats whose work has changes (`changes.files > 0`), newest first, max 10. `counts` covers all visible live cats. `replicas_hidden` counts visible replicas owned elsewhere only when `include_replicas` is false (default: include them, marked `replica: true`).
- **`get_cat`**: `DB.GetAgent` + `Manager.AgentView`; open feed items of that cat from `DB.ListFeed(ctx, "open")`.
- **`read_transcript`**: `DB.MessagePage(ctx, id, nil, before, limit)`. Compact further than `read_agent_transcript`: keep `user`, `assistant` and `system` text; drop `usage`; replace `tool_call`/`tool_result` runs by one line `[tools: Bash, Edit, …]` unless `include_tools: true`, then clip tool results to 200 chars. Total output capped at 6 KB; drop oldest rows first and set `more_before`. For a replica, note `replica: true` (history may be cut by `sync.history_days`).
- **`list_feed`**: same filtering as `GET /feed` (Purrs only with `kind=purr`). `answerable` is true only when `answer_question` would accept the item (see below) and the client has `answer`.
- **`message_cat`**: calls `Manager.Send(ctx, id, text, "external")`.
  - Refuse text that starts with `/` or `!` (`bad_request`, "slash commands and shell lines are not available here"). `Send` only runs them for `source == "user"`, so this is belt and braces.
  - `source != "user"` also skips `ResetCatPairs`, which is right: an outside assistant is not the user clearing a cat loop. Do not change that.
  - `queued` when the cat is `working` (the prompt waits in its queue), else `sent`.
  - Replica → `replica` with the owner name. Ended cat → `bad_request`.
  - Prefix nothing to the text; the transcript shows it as a user message. (Optional later: record the client name as the sender.)
- **`spawn_cat`**: calls `Manager.SpawnAgent` like `POST /agents` (the user path), always on this node.
  - `kind`: `agent` (default) or `purrvisor`. A Purrvisor needs a project.
  - `purrvisor` (optional, id or name): sets `ParentID` so the new cat reports to that Purrvisor. It must be a live local Purrvisor in scope. Its `max_children`/`max_depth` are **not** enforced by `SpawnAgent` (only `SpawnChild` does); v1 accepts this and the audit row records the parent. Enforcing them is a later option.
  - No `settings`, `account_id`, `mcp_servers`, `model` or `assignment` arguments in v1: defaults of the node apply.
  - Project must be in the allowlist.
  - Per-client limit: at most 5 spawns per rolling hour (`limit_reached`).
- **`cancel_turn`**: `RequireOwner(ctx, "agent", id)`, then `Manager.Cancel(id)`. Cancels the current turn and drops queued prompts, like `POST /agents/{id}/cancel`. It never archives or retires a cat (`stop_agent`'s `archive` is not offered).
- **`answer_question`**: `RequireOwner(ctx, "feed", id)`, then `Manager.AnswerFeed`, but only for items that are safe to answer by voice:
  - allowed: `kind == "question"`, `state == "open"`;
  - refused with `needs_user`: `approval` (tool permission), `diff` (review, and merge requests: `AnswerFeed` runs `finishMergeRequest`, and answering `Approve` merges), loop Hairballs (`DB.CatPairByFeed` finds them), and `add_project` proposals (a `question` titled `Add project …?` with options `Add it`/`No`; there is no stored marker, so match on kind + options, or add a marker column in a later migration);
  - if the item has `options`, `answer` must equal one of them (case-insensitive), else `bad_request` listing the options. This keeps a misheard voice answer from becoming free text the cat acts on.
  - `human_signoff` is not a feed item (it has its own endpoint `POST /agents/{id}/assignments/{aid}/signoff`), so it is out of reach by construction. Do not add it.

Out of scope for the external endpoint, in every scope: sign-off, review decisions, merge, push, PR, commit, archive/retire, delete, project changes, credentials and accounts, terminals and tasks, the MCP server registry, boops, canvas, settings, pairing, node admin, and managing external clients or webhooks.

### Idempotency (nice to have, milestone 3)

- `message_cat` and `spawn_cat` accept `idempotency_key` (≤ 64 chars).
- Table in the same migration or `0032`: `external_idempotency(client_id, key, tool, args_hash, result, created_at, PRIMARY KEY (client_id, key))`.
- Same key and same arguments → return the stored result with `replayed: true`. Same key with different arguments → `conflict`. Rows older than 24 h are pruned.
- Node-local; add to `syncNotSynced`.

### Grok Bot as the client

From [Grok Bot MCP support](https://docs.grok.com/grok-bot/mcp):

- Streamable HTTP is supported (legacy HTTP+SSE as fallback). Requests come from published static egress IPs (`https://cursor.com/docs/ips.json`), which can be allowlisted at the proxy.
- Auth: OAuth 2.1 + PKCE (including DCR and CIMD), or static bearer tokens and custom headers.
- Tools, `structuredContent`, `outputSchema` and annotations such as `readOnlyHint` are supported. Prompts are not exposed, sampling is not supported, subscriptions and MCP events are not yet supported, and general resources are not exposed.

Consequences for v1:

- **Use a static bearer token** in the connector's custom header `Authorization: Bearer mxe_…`. It is simple, revocable per client, and needs no browser flow, which matters for setup from a phone.
- OAuth 2.1 + PKCE is a later option (milestone 6). Until then, rotation = create a new client or rotate the token in Settings and paste it again.
- No server-initiated messages over MCP: notifications to Nova go through the webhook (part 2).
- `readOnlyHint: true` on the read tools lets read calls run without confirmation; write tools stay unmarked or `destructiveHint`.
- Voice: tool descriptions are one sentence each and say what comes back, results are short enough to read aloud, and `overview` is the default first call.

## Part 2: outbound webhook to Grok Bot

### What the receiver does

From [Routine triggers](https://docs.grok.com/grok-bot/routine-triggers.md):

- The routine's Webhook section gives a URL and a key. Send `POST` with `Authorization: Bearer <key>` and an optional JSON body.
- `200` means the routine accepted the request (a run started, unless a webhook filter did not match). It does not mean the run finished. Any other status means no run started.
- Limits: **200 runs per hour per routine**, **300 runs per hour across all routines** of the account. A run past either limit fails with `Automation run rate limit exceeded` and is not retried.

Each delivery starts a separate run with no chat history, so every payload is self-contained.

### Configuration (admin only)

Migration `0031` (or `0032` if idempotency takes one), node-local tables, added to `syncNotSynced`:

```sql
CREATE TABLE webhook_target (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  url             TEXT NOT NULL,              -- https only, except loopback for tests
  key_enc         BLOB NOT NULL,              -- AES-GCM with node.key (Manager.seal/open)
  enabled         INTEGER NOT NULL DEFAULT 0,
  events          TEXT NOT NULL DEFAULT '["cat.done","cat.failed","cat.waiting","feed.question"]',
  project_ids     TEXT NOT NULL DEFAULT '[]', -- [] = all
  kinds           TEXT NOT NULL DEFAULT '[]', -- [] = agent and purrvisor; or ["purrvisor"]
  client_id       TEXT,                       -- external client whose actions are not echoed (loop prevention)
  debounce_secs   INTEGER NOT NULL DEFAULT 60,
  max_per_hour    INTEGER NOT NULL DEFAULT 20,
  quiet_hours     TEXT NOT NULL DEFAULT '',   -- e.g. "23:00-07:00" node local time; "" = off
  suppress_external_secs INTEGER NOT NULL DEFAULT 900,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);

CREATE TABLE webhook_delivery (
  id            TEXT PRIMARY KEY,             -- ULID, sent as the delivery id
  target_id     TEXT NOT NULL REFERENCES webhook_target(id) ON DELETE CASCADE,
  dedupe_key    TEXT NOT NULL,                -- e.g. "cat.failed:<agent>:<turn marker>"
  payload       TEXT NOT NULL,
  state         TEXT NOT NULL,                -- pending | sent | failed | dropped | skipped
  attempts      INTEGER NOT NULL DEFAULT 0,
  next_at       INTEGER NOT NULL,
  last_status   INTEGER,
  last_error    TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  sent_at       INTEGER
);
CREATE INDEX webhook_delivery_due ON webhook_delivery(state, next_at);
CREATE UNIQUE INDEX webhook_delivery_dedupe ON webhook_delivery(target_id, dedupe_key);
```

- The key is encrypted with `node.key` like account secrets (`Manager.seal`/`open`; add exported wrappers in `core` if the sender lives outside the package). It is never returned by the API after saving (`has_key: true` only), never logged, and never synced.
- The URL must be `https://`, except `http://127.0.0.1` / `localhost` in tests.

Admin API, same rule as `/admin/shutdown` (pairing key → `403`; local token or OIDC only):

| Route | Purpose |
|---|---|
| `GET/POST /api/v1/external-clients` | list (never the token) / create `{name, scopes, project_ids?, rate_per_min?, expires_at?}` → `{client, token}` (token once) |
| `PATCH /api/v1/external-clients/{id}` `{name?, scopes?, project_ids?, rate_per_min?}` | edit |
| `POST /api/v1/external-clients/{id}/rotate` | new token, old one stops working → `{token}` |
| `DELETE /api/v1/external-clients/{id}` | revoke (sets `revoked_at`; kept for the audit trail) |
| `GET /api/v1/external-clients/audit?client_id=&limit=` | recent `external.*` events |
| `GET/POST /api/v1/webhooks`, `PATCH/DELETE /api/v1/webhooks/{id}` | webhook targets; `key` is write-only |
| `POST /api/v1/webhooks/{id}/test` | send a `test` event now → `{status, http_status}` |
| `GET /api/v1/webhooks/{id}/deliveries?limit=` | recent deliveries with state and last error |

UI: a Settings tab "External access" (`frontend/lib/ui/settings/external_tab.dart`, typed calls in `frontend/lib/api`), with clients (create, scopes, projects, rotate, revoke, last used), the webhook (URL, key, events, filters, test button, recent deliveries), and the endpoint URL to paste into Grok Bot.

### Event selection

The sender subscribes to `Bus.Subscribe()` and maps node events to webhook event types:

| Webhook type | Source | Rule |
|---|---|---|
| `cat.done` | `agent.updated` with `status: "done"` | `report_done` was called (`mcp/tools.go`) |
| `cat.turn_finished` | `agent.updated` with `status: "idle"` after `working` | turn ended without `report_done`; **off by default** (noisy) |
| `cat.failed` | `agent.updated` with `status: "failed"` | |
| `cat.waiting` | `agent.updated` with `status: "waiting"` | a question or approval was posted, or `set_status` said `waiting`/`blocked` (`blocked` is stored as `waiting`) |
| `feed.question` | `feed.created` with `kind` `question` | |
| `feed.approval` | `feed.created` with `kind` `approval` or `diff` | off by default; informational, since Nova cannot approve |

- `agent.updated` payloads are partial (`{status, status_text}`), so the sender reads the agent row for name, kind, project and status.
- Only cats owned by this node (`agent.node_id = self`). Replica updates that arrive through sync are ignored, so two nodes never report the same cat. If several nodes should report, enable the webhook on each node's own cats only.
- Cancelled and interrupted turns (`status_text` `cancelled`/`interrupted`) are not "finished".
- Filters: `project_ids`, `kinds`.

### Payload

```json
{
  "delivery_id": "01J…",
  "sent_at": 1798650000000,
  "node": "lab-box",
  "events": [
    {
      "event_id": 48213,
      "type": "feed.question",
      "at": 1798649990000,
      "cat": {"id": "01J…", "name": "Gearbox", "kind": "agent"},
      "project": {"id": "01J…", "name": "meowstro"},
      "status": "waiting",
      "summary": "Gearbox asks: Should the migration also drop the old column?",
      "feed_item": {"id": "01J…", "kind": "question", "options": ["Yes", "No"], "answerable": true}
    }
  ],
  "hint": "Use the Meowstro external MCP tools (overview, get_cat, read_transcript) for details."
}
```

- `summary` ≤ 300 characters, plain text. Never include credentials, env, commands or file contents.
- Keep the body under 8 KB; a batch holds at most 10 events, the rest go in the next delivery.
- `feed_item.answerable` uses the same rule as `answer_question`.

### Batching, dedupe, retry, rate cap

- **Debounce:** after the first event, wait `debounce_secs` (default 60) and send everything collected, grouped per cat (keep the latest state per cat and type). `cat.failed` and `feed.question` may use a shorter fixed delay (10 s).
- **Dedupe:** `dedupe_key = type:agent:event_id` for feed events; for status events `type:agent:status:transition_at`. The unique index drops repeats (e.g. the same status published twice). The receiver may still see a duplicate if a `200` was lost; `delivery_id` lets the routine instruction say "ignore a delivery id you already handled" only within one run, so duplicates are possible and harmless.
- **Retry:** on network error, timeout (10 s), `429` or `5xx`: backoff 30 s, 2 min, 10 min, 30 min, then `failed`. Other `4xx` (wrong key, paused routine) → `failed` at once, and the target is disabled after 5 consecutive failures, with a feed `message` for the user.
- **Rate cap:** at most `max_per_hour` deliveries per rolling hour (default 20, max 60), far below the 200/hour routine limit and the 300/hour account limit, leaving room for Nova's other routines. Over the cap, deliveries stay `pending` and are merged into the next allowed one.
- **Quiet hours:** during `quiet_hours` only `cat.failed` and `feed.question` are sent; the rest wait and are batched at the end.
- **Restart:** `pending` deliveries are picked up again on node start.
- **Retention:** deliveries older than 14 days are deleted.

### Loop prevention

- Actions through the external endpoint are marked: `message_cat`, `spawn_cat`, `cancel_turn` and `answer_question` record `(agent_id, client_id, at)` in memory (and the audit event).
- For a target linked to `client_id`, events of that cat within `suppress_external_secs` (default 15 min) after an external action are **not** sent when they are the direct echo: `cat.turn_finished` or `cat.done` right after a cancel, and a `feed.updated` answer by the external client. A later `cat.failed` or a new `feed.question` from that cat **is** sent, because it is new information; the payload then carries `"after_external_action": true`.
- A per-cat cooldown: at most one delivery per cat per 5 minutes, except `cat.failed`.
- The routine instruction should say: do not message a cat only because a webhook reported the result of your own earlier message.

## Deployment

- Run it on the always-on node (Docker homelab, `deploy/docker-compose.yml`), because the Mac sleeps and Purrvisors are meant to live on the lab node (`docs/sync.md`, "Agent ownership").
- Put HTTPS in front (Caddy, Traefik, Tailscale Funnel or a Cloudflare tunnel). Expose **only** `/mcp/external` publicly; keep `/api/v1`, `/mcp/` (agent tokens) and `/ws/` off the public route. Example Caddy:

```
meowstro.example.net {
  @ext path /mcp/external
  handle @ext {
    reverse_proxy meowstro:7777
  }
  handle {
    respond 404
  }
}
```

- Optional: allowlist Grok Bot's egress IPs at the proxy.
- Outbound webhooks need egress HTTPS from the node to the Grok Bot webhook URL; no inbound port is needed for part 2.
- **Which cats are reachable:** cats whose `agent.node_id` is this node. Cats owned by the Mac or another peer appear as read-only replicas: reads work (their transcript may be cut by `sync.history_days`), writes answer `replica`, and forwarding to the owner is not implemented. Remote spawn on another node is not implemented. So spawn Purrvisors and cats on the always-on node if Nova should manage them. The error hint names the owner node.

## Milestones (one assignment per cat)

| # | Assignment | Scope | Acceptance |
|---|---|---|---|
| 1 | Clients and storage | migration 0031 (`external_client`, sync registry), token create/hash/verify, admin routes for clients, audit events | tokens shown once; revoked/expired refused; local token, pairing key and external token do not cross endpoints; pairing key gets `403` on admin routes |
| 2 | Endpoint and read tools | `/mcp/external`, JSON-RPC, scopes in `tools/list`, `overview`, `get_cat`, `read_transcript`, `list_feed`, allowlist, rate limit, audit | a Grok Bot connector (or MCP inspector) lists and calls the read tools with a bearer token; outputs compact; `readOnlyHint` set |
| 3 | Write tools | `message_cat`, `spawn_cat`, `cancel_turn`, `answer_question` with the safety rules; idempotency | replica writes refused; slash/shell refused; approvals, diffs, merge requests, loop Hairballs refused; spawn limit |
| 4 | Webhooks | tables, encrypted key, admin routes, sender with selection, filters, debounce, dedupe, retry, rate cap, quiet hours, loop prevention | fake receiver gets batched deliveries with the `Authorization: Bearer` header; retries and caps verified with a fake clock |
| 5 | UI and docs | Settings tab "External access", docs updates | create/rotate/revoke a client and configure/test a webhook from the app |
| 6 (later) | OAuth 2.1 + PKCE, forwarding writes to a cat's owner node, sign-off-free review summaries | | |

## Tests

Backend (`go test -race ./...`), e2e in `backend/internal/api` with `provider.Fake`:

- `/mcp/external` routing does not hit the agent handler; `GET` → 405.
- Auth: missing, wrong, revoked, expired token → 401; `?token=` → 401; local token and pairing key → 401; external token on `/api/v1/agents` → 401; 10 failures → 429.
- Scopes: read-only client sees only read tools; calling a write tool → `forbidden`.
- Allowlist: cats outside it are `not_found` in every tool.
- Replicas (two-node harness `startNodes`): read shows `replica: true`; `message_cat`, `cancel_turn`, `answer_question` → `replica`.
- `message_cat` with `/new` or `!ls` → `bad_request`, nothing queued.
- `answer_question`: question answered and cat poked; approval, diff, merge request, loop Hairball, add-project → `needs_user`; answer not in options → `bad_request`.
- Idempotency: replay returns the same result; changed arguments → `conflict`.
- Audit: one `external.mcp_call` per call, no token in payload.
- Webhooks with an `httptest` receiver: event mapping (done vs idle vs cancelled), filters, debounce batching, dedupe, retry schedule, non-retryable 4xx, hourly cap, quiet hours, suppression after external actions, key stored encrypted (raw DB value is not the key), key never in API responses, pending deliveries resumed after restart.
- `TestSyncRegistryCoversSchema` passes with the new tables in `syncNotSynced`.

Frontend: `flutter analyze && flutter test` for the new tab.

## Docs to update

- `docs/api.md`: external endpoint, admin routes for clients and webhooks, new error codes.
- `docs/auth.md`: the external client token as a fourth credential class, scoped to `/mcp/external`.
- `docs/mcp-tools.md`: new section "External MCP endpoint" with the tool table (the agent catalog stays separate).
- `docs/data-model.md`: new tables, migration 0031.
- `docs/sync.md`: new tables listed as not synced.
- `docs/features.md`: checklist entries; `deploy/docker-compose.yml` comment or a short deploy note for the reverse proxy.
- `docs/ui/storyboard.md` and `docs/ui/prototype/` for the Settings tab.

## Caveats found in the code

- `docs/features.md` still lists node keys and oplog sync as not done, and `docs/sync.md`'s status line says "No node key exchange yet"; `docs/auth.md` and the code show stage 4b built. `docs/mcp-tools.md` is marked "design, not final". This spec follows the code.
- `AnswerFeed` has side effects: a merge-request `diff` answered `Approve` merges the work, and approval items release a waiting tool call. Hence `answer_question` only takes plain questions.
- `Manager.Send` with `source == "user"` runs slash commands and `!shell`. The external path uses another source and refuses such text.
- `SpawnAgent` (user path) does not enforce a Purrvisor's `max_children`/`max_depth`; only `SpawnChild` does.
- Writes on replicas are refused (`409 replica`); forwarding is not built. Nova can only steer cats on the node it connects to.
- `auth.Token` accepts `?token=`; the external endpoint must not.
- "blocked" is not a stored status: `set_status` maps it to `waiting`. A turn that ends without `report_done` becomes `idle`, not `done`.
- `event` is node-local (not synced), so the audit trail lives on the node that served the call.
