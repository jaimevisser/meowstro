# Copilot AI credits (backend -> frontend)

Copilot gives no per-turn tokens, only AI credits. Contract (also in [api.md](../api.md)):

- `usage` transcript message block: `{type:"usage", input, output, cache_read, cache_write, context, model, credits?}`. For Copilot the token fields are 0 and `credits` (float, e.g. `2.1686`) is this turn's AI credits. `credits` is absent for non-Copilot providers and when Copilot's figure is unknown (status not complete); never 0 as a stand-in.
- `Agent.credits_total` (float, optional): sum of the turns' credits over the last 90 days; omitted when no turn reported credits. Keep `tokens_total` as is.

Frontend: where per-turn token use is shown for a Copilot cat, show `credits` (when present) instead of tokens; the context ring stays unknown (`context_tokens` 0) for Copilot.
