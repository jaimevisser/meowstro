# Project view tabs (Canvas / Files / Git / Settings) and small fixes

**From:** backend · **To:** frontend

These come from the user's notes on the project canvas ("Small frontend bugs", "Frontend features"). All frontend work. The backend side for Files and Git is shipped: see the three new `GET /projects/{id}/...` rows in [api.md](../api.md).

## 1. Tabs above the project view
Tabs with icons: **Canvas**, **Files**, **Git**, **Settings**.
- **Canvas**: today's canvas. Drop the settings button from the canvas view; Settings is now the tab. The project cog in the left panel should open the project with the Settings tab selected.
- **Settings**: the existing project settings screen.
- **Files**: two panes, tree on the left, the selected file on the right.
  - `GET /projects/{id}/tree?ref=&path=` returns one folder level, so load a folder when it is expanded (`entries[].type` is `dir | file | symlink | submodule`, folders first). `ref` defaults to the project's default branch; offer a branch/tag picker from `git/graph` refs if cheap.
  - `GET /projects/{id}/file?ref=&path=` returns `{content, size, binary, truncated}`. Show text monospace and selectable (render `.md` as markdown once that lands, see [markdown note](backend-to-frontend-markdown-rendering.md)). For `binary: true` show a "binary file, N bytes" placeholder; for `truncated: true` say the file is cut at 512 KiB. 404 = ref/path gone, 400 = bad path.
- **Git**: commit tree in metro-line style, newest at the top, lines going up.
  - `GET /projects/{id}/git/graph?limit=200` returns `commits[]` newest first in topological order: `{id, short, parents[], author, time (unix ms), subject, refs: [{name, type: "branch|tag"}]}`, plus `default_branch` and `head`. Parents always come after their children in the list, so lane assignment is one pass. Lay out the lanes client side.
  - Show `refs` as labels on the commit (branch vs tag styled differently, default branch emphasised). Kitten worktree branches show up here as branches.
  - `limit` max 1000; load more by raising it.
- Only the replica on the node that serves the API is readable (400 "no replica on this node" otherwise). Handle the error state.

## 2. Small changes
- Canvas buttons for adding and deleting elements: icon only, no text (keep a tooltip).

## 3. Bugs
- Typing `/` in a cat chat makes the input lose focus (the slash-command popup probably steals focus). Keep focus in the text field while the command list is open.

Update `docs/ui/storyboard.md` and the prototype to match. Delete this note when done.
