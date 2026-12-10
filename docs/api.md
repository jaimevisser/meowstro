# API (v1)

JSON over HTTP plus one WebSocket for live events. Used by the Flutter client and by peer nodes. All JSON keys are `snake_case`; ids are ULID strings; times are unix milliseconds. Errors: HTTP status + `{"error": {"code": "not_found", "message": "…"}}`.

## Auth

- **Local listener** (default `127.0.0.1:7777`): `Authorization: Bearer <local token>`. The token is generated on first start and stored at `<data>/local-token` (mode 0600); the macOS app reads it from there. The Docker image prints it once and can disable it when OIDC is configured.
- **OIDC listener**: `Authorization: Bearer <JWT from the configured issuer>` (see [auth.md](auth.md)).
- `GET /healthz` is open. For WebSockets pass `?token=` (browsers/Flutter cannot set headers on every platform).

## Objects

```jsonc
Node     {id, name, is_self, url, status: "online|offline", capabilities: {os, arch, in_container, docker: {mode: "none|host|isolated"}, git, gh, browser}, last_seen_at}
Account  {id, provider, protocol: "claude-headless|acp|fake", label, command, credential_kind: "token|login",
          nodes: [{node_id, node_name, status: "ready|logged_out|error"}]}
Project  {id, name, upstream_kind: "none|github", upstream_url, default_branch, context, settings: {}, agent_count,
          replicas: [{node_id, node_name, synced_at}]}
Agent    {id, name, kind: "agent|purrvisor", avatar_seed, project_id, project_ids: [], parent_id, node_id, node_name,
          account_id, account_label, status: "idle|working|waiting|done|failed", status_text, branch, worktree_path,
          context, settings: {}, changes: {files, added, removed}, tasks_running, created_at}
Message  {id, session_id, agent_id, seq, role: "user|assistant|tool_call|tool_result|system",
          content: [{type: "text", text} | {type: "tool_use", name, input} | {type: "tool_result", text} | {type: "image", attachment_id}], created_at}
FeedItem {id, agent_id, agent_name, avatar_seed, kind: "question|message|approval|diff", title, body, options: [], diff_ref,
          attachments: [attachment_id], state: "open|answered|dismissed", answer, created_at}
CanvasItem {id, project_id, type: "note|diagram|file|terminal|image", x, y, w, h, z, data: {}}    // data: note {title,text}; diagram {title,mermaid}; file {title,path,ref}; terminal {agent_id|task_id}; image {title,attachment_id}
CanvasEdge {id, project_id, from_item, to_item, label}
Task     {id, agent_id, name, command, cwd, state: "running|exited|failed|killed|timeout", exit_code, started_at, ended_at}
Usage    {account_id, label, windows: [{window, used, quota, percent, resets_at}]}
Command  {name, args, description, scope: "both|agent|purrvisor", handler: "ui|node|provider|prompt"}
```

## REST (`/api/v1`)

| Method & path | Purpose |
|---|---|
| `GET /info` | `{node: Node, version}` |
| `GET /nodes`, `POST /nodes` `{url, token?}` | list peers, add/pair a peer |
| `GET /accounts`, `POST /accounts` `{provider, protocol, label, command?, credential_kind, token?}` | provider accounts |
| `PATCH /accounts/{id}`, `DELETE /accounts/{id}` | edit/remove |
| `POST /accounts/{id}/login` | start login PTY on this node → `{ws: "/ws/pty/<id>"}` |
| `GET /usage` | `[Usage]` for the usage widget |
| `GET /projects`, `POST /projects` `{name, upstream_kind, upstream_url?}` | list/create (GitHub clones on create) |
| `GET /projects/{id}`, `PATCH /projects/{id}` `{name?, default_branch?, context?, settings?}` | read/edit |
| `GET /github/repos?q=` | repos via `gh` for the Add project sheet |
| `GET /projects/{id}/canvas` | `{items: [CanvasItem], edges: [CanvasEdge]}` |
| `POST /projects/{id}/canvas/items`, `PATCH /canvas/items/{id}`, `DELETE /canvas/items/{id}` | canvas items |
| `POST /projects/{id}/canvas/edges`, `DELETE /canvas/edges/{id}` | canvas edges |
| `GET /agents?kind=&project_id=`, `POST /agents` | list / spawn `{name?, kind, project_id?, project_ids?, account_id, node_id?, task?, context?, settings?, parent_id?, branch?}` |
| `GET /agents/{id}`, `PATCH /agents/{id}` `{name?, context?, settings?, avatar_seed?}`, `DELETE /agents/{id}` | read/edit/archive |
| `GET /agents/{id}/messages?after_seq=` | transcript |
| `POST /agents/{id}/messages` `{text}` | send a message (slash commands are handled here) |
| `POST /agents/{id}/cancel` | interrupt the current turn |
| `GET /agents/{id}/changes` | `{files: [{path, status, added, removed}]}` |
| `GET /agents/{id}/diff?path=` | `{path, unified}` (no path = whole diff) |
| `POST /agents/{id}/merge` `{strategy?}`, `POST /agents/{id}/commit` `{message?}` | git actions on the worktree |
| `GET /agents/{id}/tasks`, `GET /tasks/{id}/output?since=`, `POST /tasks/{id}/input` `{text}`, `POST /tasks/{id}/stop` | background tasks |
| `GET /feed?state=open`, `POST /feed/{id}/answer` `{answer}`, `POST /feed/{id}/dismiss` | "needs you" feed |
| `GET /attachments/{id}`, `POST /attachments` (raw body + `Content-Type`) | image bytes |
| `GET /search?q=` | `[{kind, ref_id, title, snippet}]` |
| `GET /commands?agent=` | `[Command]` for the composer autocomplete |

## Streams

- `WS /ws/events?after=<event_id>&token=` — JSON frames `{id, at, type, agent_id, project_id, payload}`. Types: `agent.created`, `agent.updated`, `message.created`, `message.delta` (payload `{text}`), `feed.created`, `feed.updated`, `canvas.changed`, `task.updated`, `task.output`, `node.status`, `usage.updated`. Frames after `after` are replayed first; clients re-fetch objects by id on `*.updated`.
- `WS /ws/pty/{id}?token=` — raw terminal bytes in both directions (login PTYs, tasks, worktree shells).

## Peer-only

- `GET/POST /git/{project}.git/…` — git smart HTTP (mesh remote).
- `POST /mesh/spawn` — run an agent here on behalf of another node.

## Agent MCP

Per-agent MCP server at `/mcp/{agent_token}`; catalog in [mcp-tools.md](mcp-tools.md).
