# API sketch

Used by the Flutter client and by peer nodes (peers authenticate with a node token, clients with a user token). JSON over HTTP plus one WebSocket for live events. Not final.

## REST (`/api/v1`)

| Method & path | Purpose |
|---|---|
| `GET /nodes`, `POST /nodes/pair` | list peers, pair a new node |
| `GET /capabilities` | this node's capabilities |
| `GET/POST /accounts`, `POST /accounts/{id}/login` | provider accounts, start login PTY |
| `GET/POST /projects`, `POST /projects/import` | projects; import from upstream (`github`) or mesh peer |
| `GET /projects/{id}/canvas`, `PUT /canvas/items/{id}` | canvas read/update |
| `GET/POST /agents`, `GET /agents/{id}` | list/spawn agents (`kind`, `project`, `node`, `account`, `task`) |
| `PATCH /agents/{id}`, `PATCH /projects/{id}` | edit name, `context`, `settings` (Purrvisor role, limits, project defaults) |
| `GET /commands?agent=` | slash commands available to a chat ([slash-commands.md](slash-commands.md)) |
| `GET /agents/{id}/messages?after=` | transcript |
| `POST /agents/{id}/messages` | send user message |
| `POST /agents/{id}/cancel` | interrupt |
| `GET /agents/{id}/changes`, `GET /agents/{id}/diff?path=` | files changed / unified diff in worktree |
| `POST /agents/{id}/merge` | merge, push, or open PR |
| `GET /feed?state=open`, `POST /feed/{id}/answer` | "needs you" feed |
| `GET /agents/{id}/tasks`, `GET /tasks/{id}/output?since=`, `POST /tasks/{id}/input`, `POST /tasks/{id}/stop` | background tasks (also exposed to agents as MCP tools) |
| `GET /attachments/{id}` | image bytes |
| `GET /search?q=` | FTS search |

## Streams

- `WS /ws/events?after=<event_id>` — typed events: `agent.status`, `message.delta`, `feed.created`, `canvas.changed`, `node.status`.
- `WS /ws/pty/{agent_id}` — raw terminal bytes for canvas terminal cards.
- `WS /ws/task/{task_id}` — live output of a background task.

## Peer-only

- `GET/POST /git/{project}.git/…` — git smart HTTP (mesh remote).
- `POST /mesh/spawn` — run an agent here on behalf of another node; returns agent id, events relayed via `/ws/events`.

## Agent MCP

Per-agent MCP server; full tool catalog in [mcp-tools.md](mcp-tools.md).
