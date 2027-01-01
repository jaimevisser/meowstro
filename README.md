<p align="center"><img src="docs/assets/logo.svg" width="128" alt="Meowstro logo: a ginger cat in a bow tie"></p>

# 🐾 Meowstro

An agent orchestration tool. Run coding agents (Claude, and anything that speaks ACP) across your machines, each in its own git worktree, supervised by **Purrvisors** that can spawn and manage other agents. Every project gets an infinite canvas; everything that needs *you* lands in one feed.

> Status: **working, used daily.** The Go node (store, git worktrees, Claude / Copilot / scripted providers, background tasks, MCP server, HTTP/WS API, boops, cat-to-cat messaging) and the Flutter macOS app run together and are developed by Meowstro's own cats. Node mesh sync/failover is designed but not implemented. Checks run locally before each push to `main`; GitHub Actions only runs for the `release` branch. See [docs/features.md](docs/features.md) for exactly what is done and verified.

## Highlights

- **Go backend nodes** that connect to each other and offload work to one another (Mac laptop ↔ lab box in Docker).
- **Git-native**: agents work in worktrees; projects come from GitHub (via `gh`) or from another node when there is no upstream.
- **Multiple provider accounts**: each login gets its own `HOME`, so you can run several subscriptions of the same provider side by side. Talks ACP or Claude headless JSON.
- **Purrvisors** (supervisor agents) span projects, spawn agents, and ask you questions through a feed (with screenshots).
- **Boops**: automations that poke a cat on a schedule (once, daily, weekly, interval) or on every node start. Cats can set their own timers with `create_boop`.
- **Per-project infinite canvas**: notes, diagrams, file views, live agent terminals.
- **Everything in one SQLite file** per node — portable and easy to back up.
- **Flutter frontend** (macOS first, Android and others later) with a three-pane layout and randomly generated cartoon-cat avatars.

## Install (Homebrew)

Pushing to the `release` branch (`git push origin main:release`) publishes a release numbered `YYYY.MM.N` (N counts up within the month); no other branch or pull request triggers GitHub Actions, to keep macOS runner costs low: the macOS app, standalone node binaries, the Docker image and an updated cask.

```sh
# while the repo is private the cask uses your `gh auth login` token (or HOMEBREW_GITHUB_API_TOKEN)
brew tap jaimevisser/meowstro git@github.com:jaimevisser/meowstro.git   # SSH URL while private; https works once public
brew trust jaimevisser/meowstro                       # newer Homebrew refuses untrusted third-party taps
brew install --cask meowstro
brew update && brew upgrade --cask meowstro           # update (brew update refreshes the tap) to the latest build
```

Docker node: `docker pull ghcr.io/jaimevisser/meowstro-node:latest` (or a version tag such as `2026.12.1`).

## Quick start

```sh
# Node (needs git; gh and the claude CLI for real work)
cd backend && go run ./cmd/meowstro serve          # listens on 127.0.0.1:7777, data in the OS app-data dir
go run ./cmd/meowstro token                        # local token the app uses
go run ./cmd/meowstro pair                         # pairing key other nodes use to pair with this one

# Docker node (homelab)
docker compose -f deploy/docker-compose.yml up -d

# App
cd frontend && flutter run -d macos                # reads the local token automatically
```

Try it without an LLM: add an account with provider `fake` in Settings, create an empty project, spawn an agent and send `tool task_start {"command":"echo hi"}`. The `fake` provider executes scripted directives (`say`, `tool <name> <json>`, `sleep`).

CI (GitHub Actions): `release.yml` (only on the `release` branch) computes the version and calls `macos.yml` and `docker.yml`, builds node binaries, creates the release and commits `Casks/meowstro.rb` (`ci/update-cask.sh`); `ci.yml` (Go + Flutter checks); `docker.yml` (multi-arch image to `ghcr.io/<owner>/meowstro-node`; build-only on PRs); `macos.yml` (builds the all-in-one `Meowstro.app` with the node embedded as a menu-bar helper, DMG + zip; optional Developer ID signing and notarization via secrets `MACOS_CERT_P12`, `MACOS_CERT_PASSWORD`, `APPLE_ID`, `APPLE_TEAM_ID`, `APPLE_APP_PASSWORD`).

## Where data lives

By default in `~/Library/Application Support/Meowstro` (macOS) or `~/.local/share/meowstro`: `meowstro.db`, `repos/<project>.git` (bare clones), `work/<project>/<cat>/` (agent worktrees), `scratch/<project>/<cat>/` (cats without a worktree), `accounts/` (provider account homes, with their logins and cat memory; new ones are `<provider>-<label>`). Folder names are the lowercase names you see in the app, fixed when the project or cat is created (renaming later does not move the folder). Settings → Storage moves all of it to a folder of your choice such as `~/meowstro`; the local token and the pointer to the chosen folder (`storage.json`) stay in the default folder. Browser-login credentials live in the macOS keychain keyed by the account home path, so after moving accounts you log in again in Settings → Accounts. `--data` / `MEOWSTRO_DATA` pins the location (Docker uses `/data`).

## Repo layout

```
backend/            Go node (API, orchestrator, git, providers, SQLite store)
  internal/store/migrations/   SQL schema (source of truth)
frontend/           Flutter app (macOS first; web/Android targets compile)
deploy/             docker-compose example
ci/                 packaging scripts (macOS app assembly)
scripts/            install-mac.sh (build, install and restart the local app; exits non-zero if the old node/UI survived)
                    install-linux.sh [host] (build for linux/amd64 and reinstall the remote node, default deneb: backup, swap, restart, verify, rollback; --dry-run)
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

Click through projects (canvas: drag to pan, ⌘/ctrl+scroll to zoom), Purrvisors and agents (chat + diff pane) the Hairballs feed (things that need you) and Purrs (progress updates).

## Contributing / agents

See [AGENTS.md](AGENTS.md) for conventions. Start with [docs/architecture.md](docs/architecture.md).
