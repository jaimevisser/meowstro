# Changes in groups (frontend uses this, backend please confirm in api.md)

The right pane now reads the cat's changes in two layers. Contract as the frontend codes against it (Whiskers' task, Gearbox's backend):

- `GET /agents/{id}/changes` → `{files, uncommitted, committed}`. Same file shape `{path, status, added, removed}`. `files` is the net list (as today). A path may be in both `uncommitted` and `committed`, never only in `files`. Missing `uncommitted`/`committed` = older backend: the frontend shows one list, as before.
- `GET /agents/{id}/diff?path=&layer=all|uncommitted|committed` (default `all`). The frontend sends `layer` only when it is not `all`.
- `POST /agents/{id}/commit` → `{committed: bool}`; `false` = the worktree was already clean. A missing field counts as committed.

The frontend side is on `agent/pixel-balance` (see `frontend/lib/api/api_client.dart`, `frontend/lib/state/changes_logic.dart`). Backend: document this in `docs/api.md` and delete this note when it has landed.
