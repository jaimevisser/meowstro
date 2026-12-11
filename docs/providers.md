# Providers and accounts

## Account model

`provider_account` = `{provider, protocol, command, env}`, plus one `account_node` row per node (`home_path`, `status`). See [Credential sync](#credential-sync). The node creates `<data>/accounts/<id>/home` and launches every process for that account with:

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

The UI "Add account" is a wizard ([api.md](api.md#login-wizard)): the user only picks a provider. The node chooses the protocol and runs the CLI login in a hidden PTY under the account home, parses the URL/one-time code from the output, and the client opens the browser.

- **Claude**: `claude auth login` (completion detected by polling `claude auth status`); optional second method `claude setup-token` yields a one-year portable token stored sealed as `CLAUDE_CODE_OAUTH_TOKEN`.
- **Copilot**: GitHub device flow via `gh auth login --web` with a throwaway `GH_CONFIG_DIR`; the resulting `gh auth token` is sealed as `COPILOT_GITHUB_TOKEN` (portable, no keychain). Fallback: `copilot login --device-code` with `COPILOT_HOME`.

Older text: the login command inside a PTY (e.g. `claude /login`) is still available via `POST /accounts/{id}/login`. Status flips to `ready` after a probe command succeeds. Accounts live on the node where they were logged in; a node can only run agents for accounts it holds (capability `accounts`).

## Credential sync

Question: log in once and sync to every node, or log in per node? **It depends on the credential type; the model supports both.**

An account is *logical* (`provider_account`: "claude · personal"). Per node it has an `account_node` row (home dir, login status). Credentials come in two kinds, declared by the adapter:

| Kind | Examples | Strategy |
|---|---|---|
| **Portable token** | Claude long-lived token from `claude setup-token` (`CLAUDE_CODE_OAUTH_TOKEN`), API keys, GitHub tokens/PAT with Copilot access (`GH_TOKEN`/`GITHUB_TOKEN`), non-expiring GitHub OAuth tokens | **Log in once.** The secret is stored encrypted (`account_secret`), wrapped to each node's public key, synced to nodes that are allowed to use the account, and injected as env vars. No browser login on headless nodes. |
| **Rotating OAuth session** | Interactive `claude /login` credentials (refresh tokens that rotate, macOS Keychain storage), other device-flow logins | **Log in per node**, as separate `account_node` logins of the same logical account. Copying these between machines risks the rotating refresh token invalidating one side. |

Default recommendation: use portable tokens wherever the provider offers them (Claude: `setup-token`; Copilot: token via `gh`/PAT), so the lab node never needs a browser. Fall back to per-node login otherwise. An account can mix: portable token on the lab node, interactive login on the Mac.

Rules:
- Secrets never go into the feed, logs, MCP responses or transcripts; they are decrypted only when launching the provider process.
- Each node decides which accounts it accepts (`allow_accounts`); the Docker lab node can refuse work accounts.
- The mac node keeps provider homes in its own Application Support dir; macOS Keychain-backed logins only work for the user session that created them.

> ⚠️ To verify in a spike before M2 (provider behaviour changes): exact env vars and scopes for `claude setup-token`, whether Copilot CLI supports ACP and env-token auth, and whether Claude login with `CLAUDE_CONFIG_DIR` stores credentials in a file or the Keychain on macOS.

## Usage / limits (later)

Track per-account usage and rate-limit hits; scheduler prefers accounts with headroom; the feed gets a "limit reached, switch account?" item.


## Claude usage meter

For Claude accounts the node reads the real subscription usage (percent of the 5-hour session and weekly allowance) from `https://api.anthropic.com/api/oauth/usage` using the account's own OAuth login (sealed token, `.credentials.json` in the account's config dir, or the macOS keychain entry Claude Code keys by that path). It polls every 2 minutes and after each turn. If no token can be read the widget falls back to per-turn dollar cost; `MEOWSTRO_QUOTA_5H` / `MEOWSTRO_QUOTA_WEEK` still turn that into a percentage.

For Copilot accounts the node reads premium-request usage from `https://api.github.com/copilot_internal/user` (the endpoint the Copilot clients use) with the account's sealed GitHub token, the same polling as above, and shows it as the `month` window. The usage widget draws a tick on each bar marking how far through the period you are (5h, week, or billing month), so a bar past its tick means you are burning faster than the period.

## Copilot models

The model list is account specific and changes often, so the node does not hard-code it: it starts `copilot --acp`, sends `initialize` + `session/new` and reads `models.availableModels` (id, name, usage multiplier), refreshing every 30 minutes and caching the result in the `setting` table. The picked model is passed as `--model`, the effort as `--reasoning-effort`. Copilot turns get the Meowstro MCP server through `--additional-mcp-config` (so Toybox settings apply to them too); built-in tools are switched off with `--excluded-tools`.

## Copilot sessions

Each agent conversation is one Copilot session: the first turn generates a UUID, sends the system context once and starts the CLI with `--session-id <uuid>` (stored as the agent's provider session id once the turn succeeds); every later turn passes the same `--session-id`, which makes the CLI resume that session, so only the new message is sent and the history stays on Copilot's side (long contexts are the expensive part). Verified against Copilot CLI 1.0.124: a fact given in turn one is recalled in turn two, while a call without the id knows nothing.
