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

**Isolation**: every Copilot turn runs with `COPILOT_HOME=<account home>/.copilot` (set by `AccountEnv`, the same dir the login uses), so sessions, config and login state are per account. Before this, all Copilot accounts shared `~/.copilot` at run time. Sessions created before the change live in the shared `~/.copilot` and will not resume: the next turn passes the old id, the CLI finds no session under the account's `COPILOT_HOME` and, per `copilot --help` ("set the UUID for a new session"), creates a new session with that id. The Meowstro transcript is kept, but Copilot's side history starts empty and nothing errors. (Checked against the help text only, not by a live turn.) Copilot's agentic memory belongs to the GitHub account, so `COPILOT_HOME` does not isolate it (`copilot help config`); `GET /agents/{id}/context` therefore reports no provider memory for Copilot.

### Copilot AI credits

Copilot reports no per-turn token numbers, but it reports AI credits (what VS Code shows). Every turn runs with `--usage-output-file <temp file>`; the file's `totalNanoAiu` (nano credits, credits = `totalNanoAiu / 1e9`) and `aiCreditsStatus` are read after the process exits (plain-text output is unchanged, `--output-format json` is not needed). The file also has `totalPremiumRequestCost`, per-model `modelMetrics` (token counts) and `lastCallInputTokens`; `lastCallInputTokens` is the fallback for the context size; the session log (below) is the primary source.

**Verified (CLI 1.0.128, real runs)**: `totalNanoAiu` is **cumulative for the Copilot session**, not per process: three resumed runs with one `--session-id` reported `requests.count` 1, 2 and `totalNanoAiu` 2168640000 then 2465650000 (token counts also summed). So the turn's credits are the delta to the previous run's value, kept in `session.credits_nano`; a lower value than the baseline (session recreated) counts as a fresh session (delta = the whole value). An account switch or `/new` makes a new Meowstro session with baseline 0. A cancelled or failed turn writes no file; its credits land in the next turn's delta.

`aiCreditsStatus` other than `"complete"` (only `complete` was seen live) means the figure may be partial: the turn gets no `credits` (unknown, not 0) and the baseline is left unchanged, so the next complete figure covers that turn too. Credits are stored in `turn_usage.credits` and exposed as `credits` on the `usage` message and `credits_total` on the agent ([api.md](api.md)).

## Google Antigravity (`agy`)

Provider id `agy` (label "Google Antigravity"), protocol `agy-cli`, command `agy`. Works with a free personal Google account; Google allows agy inside other tools.

Tested against a fake `agy` script plus what the real agy 1.5.31 shows signed out and in `agy --help`/the binary. Still unverified for lack of a signed-in run in tests: a full turn (stream details), `agy models`/`agy usage` output, tool use.

**Verified on the real binary (1.5.31)**
- `agy login --status` exits 1 with "not signed in" when signed out (0 when signed in); `login --no-browser` prints a Google URL then "Paste the authorization code (or full callback URL)". `agy models` and `agy usage` fail signed out with "Please sign in…".
- `-p ... --output-format stream-json` signed out prints the OAuth URL and "Waiting for authentication (timeout 60s)" on the terminal, then ends with `{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"authentication failed or timed out",...}}` and exit 1. So the `result` payload is nested under a key named like the event (the parser accepts that and top-level fields). The adapter runs agy without a stdin, and maps that error to "sign in again".
- With HOME overridden, agy writes everything under `$HOME/.gemini/` (`config/`, `antigravity-cli/` with `cli.log`, `settings`, conversations, `antigravity-oauth-token-unified`), so HOME isolates accounts.
- Flags exist: `--mode accept-edits|auto|plan`, `--dangerously-skip-permissions`, `--effort none|low|medium|high|xhigh|max`, `--conversation/-r/--resume`, `--model`, `--settings <json|file>` (session-only), `--add-dir`, `--print-timeout`, `--input-format stream-json`, `agy mcp add|remove|list|enable|disable`, `agy usage [--json]`, `agy acp`.
- `--settings` accepts only settings.json keys: `mcpServers` is rejected ("unknown setting"), so MCP can't be passed that way.
- A test kitten on agy 1.5.31 loads the workspace MCP config: agy created `mcp/meowstro/*.json` in its state folder, so the Meowstro MCP server is attached.
- `--mode auto` does not let MCP tools run in print mode. A Meowstro MCP tool call was soft-denied: cli.log said `Print mode: soft-denying tool confirmation "McpTool" at step 7`, the cascade was cancelled and the turn ended with no result. `--dangerously-skip-permissions` is what the adapter passes now.
- A user confirmed signing in through the node's login flow works (token file in the account home, `login --status` and `models` fine with HOME = account home).

**macOS keychain.** By default agy keeps its OAuth token in the OS keyring (cli.log: "keyringAuth: loaded unified token", "authenticated via keyring"). Under an account's fake HOME there is no `~/Library/Keychains`, and macOS showed a "keychain reset" dialog. The binary has a file-backed token store (used over SSH, in containers, when the keyring is unavailable) and an env switch `AGY_CLI_FORCE_FILE_TOKEN_STORAGE`; `AccountEnv` sets it to `1` for every agy account run, login and model fetch, so the keychain is never touched and the token lives only in `<account home>/.gemini/antigravity-cli/antigravity-oauth-token-unified`. The variable name comes from the binary's strings (not from the docs); the value `1` is a guess that fits any usual boolean parse. If a dialog still appears, check `cli.log` for "keyring" lines. A token already in a keychain is not migrated: sign in again.

**Turns**: one process per turn, `agy -p <prompt> --output-format stream-json [--conversation <id>] [--model <slug>] [--effort ...] --dangerously-skip-permissions`. No system prompt flag, so the Meowstro context is prepended on the first turn. No image input (`SupportsImages` false); `ExcludeTools` is ignored. Efforts offered: none, low, medium, high, xhigh, max.

**Stream** (per the docs, partly verified above): `init`, `step_update` (`agent_response` `text_delta`s become text deltas and one text per step; `tool` steps become tool use/result), one `result`. A status other than SUCCESS (ERROR, INVALID, CANCELED, INTERRUPTED, WAITING) ends the turn as an error. No token usage is recorded.

**Sessions**: `conversation_id` is the provider session id; later turns pass `--conversation`.

**Permissions**: kittens run with `--dangerously-skip-permissions`. `--mode auto` is not used: in print mode it soft-denies MCP tool calls, so the Meowstro tools never run (see the verified list). Kittens already work inside their own worktree, the same trust the other providers' skip-permissions modes give. There is no retry with another flag.

**Turn without a result**: if agy exits without a `result` event and without any streamed text, the turn fails with "agy ended without a result", followed by the exit status and the last stderr line (or stdout) as the hint, so the cat shows failed instead of ending idle. Streamed text with exit 0 and no `result` event still counts as the answer.

**MCP**: before each turn the node writes `<worktree>/.agents/mcp_config.json` (`mcpServers.meowstro`, URL under `url`/`httpUrl`/`serverUrl`, `type: http`), adds `/.agents/` to the worktree's `info/exclude` and removes the file afterwards. A test kitten on agy 1.5.31 shows agy loads it (see the verified list), but the tools still need `--dangerously-skip-permissions` to run. Earlier, `agy mcp list` run in a workspace holding the file did not list the server, so that command alone is not a check. Fallback if loading ever breaks: `agy mcp add` into the account home (global `~/.gemini/config/mcp_config.json`), done once per agent URL; `--settings` cannot carry MCP servers.

**Login**: `agy login --no-browser` on a PTY; the first URL becomes an `open_url` action with a paste field; done when `agy login --status` exits 0.

**Models**: `agy models` is parsed (one slug per line, format unverified) and cached in the `setting` table (`agy_models`), refreshed every 30 minutes like Copilot's.

**Usage meter**: `agy usage --json` (run with the account env, cwd = temp dir, 30 s timeout, every 2 minutes with the other meters) prints one JSON line. Verified against a signed-in account:

```json
{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t100%\t2026-12-22T07:58:52Z\n","duration_seconds":0,"num_turns":0,"usage":{...},"command":{"name":"usage","data":{"description":"...","groups":[{"name":"Gemini Models","description":"Models within this group: Gemini 4 Hydrogen","buckets":[{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":1,"reset_time":"2026-12-22T07:58:52Z"}]}]}}}
```

Mapping (`ParseAgyUsage` in `internal/core/agyusage.go`): each `groups[].buckets[]` entry is one window, stored in `account_usage` with quota 100 so percent = used:
- `window` `weekly` → `week`, `monthly` → `month`, `5h` → `5h` (a 5-hour window is not seen yet); any other value is stored as is.
- `used` = `(1 - remaining_fraction) * 100`, `resets_at` = `reset_time` (RFC 3339) in unix ms.
- Several groups with the same window name: the highest used percent is kept.
- A bucket without `window`, `remaining_fraction` (or outside 0..1) or a valid `reset_time` is skipped. If no bucket is usable the meter is unavailable.
- `status` other than `SUCCESS` makes the meter unavailable with the reason in `response`; a reply that says the account is not logged in reads "agy is not signed in for this account; log in again". Failures are reported like the Copilot meter (`usage meter unavailable` in node.log and the Litter box hover).

The output format of signed-out or other error replies is not captured yet, so those reasons come from the status text only.

Later: `agy acp` (ACP over stdio) once the headless mode is proven.

### Copilot context size and tokens

Copilot writes one `session.usage_record` event per model call to its session log, `<COPILOT_HOME>/session-state/<session id>/events.jsonl` (we pass the id with `--session-id`, so the path is known). After each turn the node reads it: every `user.message` starts a run and a resumed session appends to the same file, so only the records after the last `user.message` count; records of sub-agents (top-level `agentId`) are skipped. Each record gives `inputTokens` (**total input including cache**: 24978 = 19346 + 5632 cache read), `outputTokens`, `cacheReadTokens`, `cacheWriteTokens`, `model` and `maxPromptTokens` (the model's prompt limit, e.g. 200000 for Claude Sonnet 5.5, 922000 for MAI Code 2 Flash). The node emits one token event per call (`Input` = `inputTokens` minus the cache tokens, so `Tokens.Context()` is the real context size), which gives:

- true per-turn `turn_usage` tokens (sum of the turn's calls) and the `usage` message's `input/output/cache_*`;
- `context_tokens` = the last call's input, the ring's value;
- `context_window` = `maxPromptTokens`, stored on the session ([api.md](api.md)); the frontend uses it as the ring's denominator and falls back to its 200k default when it is 0.

**Verified (CLI 1.0.128, real runs, two resumed turns)**: the log exists after `copilot -p`, has the records above and was parsed correctly (window 200000, per-call tokens). The `--output-format json` stdout and `--usage-output-file` do **not** carry per-call records or the window (the file has only totals and `lastCallInputTokens`), hence the log. Credits stay the displayed value for Copilot and still come from the usage file. Fallback: if the log is missing or has no records (other CLI version, `COPILOT_HOME` mismatch) the node uses `lastCallInputTokens` of the usage file as `context_tokens`, no window (ring uses the default), and no per-turn tokens, as before. Sub-agent calls are not counted in the tokens.
