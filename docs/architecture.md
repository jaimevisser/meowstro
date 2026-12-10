# Architecture

## Overview

```
 Flutter app ──HTTP/WS──► Node A (Mac, menu-bar app) ◄──mesh (HTTP/WS)──► Node B (lab box, Docker)
                              │                                              │
                     SQLite (meowstro.db)                            SQLite (meowstro.db)
                     git repos + worktrees                           git repos + worktrees
                     agent processes (ACP / claude headless)         agent processes
```

A **node** is one backend instance. The UI connects to one or more nodes; nodes also connect to each other. Each node owns its own SQLite file and is authoritative for the agents, worktrees and sessions it runs. Connected nodes converge on shared state (projects, canvas, feed, agent metadata) and agents can fail over when a node disappears; see [sync.md](sync.md).

## Backend packages (planned)

| Package | Responsibility |
|---|---|
| `internal/store` | SQLite access (modernc.org/sqlite, WAL), migrations, FTS search |
| `internal/api` | HTTP + WebSocket server for UI and peers; auth |
| `internal/mesh` | peer registry, pairing, capability exchange, remote calls, event relay |
| `internal/git` | clone/fetch/push, worktrees, diffs; upstream drivers |
| `internal/upstream` | `github` (via `gh`), `mesh` (peer node), later gitlab/gitea |
| `internal/provider` | provider accounts, home dirs, login flows, ACP + claude-headless adapters |
| `internal/agent` | agent lifecycle, sessions, transcript normalization, scheduling |
| `internal/purrvisor` | MCP tool server handed to Purrvisors (spawn, feed, projects) |
| `internal/task` | background task PTYs, output ring, wake-up triggers, poke into sessions |
| `internal/canvas` | canvas item/edge CRUD, terminal attach |
| `internal/sandbox` | docker capability detection and per-agent container isolation |
| `internal/feed` | "needs you" feed, attachments |
| `cmd/meowstro` | entrypoint; `serve`, `pair`, `login` subcommands |
| `app/mac` | menu-bar wrapper (see [Packaging](#packaging)) |

## Node mesh

- **Auth**: OIDC (Authentik) for humans, signed node keys for node↔node, Unix-socket local trust for a standalone Mac node. See [auth.md](auth.md).
- **Capabilities** are advertised and refreshed on connect (`node.capabilities` JSON):
  ```json
  { "os": "linux", "arch": "arm64", "in_container": true,
    "docker": { "mode": "none|host|isolated", "detail": "…" },
    "git": true, "gh": true, "accounts": ["acct_01H…"], "max_agents": 8 }
  ```
- **Offloading**: a Purrvisor (or the user) chooses a target node when spawning an agent. The scheduler filters by capability (needs docker? has the provider account? has the repo or can fetch it?) and load, otherwise the user's explicit choice wins. The spawning node keeps the parent/child link; the executing node runs the process and streams events back.
- **Event relay**: each node exposes one WebSocket event stream. A node subscribes to peers it has remote agents on and mirrors events into its own `event` table, so the UI only needs one node connection (it can also connect to several).
- **Failure**: a peer going offline marks its agents `unreachable` (not failed); they resume streaming on reconnect since the executing node keeps running.

## Git model

- Each project has one **replica** per node that needs it (`project_replica`): a bare clone under `<data>/repos/<project>.git`.
- **Upstream drivers** (`internal/upstream`) implement `Clone`, `Fetch`, `Push`, `ListRepos`. v1: `github` shells out to `gh` (auth, repo list, PR create) and plain `git`. Projects with `upstream_kind = none` are created locally and the creating node is `is_origin`.
- **Mesh remotes**: when no upstream is reachable, a node serves its replicas over git smart-HTTP at `/git/<project>.git` (authenticated with the node token via `git http-backend`). Peers add it as remote `mesh-<node>` and clone/fetch/push. Pushes to a peer land on `refs/meowstro/<node>/*` first to avoid clobbering; `meowstro sync` fast-forwards the origin branch.
- **Worktrees**: every agent gets `git worktree add <data>/work/<project>/<agent> -b agent/<name>/<slug>` from the project's bare repo. Parallel agents never share a working directory. Purrvisors don't get a worktree unless they spawn work; they read via short-lived read-only worktrees.
- **Results**: an agent finishing produces a diff (feed item `diff`), then the user (or Purrvisor, if allowed) merges / opens a PR via the upstream driver / pushes to a mesh peer.

## Docker capability

Each node probes at start and on demand:

| Mode | Meaning | When |
|---|---|---|
| `host` | Agents may use the node's Docker daemon | Bare-metal/Mac nodes where the user opts in |
| `isolated` | Each agent gets its own rootless/sysbox/DinD daemon (`DOCKER_HOST` points at it); agents only see their own containers and networks | Node in a container with a nested runtime available, or a Mac node using a dedicated Colima/Lima VM |
| `none` | Agents cannot run containers | Default when the node runs inside a container without nesting (`/.dockerenv`, cgroup check) |

The Docker image does **not** mount `/var/run/docker.sock` by default. Docker tasks are only scheduled to nodes whose mode satisfies the request; the UI shows the mode as a badge next to each node.

## Providers and accounts

See [providers.md](providers.md). Summary: a `provider_account` = provider + protocol (ACP or Claude headless stream-json) + isolated `HOME`. Launching an agent sets `HOME`, `XDG_CONFIG_HOME`, `CLAUDE_CONFIG_DIR`, `CODEX_HOME` (etc.) to that account's directory, so several subscriptions of the same provider coexist.

## Purrvisors

A Purrvisor is an agent of kind `purrvisor` with access to several projects (`agent_project`). On start the node injects an MCP server (stdio or loopback HTTP, per-agent token) exposing:

`list_projects`, `list_nodes`, `spawn_agent(project, task, node?, account?)`, `message_agent`, `read_agent_transcript`, `get_diff`, `ask_user(question, options?, attachments?)`, `post_to_feed(markdown, attachments?)`, `screenshot(url|app)`, `canvas_add(...)`.

Plain agents get only the project-scoped subset (`ask_user`, `post_to_feed`, `canvas_add`). All agents, Purrvisors included, also get the [background task tools](#background-tasks-non-blocking-terminals). Spawn depth and concurrency are capped by policy (`max_children`, `max_depth`) to avoid runaway trees.

## Background tasks (non-blocking terminals)

Agents tend to burn time and tokens waiting on long commands (builds, test suites, dev servers). Meowstro gives every agent a **task terminal**, similar to the VS Code task terminal, that runs in the background and **pokes the agent when it reaches a notable state**, so the agent starts something, carries on (or ends its turn), and reads the result later.

MCP tools (served by the node to every agent, scoped to its worktree):

| Tool | Purpose |
|---|---|
| `task_start(name, command, cwd?, wake_on?, detached?)` | run in a PTY, return immediately with `task_id` |
| `task_status(task_id?)` | state, exit code, runtime, last output lines; no id = list the agent's tasks |
| `task_output(task_id, since?, tail?, grep?)` | read back output incrementally (cursor-based) without re-reading everything |
| `task_send_input(task_id, text)` | answer a prompt / send Ctrl-C |
| `task_stop(task_id)` | terminate |
| `task_wait(task_id, timeout)` | optional bounded wait; discouraged by the system prompt |

**Wake-ups** (`wake_on`): process exit (default), output matching a regex (e.g. "listening on", "FAIL"), idle for N seconds, or timeout. When a trigger fires the node delivers a short notification into the agent's session as a user-turn message ("Task `tests` exited with code 1 after 4m12s. Last 40 lines: …"). If the agent is idle it resumes immediately (Claude headless: stream-json input message; ACP: `session/prompt`); if it is mid-turn the notification is queued and delivered at the next turn boundary. Output is truncated in the notification; the agent fetches more with `task_output`.

Behaviour:
- Output goes to `task_output` (chunked, size-capped ring) so it survives restarts and is viewable by the user; `task` rows carry state and exit code.
- The UI shows tasks as terminal cards on the project canvas and in the agent's chat header (running/exited badge); the user can attach, type, or kill.
- Tasks run in the agent's worktree and environment (same account home, same sandbox/docker mode). They are killed when the agent ends unless `detached`. They die with their node; a failover agent is told which tasks were lost.
- The default agent system prompt tells agents *not* to sleep/poll or block on long commands, but to `task_start` and continue or end their turn.
- Limits: max concurrent tasks per agent/node, output cap per task, inactivity timeout.

## Canvas

Per-project infinite canvas of typed items (note, diagram, file view, agent terminal, image) plus edges. Stored in `canvas_item` / `canvas_edge`. Terminals attach to an agent's PTY through the node (`/ws/pty/<agent>`). Diagrams are stored as Mermaid source (v1) rendered client-side; a freeform drawing type can follow. Agents may add items through the MCP `canvas_add` tool.

## Storage

Single SQLite file per node, WAL mode, `foreign_keys=ON`. Images and other blobs live in `attachment` (sha256-deduplicated) so a single file is a complete backup. Git repos are *not* in SQLite (they are regenerated from upstream/peers); everything else is. Schema: [`backend/internal/store/migrations/`](../backend/internal/store/migrations/0001_init.sql), notes in [data-model.md](data-model.md).

## Packaging

- **Docker**: multi-stage build → distroless/alpine image with `git`, `gh`, provider CLIs optional; volume `/data` holds the DB, repos, worktrees, account homes. `docker compose` example in `deploy/`.
- **Mac app (all-in-one)**: a single `Meowstro.app` containing the Flutter UI and, as a nested login-item helper (`Contents/Library/LoginItems/MeowstroNode.app`), the Go node with a menu-bar icon (`fyne.io/systray`). The helper is registered with `SMAppService` so the node keeps running after the UI is closed or the user logs in; the tray menu has *Open Meowstro*, node status, pair, quit. The UI talks to it over a Unix socket (local trust). The node is a separate process, not linked into Flutter via FFI, so its lifetime is independent of the window. Distribution is outside the Mac App Store (the App Sandbox would block spawning agents); the bundle is Developer-ID signed and notarized, helper included, and updated as a unit (Sparkle) with a UI↔node version handshake. Data in `~/Library/Application Support/Meowstro`.

## Frontend

Flutter, Riverpod, three resizable panes (`multi_split_view`). Canvas via a custom `InteractiveViewer`-style widget with positioned cards; terminals via `xterm`; markdown via `flutter_markdown`; diff viewer is custom. Cat avatars are generated procedurally from `avatar_seed` (see prototype `cat()` for the algorithm: fur colour, eye colour, marking type). See [ui/storyboard.md](ui/storyboard.md).

## Security notes

Agents execute code. Mitigations: worktree-scoped cwd, per-account homes, docker modes above, per-agent MCP tokens, node tokens stored hashed on the receiving side, permission requests (ACP) surfaced as feed items instead of auto-approved by default.
