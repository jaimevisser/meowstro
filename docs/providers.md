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

A missing CLI can be installed from the wizard on macOS with Homebrew (`POST /providers/{id}/install`, fixed commands: grok `brew install --cask grok-build`, claude `brew install --cask claude-code`, copilot `brew install copilot-cli gh`; agy none, hint only). Other systems show the hint.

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

**Per-node readiness** ("login once" slice 1). Each node gives every account that runs a CLI its own `account_node` row and keeps its status honest: `cli_missing` when the account's CLI is not found on that node (`LookCLI`; the chip's tooltip carries the install hint above), else `token_pending` for a token account whose sealed token has not arrived yet, else the login state (`ready`, `logged_out`, `error`). A synced token therefore no longer makes an account `ready` on a node without its CLI. The check runs at start, on `GET /accounts` / `GET /providers`, when an account or its token arrives by sync, so an install counts on the next check without a restart. The rows sync (owned), and the account cards show one chip per node ([api.md](api.md) "Account readiness", [storyboard](ui/storyboard.md)).

> The old spike questions (setup-token env var and scope, Copilot env-token auth, where a Claude login with `CLAUDE_CONFIG_DIR` is stored) are answered in [Credential portability](#credential-portability).

## Credential portability

Research for backlog item "log in once, use everywhere" (2027-01-01). Goal: log in on any node and every other node (MBP, deneb, later Altair) is ready on its own. Where a credential cannot be shared safely, the fallback is a per-node login started from the UI.

**Modes:** (a) sync the token sealed (stage 4b envelopes, [sync.md](sync.md)); (b) log in on each node, driven remotely from the UI; (c) one node holds the credential and hands out short-lived tokens or proxies the calls.

**Confidence:** *verified* = seen here, in Meowstro code or in real credential files (we looked only at paths, key names, modes and expiry times, on the MBP and read-only on deneb); *documented* = the vendor's docs say so; *inferred* = our reasoning, or reports in public issue trackers, not settled by a test.

| Credential | Where it lives | Lifetime | Refresh / rotation | Safe on two machines at once? | Mode | Sources, confidence |
|---|---|---|---|---|---|---|
| **Claude browser login** (`claude auth login`) | macOS: login keychain item `Claude Code-credentials-<first 8 hex of sha256(CLAUDE_CONFIG_DIR)>`, one per account (verified: several such items here; `claudeusage.go` uses the same key). It falls back to `<CLAUDE_CONFIG_DIR>/.credentials.json` (0600) when the keychain refuses the write, e.g. over SSH. Linux: `<CLAUDE_CONFIG_DIR>/.credentials.json`, key `claudeAiOauth` (documented). | Short-lived access token plus a refresh token. The sign-in has a fixed end date that use does not extend (`claude auth status --text` prints "Sign-in ends"). | Refreshes on its own. The refresh token is reported as single-use: each refresh issues a new one and voids the old one (inferred from many race reports). | **No.** Two holders of one refresh chain race, and the loser is logged out. This already goes wrong between processes on one machine (inferred). | **(b)** | [Claude Code auth docs](https://code.claude.com/docs/en/authentication) (documented); refresh races [#54443](https://github.com/anthropics/claude-code/issues/54443), [#56339](https://claudeissues.com/issue/56339-multiple-cli-sessions-race-on-claude-credentials-json-token-refresh), [#80085](https://claudeissues.com/issue/80085-repeated-mid-session-logouts-on-macos-with-concurrent-instances-sharing-one-keyc) (inferred) |
| **Claude long-lived token** (`claude setup-token` → `CLAUDE_CODE_OAUTH_TOKEN`) | The CLI prints it and saves nothing. Meowstro seals it as `account_secret` and syncs it (kind `account_secret`). A node that receives it gets an account home and runs the readiness check: `ready` only where the CLI is installed, else `cli_missing` (`ensureAccountHome` → `refreshAccountReadiness`, [Per-node readiness](#credential-sync)) (verified, code). | 1 year (documented). | None: a plain bearer token with no refresh token, so nothing rotates (documented: long-lived, meant for CI; inferred: no refresh). Scope is `user:inference` only (inferred: seen in the auth URL by third parties). It cannot do Remote Control or claude.ai connectors (documented). The usage endpoint answers 403 "missing user:profile", so **the Claude usage meter does not work with it** (inferred from reports). | **Yes.** It is meant for CI runners and works on machines other than the one that issued it (documented + third-party test). | **(a)**, built | [auth docs: long-lived token](https://code.claude.com/docs/en/authentication#generate-a-long-lived-token) (documented); [Classmethod test](https://dev.classmethod.jp/articles/claude-setup-token-scope-restriction/), [scope 403 reports](https://claudeissues.com/issue/22450-claude-usage-fails-with-scope-error-token-from-setup-token-lacks-user-profile-sc) (inferred) |
| **Copilot via GitHub device flow** (Meowstro default: `gh auth login --web --insecure-storage` in a throwaway `GH_CONFIG_DIR`, then `gh auth token`) | `gho_` OAuth token sealed as `COPILOT_GITHUB_TOKEN` and synced. Both Copilot accounts on the MBP are `credential_kind=token` (verified, code + DB). The CLI reads the env var first: `COPILOT_GITHUB_TOKEN` > `GH_TOKEN` > `GITHUB_TOKEN` (documented). | Does not expire. GitHub revokes it after a year unused, when it is pushed to a public repo, or when an 11th token is issued for the same user/app/scope (the oldest unused one goes) (documented). | None. gh mints a rotating refresh-token pair only with the opt-in `gh auth login --expiring`, which Meowstro must **not** pass (documented). | **Yes** (inferred: long-lived bearer; GitHub documents no revocation for use from several IPs). One synced token is also better than a login per node, which uses up the 10-token cap. | **(a)**, built | [Copilot CLI auth](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli), [token expiration](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/token-expiration-and-revocation), [gh `--expiring`](https://github.blog/changelog/2026-10-21-github-cli-opt-in-to-expiring-auto-refreshing-oauth-tokens) (documented) |
| **Copilot CLI's own login** (`copilot login`, wizard fallback) | OS keychain service `copilot-cli`; where there is no keychain, plaintext `$COPILOT_HOME/config.json` after a prompt (documented). Not in use here: no `copilot-cli` keychain item, and the account `config.json` holds only `firstLaunchAt` (verified). | Same token type as above (`gho_`) (documented). | As above. | Yes for the token itself. On macOS, though, Meowstro runs Copilot with the real `HOME` and the keychain item is not keyed by `COPILOT_HOME`, so two accounts could overwrite each other (inferred). | avoid; use the gh route (a) | same Copilot doc (documented) |
| **Google Antigravity** (`agy`) | `<home>/.gemini/antigravity-cli/antigravity-oauth-token-unified` (0600), keys `token.{access_token,token_type,refresh_token,expiry}`, `auth_method` (`consumer`), `id_token_email`. The file store is forced with `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` (verified, 3 accounts). | Access token about 1 h: `expiry` is 1 h after the file's mtime (verified). Google refresh token: until revoked, 6 months unused, or when the account passes 100 live refresh tokens for the client (the oldest goes) (documented, Google). | agy rewrites the file on refresh (verified: mtime follows expiry; an unused account's file is still at its Dec 15 expiry). Google is not documented to rotate refresh tokens, and installed-app refreshes normally return the same one (inferred). | **Probably** (inferred: each node would refresh its own access token from the same refresh token). Untested; test plan below. | **(b)** now; (a) if the test passes | [Google OAuth2: refresh token expiration](https://developers.google.com/identity/protocols/oauth2#expiration) (documented); file layout (verified) |
| **Grok Build** (`grok`) | `$GROK_HOME/auth.json` (0600), key `cursor::session` with `key`, `auth_mode` (`oidc`), `oidc_issuer` (`https://cursor.com`), `refresh_token`, `expires_at`, `create_time` (verified). MCP OAuth tokens go to `mcp_credentials.json` (documented). | This session: created 2026-12-31, `expires_at` 2027-03-01, about 60 days (verified). The docs say access tokens refresh in the background and a credential without a server-provided expiry lasts 30 days (documented). | Auto refresh through the stored refresh token. Whether the refresh token rotates is **unknown** (inferred: OIDC providers often rotate). | **Unknown**, so treated as unsafe. | **(b)**; (a) with `XAI_API_KEY` (static, but `grok usage` then reports `apiKey`, so there is no meter); (c) possible through `auth_provider_command` | Grok user guide `02-authentication.md`, shipped with the CLI in `$GROK_HOME/docs/user-guide/` (documented); file layout (verified) |
| **Git credentials** (project `gh`/https) | A PAT pasted in Settings > Repo credentials, in `git_credential_secret`, sealed and synced (kind `git_credential_secret`). It is injected only through an in-memory credential helper and env (verified, `gitcreds.go`). The fallback is each node's ambient `gh` login (keyring, or `hosts.yml`). deneb has gh 2.46 and no ambient login (verified). | Fine-grained PAT: until the date the user set. Any PAT: revoked after a year unused (documented). | None. | **Yes** (inferred). | **(a)**, built; ambient `gh` is per node (b) and only a fallback | [token expiration](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/token-expiration-and-revocation) (documented); code (verified) |
| **MCP server secrets** | `mcp_server.env` / `headers` in the registry. The columns stay out of the oplog and travel as `mcp_server` envelopes (verified, `secretsync.go`). Not covered: OAuth logins a CLI makes to a remote MCP server (Claude: in its credential store; Grok: `mcp_credentials.json`). | Static, managed by the user. | None. The CLI-held MCP OAuth tokens refresh, and some identity providers use single-use refresh tokens (inferred, [#91641](https://claudeissues.com/issue/91641-remote-mcp-oauth-shared-user-scope-refresh-token-breaks-against-idps-with-single)). | Static values: yes. CLI-held MCP OAuth: no. | **(a)**, built; CLI-held MCP OAuth (b) | code (verified) |
| **Vault secrets** | `vault_secret_value`, sealed with `node.key`, and kind `vault_secret` envelopes to each paired node. The row with the higher version wins (verified, [sync.md](sync.md#vault-secrets-credential-vault)). | Static. | None; rotation means replacing the value, and the later write wins everywhere. | **Yes.** | **(a)**, built | code + sync.md (verified) |

### Recommendation: login once

**Decided by the user (2027-01-02): Hybrid.** Each Claude subscription gets one browser login, on a single *meter node*, whose usage numbers sync to the other nodes. Every other node uses a synced `setup-token`. The points below follow from that.

1. **Log in once = pick the portable credential when signing in.** Claude: make `setup-token` the wizard's default method, with the browser login as the "this node only" option. Copilot: keep the gh device flow (already the default). Git, MCP and vault secrets already sync. Each of these syncs sealed, and every paired node that has the CLI is ready without a browser (this already works end to end in code: `ensureAccountHome` and the readiness check).
2. **The Claude usage meter cannot use a setup-token** (403 on the usage endpoint). Keep one full browser login on one node just for the meter, and let that node's `account_usage` windows reach the other nodes. Usage is per account, not per node, so one reader is enough. Without a full login anywhere, the meter falls back to per-turn cost as it does today.
3. **Non-portable logins (Claude browser login, agy, grok) stay per node (b), started from the UI.** Each wizard flow already works with no browser on the node: Claude and agy show a URL and take a pasted code, Copilot and gh use a device code, and grok polls. So "Sign in on deneb" runs the same wizard on deneb's PTY, and the user's browser on the Mac opens the link (verified from the wizard code; only grok's approval step has never been finished). Login routes are `node` class (`?node=<id>`); today they are refused for another node until forwarding lands ([mesh-one-workspace.md](design/mesh-one-workspace.md)). Until then the UI can call the peer directly: `GET /nodes/{id}/credential` returns the peer URL and pairing key, which the peer accepts on `/logins` and `/ws/pty` ([api.md](api.md)).
4. **Do not copy rotating OAuth files between nodes** (Claude `.credentials.json`, grok `auth.json`). Also do not refresh them from Meowstro: the usage meter only reads the access token and never refreshes it, which is right; a second refresher would race the CLI. agy may move to (a) if the test below passes.
5. **(c) single holder / proxy: not now.** Only grok documents a hook for it (`auth_provider_command`, which re-runs a command to mint tokens). Claude's `apiKeyHelper` serves API keys, not subscription OAuth. A holder also makes every node depend on the holder being online. Revisit for grok if its refresh token turns out to rotate.

### Build slices for "Login once"

1. **Per-node readiness: built** (Readyhome, 3ae4386; see "Per-node readiness" under [Credential sync](#credential-sync) and [api.md](api.md) "Account readiness"). Each node writes its own `account_node` row per CLI account with `readiness` `ready` / `needs_sign_in` / `token_pending` / `cli_missing` and a `hint` (install hint or reason); the account cards show one chip per node. A synced token no longer makes an account `ready` on a node without its CLI (`core/readiness.go`).
2. **"Sign in on <node>": built** (Signon). A `needs_sign_in` chip is a button that opens the existing wizard on that node: the app fetches `GET /nodes/{id}/credential` from the local node and talks to the peer directly (`/providers`, `/logins*`, `/ws/pty`). Not built: "Install CLI" on a `cli_missing` chip (the wizard's install step already covers it once the wizard is open on that node).
3. **Claude wizard default = setup-token, with a meter node: built** (Signon). The Claude catalog lists `token` first and as default; "Meter node: <node>" (on by default) runs a browser login on the same node right after the token. A Claude browser login that finishes on a node makes it the account's meter node (`provider_account.settings.meter_node_id`, synced). The meter node runs on its browser login (so the CLI keeps it fresh; the refresh token never leaves the node) and the other nodes run on the synced token and copy the meter's `account_usage` windows over `GET /mesh/usage/{account_id}` (a pull by each node's usage poller, so `account_usage` stays per node and no oplog change was needed). A ready chip of a Claude token account offers "Use <node> as the usage meter". Copilot (gh device-flow token, synced sealed) is unchanged; agy and grok stay per-node logins (b). Caveat: if no turn runs on the meter node for longer than the access token lives, the meter reads an expired token until the next turn there (Meowstro never refreshes it itself, point 4).

### Open questions and test plans (not run: they could log out or rotate real credentials)

- **agy on two machines:** needs a throwaway Google account. Log in on node A and copy the token file to node B. Run a turn on each, wait past the 1 h access expiry, run again on both, and repeat for about 3 h. Pass: both keep working, and the refresh token is unchanged on both. Compare `sha256` in the shell and print only "same" or "different", never the value.
- **grok on two machines:** the same test with a throwaway Grok account (`auth.json`), plus one refresh forced on A before B refreshes.
- **Claude setup-token:** does issuing a new one revoke the older ones? Can it be revoked one by one (claude.ai settings)? Check in the account UI; no test needed.
- **deneb is not fully paired:** the MBP lists Deneb as a paired node, but deneb's own `node` table holds only itself and no `provider_account` rows (verified, read-only). So nothing has synced there yet, and sealed tokens cannot reach it until pairing is finished from deneb's side.

## Usage limits

A turn that fails because the account hit a usage limit or ran out of credits is classified as failure reason `account_limit` (`provider.DetectLimit`, `internal/provider/limit.go`), not a generic failure. The adapter's error text (the CLI's error result, or its stderr when it exits without one) is matched per provider:

| Provider | Detected | Reset time |
|---|---|---|
| Claude | verified against the CLI's real output: "You've hit your 5-hour limit · resets 8:40pm (Europe/Amsterdam)", weekly and spend limits ("… spend limit · … · your 5-hour limit resets 7pm (…)"), the older "Claude AI usage limit reached\|<unix s>", "Credit balance is too low", "out of extra usage" | parsed: a time of day (with the IANA zone in brackets, else node local; past today = tomorrow), "Jan 5, 9am", or the unix seconds of the old form |
| Copilot | documented wording, not yet seen in a real turn: "premium request" with "allowance"/"limit", "monthly limit", "quota … exhausted/exceeded" | not given |
| Agy | `RESOURCE_EXHAUSTED`, "exhausted your capacity", "quota … exhausted/exceeded" (not yet seen in a real turn) | not given |
| Grok | "spending limit", "no remaining credits", "credits … exhausted", "out of credits" (not yet seen in a real turn) | not given |

All providers also match the common phrases "usage limit reached/exceeded", "hit your … limit", "quota exceeded", "out of credits", "insufficient credits". A short-term *rate limit* (HTTP 429 "rate limit, retry") is not an account limit. When the provider gives no reset, the account's meter is used (the next reset of a window at 90% or more), else 30 minutes.

**Automatic switch** (`core/autoswitch.go`, node setting `auto_switch` in `settings/balance`, default on). After a turn stops on `account_limit` (in the turn loop, between turns: the provider process is gone, the loop still counts as busy):
1. The account is recorded as limited until its reset (node-local setting `accounts.limited.<account id>`, unix ms). The record is deleted the first time it is read after its reset has passed.
2. The target is chosen with the spawn ranking (`PickSwitchAccount` over `PickSpawnAccount`, not a second ranking): the ready accounts other than this one and other than any still limited, first those of the same provider, then accounts of another provider that serve the cat's model (model equivalence, as a suggested move; a cat on the provider default stays on its provider). A pick that is exhausted (`exhausted_pct`) counts as no room; accounts without a meter are usable.
3. The cat moves through `SwitchAccountKeep` (the `switch_account` path: new session with a recap, model mapped or reset, worktree untouched), and the stopped turn runs again at the head of its queue, prefixed with a notification that it moved. The transcript, a purr ("<cat>: switched from X to Y") and the Purrvisor (`NotifyParent`, kind `done`) get "Switched from X to Y: X hit its usage limit, resets HH:MM."
4. At most one automatic switch per turn: a re-run that hits a limit again does not switch. With no account that has room (or after that one switch) the cat is `waiting` with status text `Account limit: X resets HH:MM; no other account has room` (or `already switched once for this turn`), a purr and a Purrvisor poke say so, and the turn is held until the limit's reset (node clock), then runs again on the cat's account. It never moves back onto an account that is still limited, so it does not flap. `Cancel` drops a held turn; a node restart loses it (the cat goes `idle`, "Interrupted by a restart.").

With `auto_switch` off the cat goes `failed` with status text `Account limit: X hit its usage limit, resets HH:MM`. A `/compact` turn that hits a limit fails as before.


## Claude usage meter

For Claude accounts the node reads the real subscription usage (percent of the 5-hour session and weekly allowance) from `https://api.anthropic.com/api/oauth/usage` using the account's own OAuth login (sealed token, `.credentials.json` in the account's config dir, or the macOS keychain entry Claude Code keys by that path). A browser login of the account is tried before its saved setup-token (which lacks the scope). It polls every 2 minutes and after each turn. On a node that is not the account's meter node the reading is copied from the meter node instead (`GET /mesh/usage/{account_id}`, [Recommendation](#recommendation-login-once) and [api.md](api.md) "Meter node (Claude)"). If no token can be read the widget falls back to per-turn dollar cost; `MEOWSTRO_QUOTA_5H` / `MEOWSTRO_QUOTA_WEEK` still turn that into a percentage.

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

## Grok Build (`grok`)

Provider id `grok` (label "Grok Build"), protocol `grok-cli`, command `grok`. xAI's Grok Build CLI. Modelled on agy: one headless process per turn, no ACP client (`grok agent stdio` exists and is out of scope).

**Nothing here was run signed in.** There is no signed-in Grok account on this machine, so every claim below is one of: *verified signed out* (run against the real binary), *from the CLI's own docs* (read, not run), or *unverified*. A first signed-in test is still needed before the provider is called proven.

On macOS the Add account wizard installs Grok Build with Homebrew: `brew install --cask grok-build` (the cask; `brew install grok` is an unrelated regex tool). xAI's curl script below is the other route and is never run by Meowstro. Homebrew links `grok` into `/opt/homebrew/bin`, which `LookCLI` searches. Meowstro running the cask install itself is unverified.

Installed for the investigation with the vendor script (`curl -fsSL https://x.ai/cli/unified/install.sh | bash`, read first) under a throwaway `HOME` and `GROK_HOME`: grok 2.0.31 (public 1.0.122), macOS arm64. The install also unpacks the CLI's user guide into `$GROK_HOME/docs/user-guide/`; the stream and usage shapes below come from it.

**Verified signed out (real binary)**
- `grok -p hi --output-format stream-json` with no account exits 1 with nothing on stdout and on stderr `Error: Not signed in. To authenticate without a browser, run: grok login --device-code` plus the `XAI_API_KEY` hint. That is the failure path the adapter maps to "authentication required: sign in again". A failed run writes no `result` line (also in the docs), so the adapter fails the turn from the exit status and stderr.
- Login status: `grok whoami --format json` exits 0 either way and prints `{"status":"unauthenticated","isAuthenticated":false,"hasAccessToken":false,"hasRefreshToken":false,"message":"Not logged in"}`; the wizard waits for `isAuthenticated: true`. (`grok inspect --json` and `grok usage` exit 1 "Not signed in"; `grok about` says "User Email  Not logged in".)
- `grok models` signed out prints "You are not authenticated." and a lone `* default (default)`. `grok usage --json` signed out exits 1 with "Not signed in" on stderr.
- Flags in `grok --help`: `-p/--single`, `--output-format plain|json|streaming-json|streaming-messages-json|stream-json`, `-m/--model`, `-r/--resume [ID]`, `-c`, `-s/--session-id`, `--always-approve`, `--permission-mode`, `--allow/--deny`, `--disallowed-tools`, `--add-dir`, `--rules` (append to the system prompt), `--reasoning-effort/--effort`, `--no-memory`, `--max-turns`, `--include-partial-messages`. There is no `--yolo` and no `--no-auto-update` in this build.
- Login on a PTY: `grok login --device-auth` first draws a menu "Choose a sign-in method: Sign in with Grok Build / Sign in with Grok" (arrow keys, Enter). After either choice it prints `Open this URL in a browser to sign in:` and a `https://cursor.com/api/auth/login?...` link (the sign-in goes through Cursor: per the user, Grok Build is the former Cursor CLI, renamed after xAI bought Cursor; unverified by us), then "Waiting for the sign-in to finish...". There is no code to paste: the CLI polls. The browser approval itself was not done.
- MCP: `grok mcp add --scope project --transport http meowstro <url> -H "Authorization: Bearer x"` writes `<cwd>/.grok/config.toml` as `[mcp_servers.meowstro]` with `url`, `enabled = true` and a `[mcp_servers.meowstro.headers]` table. A project-scoped server is **not started in an untrusted folder** (`grok mcp doctor`: "folder untrusted"); with the global `--trust` flag it starts (the doctor then fails only the handshake, because the test URL was a dead port). `--trust` records the folder in `$GROK_HOME/trusted_folders.toml`. Other config sources grok reads: `~/.claude.json`, `~/.cursor/mcp.json`, `.mcp.json`; the fake account HOME keeps the user's own ones out.
- Credentials live in `$GROK_HOME/auth.json` (docs), not in the keychain, so overriding `HOME` and `GROK_HOME` isolates accounts without agy's keyring switch.

**From the CLI's docs, not run** (`14-headless-mode.md`, `17-sessions.md`)
- `--output-format streaming-messages-json` is the Claude Messages `stream-json` shape: `system/init` (with `session_id`, `model`, `mcp_servers`), `assistant` messages with `text`/`thinking`/`tool_use` blocks, `user` messages with `tool_result` blocks, a final `result` (`subtype`, `is_error`, `result`, `errors[]`, `total_cost_usd`, `usage`, `session_id`); a failed or cancelled run ends with an `error_*` result or no result at all (exit not 0). The adapter reuses the Claude line parser for it and fills an empty error text from `errors[]`. Plain `stream-json` is a different, Cursor-like shape without MCP info and without a result on failure, so it is not used.
- `-s <uuid>` creates a new session with that UUID (an error if it exists); `-r <id>` resumes. The adapter picks the UUID itself, so the provider session id is known before any output and survives a run that never writes a `result`.
- `grok usage --json` prints `{"status":"ok","plan":"Pro","period":"weekly","usedPercent":42.5,"resetsAt":"...Z","payAsYouGo":{...},"partialFailure":null}`; other `status` values (`managedByTeam`, `apiKey`, `modelEndpoint`, `selfMetered`, `noBillingData`) carry no numbers. It needs Grok's background service (the daemon route).
- `XAI_API_KEY` is a fallback when no session token exists.

**Turns**: `grok -p <prompt> --output-format streaming-messages-json --trust --always-approve --no-memory [-r <id> | -s <new uuid>] [--rules <context>] [-m <model>] [--reasoning-effort low|medium|high] [--add-dir <dir>] [--disallowed-tools a,b]`. The Meowstro context goes in `--rules` on every turn (delivery "every turn"). `--always-approve` is the same trust the other providers' skip-permissions modes give (a headless run cannot ask, and refuses calls that need approval otherwise); `--no-memory` keeps grok's own cross-session memory out of kittens. Whole messages only (no `--include-partial-messages`), so chat text arrives per assistant message, not per token. Token usage and `total_cost_usd` are recorded from the stream. No image input (`SupportsImages` false: not verified). `ExcludeTools` maps to `--disallowed-tools`, but no Meowstro toy has Grok tool names yet (`NativeToys` lists Claude and Copilot names only), so the native toys cannot be switched off for Grok kittens; user MCP servers from the registry are not attached either (only `meowstro`).

**MCP**: before each turn the node appends `[mcp_servers.meowstro]` (`url`, `enabled = true`) to `<worktree>/.grok/config.toml`, runs with `--trust`, and afterwards restores the file (a repo may track one) or removes it and the empty `.grok` dir. When the node created the file it adds `/.grok/config.toml` to the worktree's `info/exclude`. The attachment has not been seen working end to end: the per-agent URL needs no header, and the tools list is in `init.mcp_servers` only as `pending`. Running with `--trust` writes the worktree path into the account's `trusted_folders.toml`.

**Login**: the probes that produced the menu and URL opened a browser on the dev machine once; they were repeated without a browser only as far as the printed link, and none finished a sign-in. The wizard accepts any https link containing `/login` or `auth`, so cursor.com links work. Wizard methods `build` (menu entry 1, default) and `grok` (entry 2, Down+Enter). The node runs `grok login --device-auth` on a PTY, answers the menu, turns the first auth link into an `open_url` action without a paste field, and finishes when `grok whoami --format json` says `isAuthenticated` (polled every 2 s). It is not known which of the two menu entries a given account needs (both go through cursor.com). The API-key path is not in the wizard: an account can take a sealed `XAI_API_KEY` secret like any env secret, but `grok usage` then reports `apiKey` (no meter) and nothing was tried.

**Models**: `grok models` is parsed (one id per line, optional bullet; `default` skipped) and cached in `setting` (`grok_models`), refreshed every 30 minutes. The signed-in format is unverified. Efforts offered: low, medium, high (the CLI help names no values).

**Usage meter / Litter box**: `grok usage --json` every 2 minutes with the other meters (and once right after a login completes, which also refreshes the model list) (account env, 30 s timeout). `status: ok` stores one window, `week` or `month` by `period`, used = `usedPercent`, resets = `resetsAt`. Any other status, a signed-out CLI, a missing binary or unparseable output makes the meter unavailable with that reason (Litter box: "meter unavailable · hover for why"); no figures are made up. Whether the figure is on the same scale as the TUI `/usage` is unknown.

**Context tab**: shows `AGENTS.md` from the git root down to the worktree; grok's own rule folders (`$GROK_HOME/rules`, `.grok/rules`, `.cursor/rules`) and memory are not listed ("not available for Grok accounts").

**Account env**: `HOME` = account home, `GROK_HOME` = `<home>/.grok`; the node's own `GROK_HOME` and `XAI_API_KEY` are dropped.

**Unverified until a signed-in run**: a full turn (stream details, tool use, `result` fields), resume with `-r`, the Meowstro MCP tools actually running, the signed-in `grok models` and `grok usage --json` output, the login approval step finishing, whether the headless run starts a background service that outlives the turn (the adapter kills the CLI 15 s after its `result` if it does not exit), and images.

### Copilot context size and tokens

Copilot writes one `session.usage_record` event per model call to its session log, `<COPILOT_HOME>/session-state/<session id>/events.jsonl` (we pass the id with `--session-id`, so the path is known). After each turn the node reads it: every `user.message` starts a run and a resumed session appends to the same file, so only the records after the last `user.message` count; records of sub-agents (top-level `agentId`) are skipped. Each record gives `inputTokens` (**total input including cache**: 24978 = 19346 + 5632 cache read), `outputTokens`, `cacheReadTokens`, `cacheWriteTokens`, `model` and `maxPromptTokens` (the model's prompt limit, e.g. 200000 for Claude Sonnet 5.5, 922000 for MAI Code 2 Flash). The node emits one token event per call (`Input` = `inputTokens` minus the cache tokens, so `Tokens.Context()` is the real context size), which gives:

- true per-turn `turn_usage` tokens (sum of the turn's calls) and the `usage` message's `input/output/cache_*`;
- `context_tokens` = the last call's input, the ring's value;
- `context_window` = `maxPromptTokens`, stored on the session ([api.md](api.md)); the frontend uses it as the ring's denominator and falls back to its 200k default when it is 0.

**Verified (CLI 1.0.128, real runs, two resumed turns)**: the log exists after `copilot -p`, has the records above and was parsed correctly (window 200000, per-call tokens). The `--output-format json` stdout and `--usage-output-file` do **not** carry per-call records or the window (the file has only totals and `lastCallInputTokens`), hence the log. Credits stay the displayed value for Copilot and still come from the usage file. Fallback: if the log is missing or has no records (other CLI version, `COPILOT_HOME` mismatch) the node uses `lastCallInputTokens` of the usage file as `context_tokens`, no window (ring uses the default), and no per-turn tokens, as before. Sub-agent calls are not counted in the tokens.
