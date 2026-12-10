# Frontend notes / API gaps

Assumptions made where docs/api.md is silent (please confirm or specify in the contract):

- `GET /tasks/{id}/output?since=` response shape is unspecified. The client accepts a bare string or `{output|text|data, next|offset|size}`; `since` is a byte/char offset.
- Event `id` is treated as an opaque string (works for ints or ULIDs) and echoed back as `?after=`.
- `message.created` events are handled by re-fetching `GET /agents/{id}/messages?after_seq=<last seq>`; `message.delta` payload `{text}` is appended to a streaming bubble until an assistant message arrives.
- `FeedItem.diff_ref` is opaque; the right pane just shows the feed item's agent diff (`GET /agents/{agent_id}/diff`), ignoring the ref value.
- `GET /github/repos?q=` items: accepts `name|full_name|nameWithOwner` and `url|clone_url|html_url`, `description`.
- Spawn: `avatar_seed` is not in `POST /agents`, so the UI sends the chosen seed with `PATCH /agents/{id}` right after creation. Please accept `avatar_seed` on create.
- Purrvisor limits/permissions/notification level are stored in `settings` (keys: max_children, max_depth, can_spawn, can_message, can_merge, can_add_projects, notifications). Project agent defaults likewise in project `settings` (default_account_id, default_node_id, branch_prefix, setup_command, test_command, auto_checkpoint, approval_before_pr, docker_allowed). Backend may adopt or remap these keys.
- Purrvisor project access / account / node cannot be edited via `PATCH /agents/{id}` (only name, context, settings, avatar_seed), so the edit form shows them read-only.

Missing endpoints (UI stubbed):

- Archive/remove project; node settings (docker mode, max agents); "From node" project listing on peers; image upload for canvas image cards (`POST /attachments` exists in the client contract, but no file picker is wired); feed `answer` for permission Allow/Deny relies on options being provided.
- Account usage account-selection (gear on usage widget) is not implemented.

Stubbed / simplified: Mermaid diagrams render as source text; terminals are polled plain text (no xterm); account login PTY is a raw text dialog with ANSI stripped; Android uses a drawer layout for narrow widths (no bottom navigation yet); `flutter build macos` was not run (no Xcode).
