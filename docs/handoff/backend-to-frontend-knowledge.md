# Backend → frontend: knowledge (memory logs and manuals)

Status: **backend is live** (implemented as documented). Build the UI against `docs/api.md` "Knowledge (memory repo: logs and manuals)"; this note adds the practical details.

## What it is
Cats write one-line log entries (`log_note`) and read shared manuals. They live as markdown in a git repo on the node; the UI shows and edits them through `/knowledge/*`.

## Endpoints (all `/api/v1`, exact shapes in `docs/api.md`)
- `GET /knowledge/logs?project=&scope=&cat=&q=&before=&limit=` → `{entries: [LogEntry], next: string|null}`, newest first. `limit` default 50, max 200. Page by passing the previous `next` as `before` until it is `null`. `q` is full text; `cat` is an exact name from `/knowledge/cats`. `scope=general` = the general log, `scope=project` + `project=<id>` = one project, nothing = all.
- `POST /knowledge/logs {text, scope, project?}` → `201 {entry, truncated}`. The entry is written as cat `User`. Text over 400 characters is cut (`truncated: true`): show a small "cut to 400 characters" hint, or limit the field to 400.
- `GET /knowledge/manuals` → `[{name, description, updated_at}]`; `GET /knowledge/manuals/{name}` → `{name, description, body, updated_at}`; `PUT /knowledge/manuals/{name} {body}` (creates or replaces; `201`/`200`); `DELETE …/{name}` → `204`.
- `GET /knowledge/cats?project=` → `[string]` for the cat filter chips.
- `GET /search?q=` now also returns `kind: "log"` (`ref_id` = entry id) and `kind: "manual"` (`ref_id` = name).

`LogEntry = {id, ts, date, cat, project, scope, text}`: `ts` unix ms, `date` `YYYY-MM-DD`, `project` project id (empty for `general`), `scope` `project|general`, `id` stable (`<file path>:<line>`), good as a list key.

## Event
`knowledge.updated {kind: "log"|"manual", project}` (project id or `""`) on every write, including cats' `log_note`. Refetch the visible list (for logs, only the first page and only when `project` is empty or matches the filter).

## Limits and errors
- Log text: max 400 chars (cut, flagged). Empty text → `400`.
- Manual name: `[a-z0-9][a-z0-9-]{0,63}`, no `.md`; body 1 byte..64 KB. Bad name/empty body → `400`, over 64 KB → `413`.
- `README` is the manuals index: it is not in the list, `GET /knowledge/manuals/README` works, `PUT` replaces it, `DELETE` is `400`.
- Unknown manual → `404`; unknown `project` → `404`; bad `before`/`limit`/`scope` → `400`. Errors are `{error: {code, message}}` like everywhere else (`message` is one sentence; `code` `bad_request`, `not_found`, `too_large`).
- Manual descriptions are the first line of the file (a "Use when..." sentence): the editor should say so.
