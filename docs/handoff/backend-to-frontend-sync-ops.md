# Backend -> frontend: shared-table sync status (stage 2)

`GET /sync/status` peers now carry real `ops` (it was `null`), and the response has a top-level `parked`. Shape: [api.md "Sync status"](../api.md).

```json
{"node_id": "...", "parked": [{"origin": "...", "seq": 7, "table": "canvas_item", "pk": "...", "error": "FOREIGN KEY constraint failed", "at": 1797600000000}],
 "peers": [{"node_id": "...", "name": "...", "status": "online",
   "memory": {"tip": "...", "ok_at": 0, "attempt_at": 0, "error": "", "syncing": false},
   "ops": {"ok_at": 1797600000000, "behind": 0, "needs_resync": false, "error": ""}}]}
```

What to show in Settings -> Cat Trees, next to the memory line:

- `ops.ok_at` = 0: "not synced yet"; else "projects & canvas synced N s ago".
- `ops.behind > 0`: "N changes behind" (shrinks while it pulls).
- `ops.error != ""`: show it (includes "op from X is N min ahead of this node's clock", i.e. clock skew on the peer).
- `ops.needs_resync`: "needs a full resync" (nothing the UI can do yet; the snapshot comes with stage 4).
- `parked.length > 0`: "N changes could not be applied" with the list on tap (usually a project name that two nodes created independently, or a row whose parent is missing; retried every round).

Behaviour the UI gets for free: remote changes arrive as the existing `project.created/updated/deleted`, `canvas.changed` and `git_credentials.changed` events (plus `sync.updated {kind:"ops"}`), so the project list, canvas and credentials refresh without new code.

Heads-up: a project created on another node appears in `GET /projects` with `replicas: []` on this node (the repo itself syncs in stage 3). Starting a cat in it is not expected to work until then (not verified); consider disabling "new cat" for projects without a local replica.
