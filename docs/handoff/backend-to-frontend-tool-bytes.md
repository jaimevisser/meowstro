# Tool verbosity in GET /stats/tools (for Widget)

The Tool use table can show how verbose each tool is. Additive only; existing fields are unchanged.

- Each tool has `total_input_bytes`, `avg_input_bytes`, `max_input_bytes` (the call's input JSON) and `total_result_bytes`, `avg_result_bytes`, `max_result_bytes` (the paired result text). Sizes are UTF-8 bytes; the `*_chars` fields remain.
- Response has `totals: {calls, input_bytes, result_bytes}` summed over the listed tools.
- Optional `sort=calls|result_bytes|input_bytes` (default `calls`, ties by name; else `400`). The `*_bytes` sorts rank by the `total_*` field, descending. The response echoes `sort` when it was given.
- Suggested columns: input and result bytes next to calls, formatted like the chars column (`850 B`, `2.4 KB`). Add a sort control that sends `sort=`.

Full contract: [api.md](../api.md) (the `GET /stats/tools` row).
