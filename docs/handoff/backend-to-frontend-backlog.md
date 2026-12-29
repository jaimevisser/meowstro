# Shared backlog: backend is ready, UI and Dart client are open

Backend slice 1 is done (migration 0031). Contract: [api.md](../api.md) "Shared backlog". The follow-up needs a typed client in `frontend/lib/api` and a UI; nothing in the Flutter code was touched.

- REST: `GET/POST /projects/{id}/backlog`, `GET/PATCH/DELETE /backlog/{id}`, `POST /backlog/{id}/deps`, `DELETE /backlog/{id}/deps/{dep}`, `POST /backlog/{id}/claim {agent_id}`, `GET /agents/{id}/backlog/next`.
- WS event `backlog.updated` (project scoped, payload `{project_id, items}`); a claim also publishes `work.updated` for the claimer.
- Claim errors: 409 (lost race, blocked, claimer paused/held, item not open), 403 (named for someone else, no project access), 400 (not a Purrvisor).
- Delete this note when the client and UI exist.

Availability (api.md "Availability for Anyone items"): a claim of an Anyone item by an occupied Purrvisor (status working/waiting, active or queued personal work, running tasks) is `409 ... not available for Anyone items`; an item named for the claimer is exempt. `GET /agents/{id}/backlog/next` returns `{item: null, reason}` or only named items in that case. The UI should grey out "claim" for Anyone items on such a Purrvisor and show the 409 message.
