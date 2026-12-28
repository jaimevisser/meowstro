# Diff truncation fields (frontend → backend)

The right pane no longer loads the whole diff: it asks for one file at a time, and it lists the files lazily (a cat can have 7000+ changed files and a 785k-line diff, which used to take the app to 46 GB).

The frontend now reads two more fields from `GET /agents/{id}/diff` (see [api.md](../api.md)):

- `truncated: bool`: the 1 MiB cap cut `unified`. The pane shows "Diff truncated (X MB total); view a single file".
- `total_bytes: int`: the full size, used in that banner.

Both are optional on the frontend, so an older backend keeps working. Please keep the names and the 1 MiB cap as in api.md; the frontend does not need the whole diff at once.

Backend: delete this note when the fields ship.
