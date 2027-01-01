# Local models (Ollama on demand)

Goal: cats can use a small local model (summarize, tag, extract, draft) without credits, and the model only occupies memory while it is needed. The user's machine caps it at about 4 GB, so the server runs with fixed memory settings and is stopped when idle.

## Phase 1: on-demand server + `local_llm` tool

**`localmodel` service (backend, `internal/localmodel`).** One per node, owned by the Manager.
- `Acquire(ctx) (release func(), err)`: lease counting. The first lease starts `ollama serve` (if nothing answers on the configured address), waits for `GET /api/version` (timeout 20 s), and returns. The last release starts an idle timer; when it fires (default 3 min without a lease) the node stops the server it started. A server that was already running when we first looked (user started it by hand) is never stopped by us.
- We own the process group: SIGTERM, then SIGKILL after 5 s. Also stopped on node shutdown (`srv.Shutdown` path) and on crash recovery at startup (if a stale pid file from a previous run exists and the pid is an ollama we started, kill it).
- Memory settings are **fixed in code, not editable**: `OLLAMA_FLASH_ATTENTION=1`, `OLLAMA_KV_CACHE_TYPE=q8_0`, `OLLAMA_CONTEXT_LENGTH=4096`, `OLLAMA_KEEP_ALIVE=2m`, `OLLAMA_MAX_LOADED_MODELS=1`, plus `OLLAMA_HOST=127.0.0.1:11434`. They are not overridable by tools, API callers or the account's `env`.
- **It is a provider account, not an always-on default.** The user adds it in Settings > Accounts like any other provider: provider `ollama`, protocol `local-llm` (a new protocol that is not an agent harness; cats cannot be started on it yet). The account holds `command` (default: `ollama` from PATH, then `/opt/homebrew/opt/ollama/bin/ollama`) and `settings {model: "qwen3:4b-instruct", idle_stop_secs: 180}`. No account = the service does nothing, the tool is not offered, and nothing is ever started. Removing the account stops the server we started. The idle stop runs on the node clock (`core.Config.Clock`, see architecture.md#clock), so tests drive it with a fake clock. Adding it does not pull a model or start anything; the server starts on the first request. Only a node that has the account (an `account_node` row) can serve it; there is no sync of models between nodes. If there are several local-llm accounts, the tool takes the first enabled one on this node.
- Requests go to `POST /api/chat` with `stream: false`, `think: false`, the configured model, and a per-call `num_predict` cap (default 512, max 2048). One request at a time per node (a mutex or a size-1 semaphore; a second caller waits, up to 60 s, then gets a "busy" error): the model fits only once in memory.
- Status: `GET /local-model` -> `{account_id|null, state: "stopped|starting|ready|stopping|error", model, started_by_us, idle_stop_in_secs, error}`; `POST /local-model/start` and `/stop` for the UI and for Juniper-style verification; WS event `local_model.state`.

**MCP tool `local_llm`** (toy group Basics, default on for Purrvisors, off-by-default for kittens until we know it is useful; context stays small; only listed when a local-llm account exists on the node): `local_llm(prompt, system?, max_tokens?)` -> `{text, model, ms}`. Description kept to one line: "Ask the small local model (free, slow, 4B parameters): summarize, tag, extract, draft. Not for code or tool use." It acquires a lease, calls the model, releases. **It never falls back to a cloud model.** If the account is missing, the binary is missing, the server does not come up, or the model is not installed, it returns an error that says exactly that in one sentence (e.g. "local model not available: model qwen3:4b-instruct is not installed, run `ollama pull qwen3:4b-instruct`"), so no credits are spent by surprise. `max_tokens` is capped (default 512, max 2048) because the context is fixed at 4096; a prompt that would not fit gets a "prompt too long for the 4096 context" error, not a silent truncation.

**Pull policy.** We never pull a model automatically (multi-GB download). If the model is missing the tool/endpoint returns "model not installed: run `ollama pull <model>`". An explicit `POST /local-model/pull` can come later.

**UI (small).** The account appears in Settings > Accounts with the normal add flow (provider "Ollama (local)": command and model fields, no login wizard) plus a state chip (stopped/ready) and Start/Stop buttons with the memory note ("capped at about 4 GB"). Phase 1 can ship API-only: create the account through `POST /accounts`.

## Adding it: as easy as possible
In Settings > Accounts > Add account the user picks **Local model** (provider `ollama`) and a model. Nothing else to configure.

1. **Detect.** `GET /local-model/setup` -> `{binary: {found, path, install_hint}, models: [{name, size_bytes, installed}], suggested: [{name, size_gb, note}], state}`.
   - `binary.found` is false: the UI shows "Ollama is not installed. Install it with:" and a copyable `brew install ollama` (`install_hint`), plus a **Check again** button (re-calls setup). Meowstro does not run brew itself.
   - `binary.found` is true: the UI shows the model picker right away. `models` are the installed models (read with a short-lived lease: start the server, `GET /api/tags`, release; the idle timer stops it again), `suggested` is a small built-in list (first entry `qwen3:4b-instruct`, about 2.5 GB, "no reasoning, fits in 4 GB"; plain `qwen3:4b` is the always-thinking 2507 variant and is listed last as "reasoning, slow") merged in with `installed: false` when not present. A free-text model name is allowed too.
2. **Add.** An installed model: the UI calls `POST /accounts` straight away (`provider: "ollama"`, `protocol: "local-llm"`, `settings.model`) and the account exists; no login wizard, no tokens. 
3. **Not installed yet.** Picking a model that is not installed shows "Download (about 2.5 GB)". The user confirming that click is the consent (still no automatic pulls anywhere else). `POST /local-model/pull {model}` starts it (202, one pull at a time), progress arrives as WS `local_model.pull` `{model, state: "pulling|done|error", completed, total, error?}`; when done the UI adds the account as in step 2. Cancel: `DELETE /local-model/pull`. The pull runs through the same service (starts `ollama serve` with the fixed env, lease held during the pull) and uses Ollama's `POST /api/pull` stream.
4. After adding, the account row shows the state chip (stopped/ready), Start/Stop, and a Remove.

## Benchmark (2026-12-14): is a 4B local model worth it for chores?
10 real chores from our own agent transcripts, `qwen3:4b-instruct` (Q4, 4096 context, fixed env block) against Haiku, both with one-shot prompts. Speed was a wash (local 0.5-3.8 s warm, Haiku 1.6-3.1 s). Quality, judged by the lead:

| Chore | Local result |
|---|---|
| Titles (3, max 6 words) | usable (2 good, 1 generic) |
| One-sentence summaries (3) | weak: vague, lost specifics, one invented claim ("full test coverage"), one typo |
| JSON extraction (2) | 1 right, 1 wrong value (reported branch `main` instead of the feature branch) |
| Classify 5 messages | 3 of 5 agree with Haiku (the other 2 are ambiguous report/note) |
| Commit message from a diff | acceptable subject, misleading bullets (mixed up test fixture names with features) |

Conclusion: usable only for low-stakes chores (titles, rough tags). Not reliable for extraction or summaries that someone will act on. A Haiku call costs very little, so the credit saving is small compared with the quality loss. **Decision: keep the local model as an opt-in account and the `local_llm` tool as is; do not build node-side chores on it.** If we want cheap background chores (auto titles, summaries for search), route them to Haiku instead. Revisit with a bigger model if the machine allows it (the 4 GB cap is what limits us).

## Verification (the user's machine: M3 Pro, 18 GB)
- After a `local_llm` call: `ollama ps` shows qwen3:4b-instruct, 100% GPU, at most about 3 GB.
- After the idle timeout the `ollama` process is gone (`pgrep ollama` empty) and memory is released.
- Killing the node (SIGKILL) and starting it again does not leave an orphan server running for long (stale pid cleanup).

## Later (not phase 1)
- **A provider/protocol for cats that run on the local model** (a full agent harness needs tool calling; a 4B model is weak at that, so only for narrow tasks). Options when we get there: Ollama's Anthropic-compatible endpoint with the Claude headless adapter, or an ACP agent that speaks to Ollama. Decide after phase 1 shows what the model is good for.
- Credit-saving routing: Purrvisors (e.g. the credit-usage Purrvisor) deciding which chores go to the local model.
- Several models, per-call model choice, embeddings.

## Reasoning models (learned on the real Ollama)
`qwen3:4b` is now the always-thinking variant: with `think:false` it still reasons inside `message.content`, and with thinking on the reasoning (which counts against `num_predict`) can eat the whole budget before any content appears. `/no_think` does nothing. Use `qwen3:4b-instruct` (default). `local_llm` is defensive anyway: it keeps only the text after the last `</think>`, never returns `message.thinking`, and answers an empty result with "model produced no answer within max_tokens: it seems to be a reasoning model; use a non-reasoning model such as qwen3:4b-instruct or raise max_tokens". It still sends `think:false`, but does not rely on it.
