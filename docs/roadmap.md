# Roadmap

| Milestone | Goal | Exit criteria |
|---|---|---|
| **M0 Design** (done) | Docs, schema, UI prototype | Reviewed and agreed |
| **M1 Skeleton** | Go node serves API on SQLite; Flutter shell with panes, cat avatars, mocked data from the real API; Docker image | `docker run` node; app lists projects/agents from DB |
| **M2 One agent, one node** | GitHub import, worktrees, Claude account login + headless adapter, chat, diff pane | Spawn an agent on a GitHub project, chat, see diff, open PR |
| **M3 Mesh** | pairing key (+ optional OIDC), signed node keys, oplog sync, failover leases, capabilities, offload, mesh git remotes, docker capability probe | Spawn on lab box from Mac; project with no upstream cloned between nodes |
| **M4 Purrvisors** | MCP tools, spawn tree, feed with images, ACP adapter | Purrvisor spawns two agents on different nodes and asks a question with a screenshot |
| **M5 Canvas** | Canvas items/edges, terminals, agent-created items | Project canvas with note, diagram, file, live terminal |
| **M6 Mac app** | Menu-bar packaging, launch at login, polished macOS UI | Install `Meowstro.app`, node runs in the tray |
| **Later** | Android + other OS, mTLS, isolated docker per agent, other upstreams, usage tracking | — |

Open questions are tracked at the bottom of [architecture.md](architecture.md) as they arise; current ones:

- Provider spike (before M2): confirm `claude setup-token` env/scopes, Copilot CLI ACP + token auth, macOS Keychain behaviour with `CLAUDE_CONFIG_DIR`. See [providers.md](providers.md#credential-sync).
- Failover with only two nodes has no quorum; currently opt-in per agent with fencing epochs ([sync.md](sync.md)).
- Diagram format beyond Mermaid (Excalidraw-compatible JSON?).

Decided: Mac app embeds the node as a background login-item process ([architecture.md](architecture.md#packaging)); pairing key for mesh nodes, OIDC optional for humans ([auth.md](auth.md)).

## Implementation status (see [features.md](features.md) for detail)

- **Done in code:** M1 skeleton, most of M2 (worktrees, accounts, Claude headless adapter, chat, diff, tasks, MCP), the Purrvisor tools of M4 (without ACP), canvas API, usage tracking, Docker image, macOS packaging pipeline, Copilot provider, boops (schedule and node start; wake-ups are one-time boops), cat-to-cat messaging, account homes inside the data folder, user MCP servers (Playwright verified), project activity dot, one-call app shutdown (untested for real).
- **In progress:** node sync ([sync.md](sync.md)): stages 0-2 built (memory repo, projects, canvas, git credentials metadata, settings); stage 3 (agents, feed, replicas) and stage 4a (snapshots for late joiners) built; stage 4b (Ed25519 node keys, sealed secrets) built. Not started: offload, mesh git remotes, failover, ACP adapter, per-agent isolated Docker, preview URLs, CLI shim.
- **Deviations from the design:** the local listener is loopback TCP with a token file instead of a Unix socket; agent turns spawn one provider process per turn (session resumed by id) instead of a long-lived process; unknown slash commands are forwarded to the provider.

## Reliability (Miso proposals)
- [x] W1-A effective-toy-aware base/role instructions (core/context.go) — Gearbox
- [x] W1-B opt-in model evaluation harness, scripted vs real runs — Widget
- [x] W1-C least-privilege spawn presets (researcher/implementer/tester/reviewer/documenter) — Cogs
- [x] W1-D report_done evidence (no "no need to review" on zero files; observed branch/HEAD/dirty/checks) — Cogs
- [x] W2 persisted structured assignments (goal/scope/acceptance/checks), evidence tied to assignment+revision, reported vs verified in supervisor/UI (Pixel), stale/failed/missing checks never verify, non-code review
- [x] W3 deterministic context-budget/reuse guidance, repeated-failure escalation
- [x] G1/G2 general delegation: requirement types check, supervisor_review, evidence (claims only), peer_review (MCP, designated reviewer), human_signoff (user-only `/signoff`); kind `general`, constraints/deliverables, derived completion, `review_assignment`. Contract in docs/api.md and docs/mcp-tools.md
- [ ] Adaptive routing, gated on real evaluation data
- Evidence acceptance (Miso): historical tasks informational only; reused kitten pass on A then edit B stays unverified; same-HEAD dirty tree, interrupted task, zero-file research deliverable never verify; verification state separate from lifecycle/approval.
- [x] B2 eval hardening (provider-specific live caps, usage-unavailable stop, no-op/hash-error/tamper negatives) — Widget; node-level ask_user routing eval planned with W2
- [x] Grok Build (`grok`) provider and Litter box row, built against a fake `grok` and the signed-out real binary ([providers.md](providers.md#grok-build-grok))
- [ ] Grok Build: first signed-in run (turn, resume, Meowstro MCP tools, `grok models`/`usage --json` output, login approval) to retire the unverified list
- [ ] Work-only nodes ([work-nodes.md](work-nodes.md)): W-A node-wide heavy-task limits and queue, W-B explicit remote placement on a headless worker, W-C automatic placement (Whiskers)
