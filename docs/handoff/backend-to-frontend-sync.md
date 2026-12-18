# Sync status (stage 1: memory repo)

Backend now syncs the memory repo between paired nodes. Contract: [api.md](../api.md) "Peer-only" / "Sync status".

## New
- `GET /sync/status` → `{node_id, peers: [{node_id, name, status, memory: {tip, ok_at, attempt_at, error, syncing}, ops: null}]}`
- `POST /sync/run` → one pull against every reachable peer, answers like the GET (a "Sync now" button).
- WS event `sync.updated` `{node_id}` after each pull attempt: re-fetch `GET /sync/status`.
- Existing `knowledge.updated` is also published after a pull changed files, so the Knowledge page refreshes by itself.

## What to show (Settings → Cat Trees, per peer node)
- `ok_at > 0`, no `error`: "memory synced 12 s ago" (relative from `ok_at`); `ok_at == 0`: "memory not synced yet".
- `error != ""`: "memory sync failed: <error>" (red), plus the "synced N ago" of the last success if `ok_at > 0`.
- `syncing`: small spinner. Peer `status == "offline"`: grey the line, keep the last "synced ... ago".
- `ops` is always `null` for now (stage 2); ignore it.

Nothing else changes for the UI. Delete this note once handled.
