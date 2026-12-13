# State sync and failover

> **Implementation status:** design only. The node registers peers and polls their health/capabilities; oplog sync, leases/failover and checkpoints are not implemented. Purrvisors currently run on the node they were created on.

Supersedes the "owned by the node it was created on" idea in earlier drafts: connected nodes **converge on shared state**, and work survives a node going away.

## Data classes

| Class | Examples | Writers | Sync strategy |
|---|---|---|---|
| **Owned, append-mostly** | `session`, `message`, `event`, `worktree`, agent runtime status | the node currently *owning* the agent | one-way replication of an op log; no conflicts |
| **Shared, multi-writer** | `project`, `canvas_item`, `canvas_edge`, `agent` metadata, `feed_item` state/answers | any node / UI | per-row last-writer-wins using a **hybrid logical clock** (HLC), tombstones for deletes |
| **Node-local** | account homes, repos, worktree contents, node key, `account_node` login state | one node | never synced (only summaries) |
| **Secrets** | account tokens | via UI | synced only as ciphertext wrapped to each node's key |

Canvas notes are the one place where concurrent edits to the *same* field matter; v1 uses LWW per item, a text CRDT can come later.

## Mechanism

- Every write to a synced table also appends to `oplog(node_id, seq, hlc, table, pk, op, cols_json)` in the same transaction (migration 0002).
- Peers keep a cursor `(peer_node_id, last_seq)`. A connected pair exchanges ops after each other's cursor over the mesh WebSocket and applies them with LWW on `(hlc, node_id)` tie-break. Application is idempotent.
- Blobs (`attachment`) sync by sha256 on demand.
- Chosen over `cr-sqlite`/other CRDT extensions to stay CGO-free and keep one plain SQLite file; the oplog approach is small because most tables are single-writer.

## Standalone → connected

A node that has run alone simply has its own rows. On first connect, op logs are exchanged and merged; IDs are ULIDs so nothing collides. Projects with the same upstream URL on both nodes are offered for merging into one project with two replicas.

## Agent ownership, leases and failover

- Each agent has `owner_node`, `epoch` (fencing counter) and a lease the owner renews while connected.
- **Decision: Purrvisors are hosted on the always-on homelab node.** They keep running while the Mac sleeps and spawn agents on any connected node (including the Mac when it is up). The Mac is for agents that need local resources. Because Purrvisors never live on a laptop, Purrvisor failover is not needed; failover applies to ordinary agents only. A Mac-only setup (no homelab) can still host Purrvisors locally.
- If the owner is unreachable past the lease TTL and the agent has `failover = true`, another node that (a) holds a ready login for its account and (b) holds a replica of the project claims it: `epoch += 1`, resumes the session, continues. When the original node returns it sees the higher epoch, stops its copy and syncs back (**fencing**). With only two nodes there is no quorum, so failover is opt-in per agent and always visible in the feed ("Whiskers moved to lab-box").
- **Resuming on a new node**: the normalized transcript is replicated, but a provider's native session state (e.g. Claude's session file) lives in the account home. Order of preference: (1) replicate the provider session file as part of the session (Claude: small JSONL), resume natively; (2) otherwise start a fresh session seeded with the transcript summary + last N turns. Adapter declares which it supports.
- **Work in flight**: worktrees are node-local, so agents **checkpoint**: periodic WIP commits to `refs/meowstro/wip/<agent>` pushed to a peer replica (`mesh` remote). A failover agent starts its worktree from the latest checkpoint; uncommitted changes since then are lost (documented, and the checkpoint interval is configurable).
- A sleeping laptop is just "offline": the lab node keeps its own Purrvisors and agents running; the UI can connect to the lab node directly (its URL plus the local token or OIDC) while the Mac is away.

## UI implication

The app can connect to several nodes and merges their views; when one node is down its agents show an *unreachable* badge, or *moved* if failed over.
