# Providers and accounts

## Account model

`provider_account` = `{provider, protocol, command, home_path, env}`. The node creates `<data>/accounts/<id>/home` and launches every process for that account with:

```
HOME=<home_path>
XDG_CONFIG_HOME=<home_path>/.config
XDG_DATA_HOME=<home_path>/.local/share
CLAUDE_CONFIG_DIR=<home_path>/.claude      # claude
CODEX_HOME=<home_path>/.codex              # codex
```

so two Claude subscriptions (e.g. "personal" and "work") never share credentials. `gh`/git credentials for upstreams are separate (`upstream` credentials, not account homes) so an account home never needs GitHub access.

## Protocols

1. **ACP (Agent Client Protocol)** — JSON-RPC over stdio. Node acts as the ACP *client*: `initialize` → `session/new` (cwd = worktree, MCP servers = Purrvisor/agent tools) → `session/prompt`, handling `session/update` notifications (message chunks, tool calls, plans) and `session/request_permission` (surfaced to the feed). Covers Gemini CLI, Codex adapters, Zed-style agents, and others.
2. **Claude headless** — `claude -p --input-format stream-json --output-format stream-json --verbose` (with `--resume <session>` for continuation, `--mcp-config` for injected tools, `--permission-prompt-tool` for approvals). A small adapter normalizes events into the same internal event type as ACP.

Both adapters implement one Go interface:

```go
type Adapter interface {
    Start(ctx context.Context, spec SessionSpec) (Session, error)
}
type Session interface {
    Send(ctx context.Context, prompt Prompt) error
    Events() <-chan Event       // text, thinking, tool_call, tool_result, permission_request, done
    Cancel() error
    ProviderSessionID() string
}
```

## Login

`meowstro login <provider> --label personal` (or the UI "Add account") creates the home dir and runs the provider's login command inside a PTY under that home (e.g. `claude /login`, `codex login`); the UI shows the PTY so you can open the OAuth URL. Status flips to `ready` after a probe command succeeds. Accounts live on the node where they were logged in; a node can only run agents for accounts it holds (capability `accounts`).

## Usage / limits (later)

Track per-account usage and rate-limit hits; scheduler prefers accounts with headroom; the feed gets a "limit reached, switch account?" item.
