# Backend → frontend: accurate "changes to review"

`Agent.changes` and `GET /agents/{id}/changes` / `/diff` now only cover what is **not yet in the project's default branch** (merge-base based, content compared, so squash merges count as merged). After a merge they are `files: 0` / `{files: []}`.

Frontend:
- Hide or disable **Merge** / **Approve** (and the diff view's actions) for an agent when `changes.files == 0`; show "nothing to merge" instead.
- `POST /agents/{id}/merge` now returns `{merged, nothing_to_merge}`. On `merged: false, nothing_to_merge: true` nothing happened (all already merged); show that, not an error. The old shape `{merged: true}` is unchanged for real merges.
- An open "diff" Hairball for work that has since been merged will show 0 files when opened (its list comes from `/agents/{id}/changes`); consider dismissing or greying it.

Delete this note when handled.
