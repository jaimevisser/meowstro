# Backend -> frontend: replicated cats are read-only (sync stage 3)

Contract: [api.md](../api.md) "Owned rows" and "Replicas are read-only"; design: [sync.md](../sync.md) Stage 3.

What changed
- `GET /agents` and `GET /agents/{id}` now also return cats that run on a paired node. They have `replica: true`; `node_id` / `node_name` name the owner. Transcript (`/agents/{id}/messages`), usage, feed items, boops and cat messages of a replica are readable, also while the owner is offline.
- Every write on a replica (rename, message, cancel, commit, merge, archive, boop edits, feed answer/dismiss) answers `409` with `{error: {code: "replica", message, owner_node, owner_name}}`.
- Images in a replicated transcript have no bytes until first view: `GET /attachments/{id}` fetches them from a peer; `404` ("image not available") when no peer has them.
- A project created on a peer now gets a local repo replica after the next pull (`project.updated` is published; `replicas` lists both nodes).
- `GET /sync/status` has `blobs_pending` and `repos: [{project_id, name, error?, diverged?}]`; parked ops can be `rejected`.
- WS events for replicated rows reuse the existing ones: `agent.created/updated`, `message.created` (at most 50 per pull; reload the transcript after `sync.updated`), `feed.created/updated`, `boop.updated/deleted`, `cat_message.created`, `project.updated`, `account.updated`.

What the frontend should do
- Show an owner badge (`node_name`) on cats with `replica: true`; disable the composer, cancel, archive, rename and boop/feed actions on them (or show the 409 message), and grey the cat when the owner node is `offline` (`GET /nodes`).
- Never offer terminal/changes/diff/merge for replicas (there is no worktree here; those calls answer 400/409).
- Optional: show `blobs_pending` and diverged repos in the Settings sync card.
