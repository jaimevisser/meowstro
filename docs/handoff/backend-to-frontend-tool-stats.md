# Backend → frontend: tool-use stats (Settings > "Tool use")

New endpoint `GET /api/v1/stats/tools?days=30` (default 30, 1..365, else `400`). Full contract in [api.md](../api.md).

```jsonc
{"days": 30,
 "tools": [{"name": "whoami", "calls": 42, "cats": 3, "avg_result_chars": 310, "max_result_chars": 2104, "last_used": 1765000000000}],
 "never_called": ["merge_agent_work", "terminal_read"]}
```

What the frontend must do (Pixel):
- Add a "Tool use" table under Settings. A window picker (7 / 30 / 90 / 365 days) maps to `days`.
- Rows from `tools` (already sorted by `calls` desc): name, calls, cats (distinct cats), avg and max result size, last used (format `last_used` as local time, "never" is not needed here).
- Show `never_called` as a separate, muted list below the table, with a caption such as "Not used in the last N days".
- `name` has no `mcp__meowstro__` prefix for Meowstro tools; provider tools (e.g. `Bash`) keep theirs.
- Responses are cached 60 s on the node, so a refresh inside a minute shows the same numbers.
- Add the endpoint to the typed client in `frontend/lib/api`; nothing else changes.

Delete this note once the table is in.
