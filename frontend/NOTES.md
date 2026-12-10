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

Stubbed / simplified: Mermaid diagrams render as source text; terminals are polled plain text (no xterm); the login wizard's "Show details" is a raw text PTY view with ANSI stripped (read-only); Android uses a drawer layout for narrow widths (no bottom navigation yet); `flutter build macos` was not run (no Xcode).

Login wizard (docs/api.md "Login wizard"):

- Re-login ("Log in" button) is shown when any `account.nodes[].status == logged_out`; it sends `{provider: account.provider, account_id}`. Assumes `provider` is accepted/ignored alongside `account_id` (contract lists it as required in the body shape).
- The Login's `message` is not rendered; `done` shows the account as `<provider> · <label>` looked up via `account_id` in `/accounts`, falling back to `Login.label`.
- `paste_code` action type is handled as a paste field (listed in the Login object but not in the wizard steps). `install` action shows `hint`.
- Label defaults to "<first word of provider name> · personal"; sent only when non-empty. Label is not sent on re-login.
- Dialog close sends `DELETE /logins/{id}` if the login is not in a terminal state. Auto-open of URLs happens once per (login id, url).
- `POST /accounts` and `POST /accounts/{id}/login` are no longer used by the client.
- Browser auto-open on web may be blocked by popup blockers (the call happens after an async event); the "Open browser again" button covers it.
