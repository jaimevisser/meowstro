# Backend → frontend: delete project

New endpoint `DELETE /projects/{id}` (see [api.md](../api.md), Projects table): 204 on success, 404 for an unknown id. Full effects are listed there.

What the UI must do:
- Call it from the project settings with a confirmation. Remove the project from the list and close its canvas/tabs on 204.
- Listen for `project.deleted` (payload `{id}`) on `/ws/events` and drop that project from local state, so other windows refresh too.
- Expect `agent.updated` for cats that were archived (`ended: true`, `project_id` now empty) and for cats that only lost the project from `project_ids`. Re-fetch them.
