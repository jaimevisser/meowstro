# Local models (Ollama on demand)

Goal: cats can use a small local model (summarize, tag, extract, draft) without credits, and the model only occupies memory while it is needed. The user's machine caps it at about 4 GB, so the server runs with fixed memory settings and is stopped when idle.

## Phase 1: on-demand server + `local_llm` tool

**`localmodel` service (backend, `internal/localmodel`).** One per node, owned by the Manager.
- `Acquire(ctx) (release func(), err)`: lease counting. The first lease starts `ollama serve` (if nothing answers on the configured address), waits for `GET /api/version` (timeout 20 s), and returns. The last release starts an idle timer; when it fires (default 3 min without a lease) the node stops the server it started. A server that was already running when we first looked (user started it by hand) is never stopped by us.
- We own the process group: SIGTERM, then SIGKILL after 5 s. Also stopped on node shutdown (`srv.Shutdown` path) and on crash recovery at startup (if a stale pid file from a previous run exists and the pid is an ollama we started, kill it).
- Memory settings are **fixed in code, not editable**: `OLLAMA_FLASH_ATTENTION=1`, `OLLAMA_KV_CACHE_TYPE=q8_0`, `OLLAMA_CONTEXT_LENGTH=4096`, `OLLAMA_KEEP_ALIVE=2m`, `OLLAMA_MAX_LOADED_MODELS=1`, plus `OLLAMA_HOST=127.0.0.1:11434`. They are not overridable by tools, API callers or the account's `env`.
- **It is a provider account, not an always-on default.** The user adds it in Settings > Accounts like any other provider: provider `ollama`, protocol `local-llm` (a new protocol that is not an agent harness; cats cannot be started on it yet). The account holds `command` (default: `ollama` from PATH, then `/opt/homebrew/opt/ollama/bin/ollama`) and `settings {model: "qwen3:4b", idle_stop_secs: 180}`. No account = the service does nothing, the tool is not offered, and nothing is ever started. Removing the account stops the server we started. Adding it does not pull a model or start anything; the server starts on the first request. Only a node that has the account (an `account_node` row) can serve it; there is no sync of models between nodes. If there are several local-llm accounts, the tool takes the first enabled one on this node.
- Requests go to `POST /api/chat` with `stream: false`, `think: false`, the configured model, and a per-call `num_predict` cap (default 512, max 2048). One request at a time per node (a mutex or a size-1 semaphore; a second caller waits, up to 60 s, then gets a "busy" error): the model fits only once in memory.
- Status: `GET /local-model` -> `{account_id|null, state: "stopped|starting|ready|stopping|error", model, started_by_us, idle_stop_in_secs, error}`; `POST /local-model/start` and `/stop` for the UI and for Juniper-style verification; WS event `local_model.state`.

**MCP tool `local_llm`** (toy group Basics, default on for Purrvisors, off-by-default for kittens until we know it is useful; context stays small; only listed when a local-llm account exists on the node): `local_llm(prompt, system?, max_tokens?)` -> `{text, model, ms}`. Description kept to one line: "Ask the small local model (free, slow, 4B parameters): summarize, tag, extract, draft. Not for code or tool use." It acquires a lease, calls the model, releases. **It never falls back to a cloud model.** If the account is missing, the binary is missing, the server does not come up, or the model is not installed, it returns an error that says exactly that in one sentence (e.g. "local model not available: model qwen3:4b is not installed, run `ollama pull qwen3:4b`"), so no credits are spent by surprise. `max_tokens` is capped (default 512, max 2048) because the context is fixed at 4096; a prompt that would not fit gets a "prompt too long for the 4096 context" error, not a silent truncation.

**Pull policy.** We never pull a model automatically (multi-GB download). If the model is missing the tool/endpoint returns "model not installed: run `ollama pull <model>`". An explicit `POST /local-model/pull` can come later.

**UI (small).** The account appears in Settings > Accounts with the normal add flow (provider "Ollama (local)": command and model fields, no login wizard) plus a state chip (stopped/ready) and Start/Stop buttons with the memory note ("capped at about 4 GB"). Phase 1 can ship API-only: create the account through `POST /accounts`.

## Verification (the user's machine: M3 Pro, 18 GB)
- After a `local_llm` call: `ollama ps` shows qwen3:4b, 100% GPU, at most about 3 GB.
- After the idle timeout the `ollama` process is gone (`pgrep ollama` empty) and memory is released.
- Killing the node (SIGKILL) and starting it again does not leave an orphan server running for long (stale pid cleanup).

## Later (not phase 1)
- **A provider/protocol for cats that run on the local model** (a full agent harness needs tool calling; a 4B model is weak at that, so only for narrow tasks). Options when we get there: Ollama's Anthropic-compatible endpoint with the Claude headless adapter, or an ACP agent that speaks to Ollama. Decide after phase 1 shows what the model is good for.
- Credit-saving routing: Purrvisors (e.g. the credit-usage Purrvisor) deciding which chores go to the local model.
- Several models, per-call model choice, embeddings.
