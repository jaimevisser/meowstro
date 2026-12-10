# Meowstro node (Go)

```
cmd/meowstro        entrypoint: serve | token   (tray.go with -tags tray adds the macOS menu-bar icon)
internal/store      SQLite (modernc, CGO-free), embedded migrations, queries
internal/gitx       git CLI wrapper: bare replicas, worktrees, diff, merge
internal/provider   Claude headless adapter (one process per turn), scripted fake provider
internal/core       runtime: agents + turn queue, background tasks (PTY), feed, projects, slash commands, usage, scheduler
internal/mcp        per-agent MCP server (tools in tools.go; catalog in docs/mcp-tools.md)
internal/api        HTTP/JSON + WebSocket API (docs/api.md), e2e tests
internal/auth       local token + OIDC
internal/events     persisted event bus
```

```sh
go test -race ./...
go run ./cmd/meowstro serve --data ./data --listen 127.0.0.1:7777
```

Flags (all also `MEOWSTRO_*` env): `--data`, `--listen`, `--name`, `--docker none|host|isolated`, `--mcp-url`, `--oidc-issuer`, `--oidc-client-id`, `--oidc-group`, `--no-local-token`.
