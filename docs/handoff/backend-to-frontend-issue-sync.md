# Issue sync: backend → frontend

Backend is done (see [api.md](../api.md) "Issue sync"); UI is for the Shelf agent.

- New endpoints: `GET/PUT /projects/{id}/issue-sync`, `POST /projects/{id}/issue-sync/run`. Status JSON: `{project_id, enabled, label, state, assignee, comment_back, provider, host, repo, last_run, last_ok, last_error, gate_mode, gate_note, allow_label_only, truncated, imported, skipped, closed, writeback_error}`. `PUT` takes any subset of `{enabled, label, state:"open", assignee, comment_back, allow_label_only}`.
- WS event `issue_sync.updated` (project-scoped, payload = the status).
- Backlog items from issues carry an additive `issue: {provider, host, repo, number, url, state, note}`; show the `#number` link and `note` (e.g. "closed upstream while claimed").
- Show `gate_mode: "unverified"` as an error with `gate_note` (nothing is imported until the token can read events/permissions or the user switches on `allow_label_only`); show `"label_only"` as a warning with `gate_note`. Show `truncated` as a notice (more than 1000 labelled issues; nothing was closed). Keep `comment_back` off by default and say the done-comment posts the outcome text to the tracker (vault values in it are replaced by `‹secret:NAME›` first, anything else is posted as written, and the issue may be public).
- Show `last_error` (offline, 401, 403...) and `writeback_error`; neither contains a token.
- Cheap UI: a switch + label field per project (project settings), "Sync now", last run time.
