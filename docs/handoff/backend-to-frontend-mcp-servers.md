# MCP servers (user-defined)

Contract: `docs/api.md` rows `/mcp-servers` and `settings.mcp_servers`; spawn_agent param in `docs/mcp-tools.md`.

Frontend must:
- Settings screen: list/add/edit/delete via `GET /mcp-servers`, `PUT/DELETE /mcp-servers/{name}`. Form: name, type (stdio: command, args, env; http: url, headers), description. Values of `env`/`headers` come masked as `"********"`; when editing fetch `GET /mcp-servers/{name}?reveal=true`. Sending `"********"` back keeps the stored value.
- Cat settings (and optionally project settings): multi-select of registry names, saved as `settings.mcp_servers` via the existing PATCH (`[]` = none, `null` deletes the key; for a cat that means "use the project default").
- Tool calls from these servers appear as normal tool calls named `mcp__<server>__<tool>`.
- Show `used_by` in the list; DELETE removes the name from cats/projects.
