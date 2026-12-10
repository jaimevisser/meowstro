# 🐾 Meowstro

An agent orchestration tool. Run coding agents (Claude, and anything that speaks ACP) across your machines, each in its own git worktree, supervised by **Purrvisors** that can spawn and manage other agents. Every project gets an infinite canvas; everything that needs *you* lands in one feed.

> Status: **design phase.** Docs, DB schema and a clickable UI prototype exist; no runnable code yet.

## Highlights

- **Go backend nodes** that connect to each other and offload work to one another (Mac laptop ↔ lab box in Docker).
- **Git-native**: agents work in worktrees; projects come from GitHub (via `gh`) or from another node when there is no upstream.
- **Multiple provider accounts**: each login gets its own `HOME`, so you can run several subscriptions of the same provider side by side. Talks ACP or Claude headless JSON.
- **Purrvisors** (supervisor agents) span projects, spawn agents, and ask you questions through a feed (with screenshots).
- **Per-project infinite canvas**: notes, diagrams, file views, live agent terminals.
- **Everything in one SQLite file** per node — portable and easy to back up.
- **Flutter frontend** (macOS first, Android and others later) with a three-pane layout and randomly generated cartoon-cat avatars.

## Repo layout

```
backend/            Go node (API, orchestrator, git, providers, SQLite store)
  internal/store/migrations/   SQL schema (source of truth)
frontend/           Flutter app (not yet created)
docs/
  architecture.md   components, node mesh, git, docker, providers
  features.md       planned features with status checkboxes
  data-model.md     SQLite design notes
  api.md            frontend<->node and node<->node protocol sketch
  mcp-tools.md      MCP tools agents and Purrvisors use to talk to Meowstro
  slash-commands.md chat composer commands for agents and Purrvisors
  roadmap.md        milestones
  ui/storyboard.md  UI storyboard (screens + flows)
  ui/prototype/     clickable HTML prototype: open index.html in a browser
```

## Try the UI prototype

```sh
open docs/ui/prototype/index.html
```

Click through projects (canvas: drag to pan, ⌘/ctrl+scroll to zoom), Purrvisors and agents (chat + diff pane) and the "Needs you" feed.

## Contributing / agents

See [AGENTS.md](AGENTS.md) for conventions. Start with [docs/architecture.md](docs/architecture.md).
