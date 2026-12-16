# General instructions endpoint (for Widget)

Backend is in: a user-editable text that goes into every cat's context on this node. Add a text field for it in node settings.

- `GET /settings/general-context` → `{text: string}` (`""` when unset).
- `PUT /settings/general-context` `{text}` → `{text}` (the stored value). Max 32KB, else `400`. Whitespace-only is stored as `""`, which clears it.
- It shows in `GET /agents/{id}/context` as layer `general` (title "General instructions", kind `node`), placed after the Purrvisor role. The layer is absent when empty.

Full contract: [api.md](../api.md) (the `/settings/general-context` row and the `/agents/{id}/context` entry).
