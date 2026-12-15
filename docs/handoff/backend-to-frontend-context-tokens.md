# Backend → frontend: context size per cat (`context_tokens`)

`Agent` (see `docs/api.md`) gained two ints, add-only:
- `context_tokens`: total input tokens (input + cache read + cache write) of the last model call of the cat's current session, i.e. how full its context is. `0` = unknown (no turn yet, provider reports no usage, or just after `/new` / an account switch).
- `tokens_total`: in+out+cache tokens over the recorded turns of the last 90 days (optional to show).

`agent.updated` (payload `{context_tokens}`) is published once after each turn whose value changed, and by `/new` when it resets to 0. Re-fetch the agent by id as for any `agent.updated`.

Frontend: build the context donut on `context_tokens`. The window size is NOT provided by the backend; pick it client-side per model (e.g. 200k, 1M for `[1m]` contexts) and hide the donut when `context_tokens == 0`. `/compact` is a provider turn: the value drops after the compact turn finishes. Only Claude reports usage so far; Copilot/agy/local stay 0.
