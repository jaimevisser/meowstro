# Backend → frontend: tool-use stats (Settings > "Tool use")

New endpoint `GET /api/v1/stats/tools?days=30&agent=<id>&kind=purrvisor|kitten` (default 30, 1..365, else `400`; `agent` unknown is `404`). All filters optional. Full contract in [api.md](../api.md).

```jsonc
{"days": 30,
 "kind": "kitten",            // only when kind= was sent
 "agent": "01J…",             // only when agent= was sent
 "tools": [{"name": "whoami", "calls": 42, "cats": 3, "avg_result_chars": 310, "max_result_chars": 2104, "last_used": 1765000000000,
            "enabled": true}],   // enabled: only with agent=; false when the toy is off for that cat
 "never_called": ["merge_agent_work", "terminal_read"],   // with kind= or agent=: that kind's tool list only
 "enabled_unused": ["canvas_add", "terminal_read"]}       // only with agent=: toys on for that cat, zero calls in the window
```

What the frontend must do (Pixel):
- Add a "Tool use" table under Settings. A window picker (7 / 30 / 90 / 365 days) maps to `days`.
- Rows from `tools` (already sorted by `calls` desc): name, calls, cats (distinct cats), avg and max result size, last used (format `last_used` as local time, "never" is not needed here).
- Show `never_called` as a separate, muted list below the table, with a caption such as "Not used in the last N days".
- `name` has no `mcp__meowstro__` prefix for Meowstro tools; provider tools (e.g. `Bash`) keep theirs.
- Responses are cached 60 s on the node, so a refresh inside a minute shows the same numbers.
- Add the endpoint to the typed client in `frontend/lib/api`; nothing else changes.
- Per-cat view (`agent=`): show `enabled_unused` as "switch off" candidates. Switching a toy off for one cat is `PATCH /agents/{id}` with `settings.disabled_toys` (the cat's own list). It is ignored while the cat has an `enabled_toys` allow-list, so leave that key alone or edit it instead.

Delete this note once the table is in.
