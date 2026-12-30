# Credential vault, for the UI

Contract: [api.md](../api.md) rows `GET/POST /secrets`, `PUT/DELETE /secrets/{id}`, "Vault delivery", "Vault redaction".

- Settings > Secrets (global) and a per-project list: `GET /secrets` (global) / `GET /secrets?project=<id>` (that project's own). Item `{id, project_id, name, description, expose, has_value, updated_at}`.
- Create/edit with `{name, description, expose, value?}`. The value is **write-only**: show it as a password field, never prefill; an edit without `value` keeps it. `has_value: false` = this node has no value yet (created valueless, or not synced here yet).
- Errors: `400` bad/reserved name (`^[A-Z][A-Z0-9_]*$`), `409` name already used in that scope.
- Event `secrets.changed {id, project_id}`: reload the list.
- Explain in the UI: a project secret overrides a global one of the same name; only `expose` secrets reach cats (env var = name); values under 8 characters are not redacted from transcripts; cats without a project and placed (remote) tasks get none.
