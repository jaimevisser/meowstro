# Roadmap

| Milestone | Goal | Exit criteria |
|---|---|---|
| **M0 Design** (now) | Docs, schema, UI prototype | Reviewed and agreed |
| **M1 Skeleton** | Go node serves API on SQLite; Flutter shell with panes, cat avatars, mocked data from the real API; Docker image | `docker run` node; app lists projects/agents from DB |
| **M2 One agent, one node** | GitHub import, worktrees, Claude account login + headless adapter, chat, diff pane | Spawn an agent on a GitHub project, chat, see diff, open PR |
| **M3 Mesh** | OIDC auth, node keys, oplog sync, failover leases, capabilities, offload, mesh git remotes, docker capability probe | Spawn on lab box from Mac; project with no upstream cloned between nodes |
| **M4 Purrvisors** | MCP tools, spawn tree, feed with images, ACP adapter | Purrvisor spawns two agents on different nodes and asks a question with a screenshot |
| **M5 Canvas** | Canvas items/edges, terminals, agent-created items | Project canvas with note, diagram, file, live terminal |
| **M6 Mac app** | Menu-bar packaging, launch at login, polished macOS UI | Install `Meowstro.app`, node runs in the tray |
| **Later** | Android + other OS, mTLS, isolated docker per agent, other upstreams, usage tracking | — |

Open questions are tracked at the bottom of [architecture.md](architecture.md) as they arise; current ones:

- Provider spike (before M2): confirm `claude setup-token` env/scopes, Copilot CLI ACP + token auth, macOS Keychain behaviour with `CLAUDE_CONFIG_DIR`. See [providers.md](providers.md#credential-sync).
- Failover with only two nodes has no quorum; currently opt-in per agent with fencing epochs ([sync.md](sync.md)).
- Diagram format beyond Mermaid (Excalidraw-compatible JSON?).

Decided: Mac app embeds the node as a background login-item process ([architecture.md](architecture.md#packaging)); OIDC for humans + node keys for mesh ([auth.md](auth.md)).
