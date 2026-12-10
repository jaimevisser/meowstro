# Planned features

Legend: `[ ]` planned · `[~]` in progress · `[x]` done. Milestone tags refer to [roadmap.md](roadmap.md).

## Backend

### Core / storage
- [ ] SQLite store with migrations, WAL, FTS5 search (M1)
- [ ] Blob attachments in DB (images, screenshots) (M1)
- [ ] Event log + resumable event stream (M1)

### Node mesh
- [ ] Pairing with one-time code and bearer tokens (M3)
- [ ] Capability advertisement (os, docker mode, accounts, load) (M3)
- [ ] Offload agents to a peer node; event relay back (M3)
- [ ] Peer offline handling (`unreachable` state, reconnect) (M3)
- [ ] mTLS between nodes (later)

### Git
- [ ] Upstream driver: GitHub via `gh` (list repos, clone, push, PR) (M2)
- [ ] Other upstreams: GitLab, Gitea (later)
- [ ] Mesh remotes: serve/clone/fetch/push repos node↔node via smart HTTP (M3)
- [ ] Per-agent worktrees on generated branches (M2)
- [ ] Diff / changed-file API, merge, push, open PR (M2)

### Agents and providers
- [ ] Provider accounts with isolated HOME per login (M2)
- [ ] Login flow through PTY (M2)
- [ ] Claude headless stream-json adapter (M2)
- [ ] ACP adapter (M4)
- [ ] Normalized transcript + session resume (M2)
- [ ] Permission requests surfaced to feed (M2)
- [ ] Per-account usage / rate-limit tracking (later)

### Purrvisors
- [ ] Purrvisor agent kind with multi-project access (M4)
- [ ] MCP tool server: spawn_agent, message_agent, ask_user, post_to_feed, canvas_add, … (M4)
- [ ] Spawn limits (depth, children, budget) (M4)
- [ ] Feed messages with images / rendered app screenshots (M4)

### Sandbox
- [ ] Docker capability probe (`none` / `host` / `isolated`) (M3)
- [ ] Per-agent isolated docker daemon (rootless / sysbox / DinD) (later)
- [ ] Container-detection default: no docker when node itself is in a container (M3)

### Canvas
- [ ] Per-project canvas items: note, diagram (Mermaid), file view, agent terminal, image (M5)
- [ ] Edges between items (M5)
- [ ] Agents can add/modify canvas items via MCP (M5)

### Packaging
- [ ] Docker image + compose example (M1)
- [ ] macOS menu-bar app (systray wrapper), launch at login (M6)

## Frontend (Flutter)

- [ ] macOS app shell with three-pane layout (resizable) (M1)
- [ ] Left pane: search, "Needs you" feed, projects, Purrvisors, working agents (M1)
- [ ] Procedural cartoon-cat avatars (colors, markings, eyes) from seed (M1)
- [ ] Center: chat view for agents/Purrvisors (M2)
- [ ] Center: infinite canvas for projects (M5)
- [ ] Right pane: diff / changed files for agents and feed items (M2)
- [ ] Feed: answer questions, approve, view images (M4)
- [ ] Node switcher / status badges (docker mode, online) (M3)
- [ ] Account management and login terminal (M2)
- [ ] Android layout (single pane + bottom nav) (later)
- [ ] Windows / Linux / iOS / web (later)

## Ideas / backlog

- Notifications (macOS, Android push) for feed items
- Agent templates / role prompts
- Cost dashboards per account
- Cat adoption screen: re-roll an avatar, keep favourites
- Import/export a project (DB + repo bundle)
