# Repo credentials (GitHub / GitLab)

Contract: `docs/api.md` (entities `GitCredential`, `Project`; rows `/git-credentials*`, "Credential resolution", "Cat env").

Frontend to do:
- Settings > Accounts: second section "Repo credentials": `GET /git-credentials`, add (`POST {kind,label,host?,token}`, 400 message is one readable sentence, show it), rename/replace token (`PATCH`), delete (`DELETE`, 204). Refetch on WS `git_credentials.changed`. The token is never returned.
- Add project sheet: let the user pick a credential; list repos with `GET /git-credentials/{id}/repos?q=` (same entry shape as `/github/repos`), send `git_credential_id` and `upstream_kind` (`github`|`gitlab`) with `POST /projects`.
- Project settings: choose a credential with `PATCH /projects/{id} {git_credential_id}` (`null`/`""` = auto). `project.git_credential` is the one actually used (read-only, may be null = ambient `gh`).
- Deleting a credential publishes `project.updated` for affected projects.
