# Placed tasks (worker placement), for the UI

Contract: [api.md](../api.md) rows "Placed tasks" and "Worker settings", Peer-only `/mesh/jobs`; design [work-nodes.md](../work-nodes.md) W-B.

- Task JSON (additive): `node_id`, `node_name`, `placement` (`local`|`pinned`), `snapshot`, `base_head`, `snapshot_dirty`, `reason`. Show where a task ran ("on <node_name>", snapshot sha8, N uncommitted files).
- New task state `unknown` (outcome not known, never retried automatically). A `running` placed task with a `reason` is "worker unreachable".
- `POST /tasks/{id}/retry` for `unknown`/`failed` placed tasks: returns the NEW task. Offer it as an explicit button.
- `GET`/`PUT /settings/worker` `{enabled, projects, heavy_slots}` (a worker setting); `GET /info` / `GET /nodes` capabilities carry `worker {enabled, projects, slots_free, queued}` for a node picker. `GET`/`PUT /projects/{id}/snapshot-exclude`.
- `task_start` MCP got `node`; nothing else to do for the UI.
