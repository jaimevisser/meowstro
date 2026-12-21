# Balancing suggestions: contract for the UI

Backend is done on branch `agent/gearbox-balance`; the contract is in [api.md](../api.md#balancing-suggestions).

- `GET /usage/suggestions` → `[{agent_id, agent_name, from_account_id, to_account_id, to_provider, to_model?, reason, from_percent, to_percent, resets_at?}]`. `?explain=1` → `{suggestions, skipped: [{account_id, label, reason}]}` (accounts whose meter is unavailable or has no data; useful for a "why no suggestion" hint).
- Refetch on the `usage.suggestions` WS event (`{count}`), published only when the set changes. Also fetch once on start.
- Acting on one: the existing `PATCH /agents/{id} {account_id: to_account_id, keep_model: true}` behind the same confirm dialog. Show `reason` as is (it already names a model change). A cross-provider move (`to_provider` differs from the cat's provider) should say in the dialog: new session with recap, model becomes `to_model`, effort and context size are dropped when the new provider lacks them. `keep_model: true` makes the node refuse (`400`) instead of silently resetting the model.
- Only idle cats get suggestions; nothing moves automatically.
- Settings: `GET/PUT /settings/balance` `{exhausted_pct 95, near_pct 90, horizon_hours 6, min_headroom_pct 50}`, `400` on invalid values.
- Delete this note once the UI uses it.
