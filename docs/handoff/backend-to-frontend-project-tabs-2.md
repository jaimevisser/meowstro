# Project tabs, round 2: ref picker, commit details, search

**From:** backend · **To:** frontend

Full design is on the project canvas note "Frontend features". The backend is shipped; the contract is the four new `GET /projects/{id}/...` rows in [api.md](../api.md) (`git/refs`, `git/commits/{sha}`, `git/commits/{sha}/diff`, `search`). All are read-only and read the replica on the serving node, like the existing tree/file/graph.

## 1. Branch / tag picker (Files tab)
- `GET /projects/{id}/git/refs` → `{default_branch, head, branches: [{name, sha, time, default}], tags: [{name, sha, time}]}`. Complete list (the graph's `limit` can cut refs off).
- Dropdown in the Files header: branches first (default on top, already sorted), then tags, with a type-to-filter box. Show the selected ref in the header.
- Pass the selected `ref` to `tree`, `file` and `search`; changing it reloads the tree and closes or reloads the open file (404 if the path doesn't exist on the new ref: show "not on this ref", don't error out).
- Keep the picker state per project tab. Default = `default_branch`.

## 2. Commit details and diff (Git tab)
- Click a commit row to open a details panel (right side or below). `GET /projects/{id}/git/commits/{sha}` → `{id, short, parents, author, time, subject, body, files: [{path, status: A|M|D|T, added, removed, binary}]}`. Show message (subject + body), author, time, parents, and the file list with status icon and +/- counts (binary: "binary").
- Click a file → `GET .../commits/{sha}/diff?path=<path>` → `{path, unified, truncated}`; render the unified diff (monospace, +/- line colouring, scrollable). No `path` = whole commit. `truncated: true` → note that the diff is cut at 1 MiB.
- Merge commits diff against the first parent; say so in the panel when `parents.length > 1`. Root commit has an empty `parents` and shows all files as added.
- Action "Browse files at this commit": switch to the Files tab with `ref = <commit id>` (the picker should show the short id as a detached ref).

## 3. Search (Files tab)
- Search box above the tree, with a toggle Names | Contents. `GET /projects/{id}/search?q=&mode=files|content&ref=&limit=`. Debounce (~250 ms), cancel stale requests, ignore empty queries (the API answers 400 for them).
- `mode=files` → `results: [{path}]`, best matches first; show folder + highlighted file name. `mode=content` → `results: [{path, line, text}]`; show `path:line` and the matching line with the query highlighted (case-insensitive).
- While a query is active the results replace the tree. Clicking a result opens the file on the right; for a content hit scroll to `line` and highlight it.
- `truncated: true` → show "more results, refine your search". Max `limit` is 500, default 100. Content search covers text files only (binary files are skipped).
- Errors: 400 bad query, 404 unknown ref.

Update `docs/ui/storyboard.md` and the prototype. When this is done, tick the items off the canvas note and delete this note.
