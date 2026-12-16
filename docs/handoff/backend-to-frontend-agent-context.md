# Agent context view (new endpoint)

`GET /agents/{id}/context` is live on the backend (read-only). Contract: [api.md](../api.md), REST table.

Response: `{layers: [{id, title, kind, source, delivery, text, bytes, truncated}], total_bytes, est_tokens}`, layers in the order the provider receives them.

- `kind`: `node` (Meowstro's own prompt layers), `repo_file` (instruction files the provider loads from the cat's cwd; the set depends on the provider, see api.md), `provider_memory` (claude only for now).
- `delivery`: `every turn`, `first message`, `provider-native` or `""`.
- `text` is capped at 64KB per file layer (`truncated: true`); `bytes` is the full size.

For the frontend: a read-only "Context" view per cat (layers as collapsible sections, with `est_tokens` in the header). No UI exists yet.
