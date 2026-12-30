# Issue sync: backend → frontend

Backend is done (see [api.md](../api.md) "Issue sync"); UI is for the Shelf agent.

- New endpoints: `GET/PUT /projects/{id}/issue-sync`, `POST /projects/{id}/issue-sync/run`. Status JSON: `{project_id, enabled, label, state, assignee, comment_back, provider, host, repo, last_run, last_ok, last_error, gate_mode, imported, skipped, closed, writeback_error}`. `PUT` takes any subset of `{enabled, label, state:"open", assignee, comment_back}`.
- WS event `issue_sync.updated` (project-scoped, payload = the status).
- Backlog items from issues carry an additive `issue: {provider, host, repo, number, url, state, note}`; show the `#number` link and `note` (e.g. "closed upstream while claimed").
- Show `gate_mode: "label_only"` as a warning: the label gate could not verify who set the label (the token cannot read permissions).
- Show `last_error` (offline, 401, 403...) and `writeback_error`; neither contains a token.
- Cheap UI: a switch + label field per project (project settings), "Sync now", last run time.
