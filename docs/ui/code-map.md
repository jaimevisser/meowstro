# Frontend code map

Where things live in `frontend/lib`, and the conventions for adding to it. Keep this short; update it when you add a folder or move a concern.

## Folders

| Folder | What lives there |
|---|---|
| `api/` | `api_client.dart`: the typed REST client (docs/api.md). `local_token*.dart`: the macOS local token. |
| `models/` | Hand-written JSON models, one file per domain. `models.dart` is a barrel. |
| `state/` | Riverpod providers and notifiers. `providers.dart` is a barrel. |
| `ui/` | App shell: `home.dart` (layout, WS event refresh), `connect_screen.dart`, `theme.dart`. |
| `ui/left/` | Left pane: project and cat lists, rows, usage widget, node chips. |
| `ui/center/` | `agent_shell.dart` (cat page tabs), `project_shell.dart` (project page). |
| `ui/center/chat/` | Cat chat: `chat_view`, bubbles, tool chips, `composer`, cat bubble, account switch. |
| `ui/center/canvas/` | Project canvas: view, cards, painting and minimap. |
| `ui/center/agent/` | Cat page Toys, MCP servers (`cat_mcp_servers.dart`) and Stats tabs, and the cat-to-cat Messages tab. |
| `ui/center/tasks/` | Background tasks tab and task output. |
| `ui/center/files/` | Project file browser. |
| `ui/center/git/` | Git graph, commit panel, diff view. |
| `ui/center/context/` | Cat context tab. |
| `ui/center/feed/` | Hairballs and Purrs feed. |
| `ui/center/boops/` | Boops page (sources: schedule, node_start, cat_context, cat_idle, project_idle, queue_drained). |
| `ui/center/backlog/` | Project Backlog tab: `backlog_tab` (capture + sections, `AddresseePicker`), `backlog_row` (badges, Claim menu), `backlog_edit_dialog` (edit + dependencies). |
| `ui/center/work/` | Purrvisor Work tab (work queue), row, edit/transfer, receipt and the Queue this dialog. |
| `ui/center/knowledge/` | Knowledge page (`knowledge_page.dart`: Logs | Manuals). `logs_view` (filters + composer + list), `log_list` (paged, day headers), `log_row` (row, cat colours), `log_composer`, `scope_picker`; `manuals_view` (master-detail, `ManualPane`), `manual_dialog` (New manual). |
| `ui/right/` | Right pane: the changes list (`changes_list.dart`: All, Uncommitted and Committed groups), diff, Commit and Merge (`diff_pane.dart`). |
| `ui/settings/` | Settings screen (one file per tab; `secrets_tab` + `secrets_section` for the vault; `mcp_servers_tab` + `mcp_server_dialog`, `mcp_server_picker`, `key_value_editor` for MCP servers; Accounts has the AI providers and `repo_credentials_section` + `repo_credential_dialog` + `repo_credential_picker` for repo credentials), login wizard, Purrvisor form, local model. |
| `ui/center/agent/` | Cat page Toys and Stats tabs, the cat-to-cat Messages tab, and the cat's MCP servers dialog (`cat_mcp_servers.dart`). |
| `ui/common/` | Shared widgets, one family per file. `widgets.dart` is a barrel. |

## Where to look for X

- A transcript message: `ui/center/chat/message_bubble.dart`; a tool call: `tool_chip.dart`; a cat-to-cat message row: `ui/center/agent/message_rows.dart`.
- An assignment and its verification (Reported vs Verified, Acknowledge): `ui/center/agent/assignment_tab.dart`; completion (requirements, Approve/Return on a pending supervisor review, Sign off/Return on a human_signoff, read-only peer reviewer): `ui/center/agent/completion_section.dart`; evidence claims under Reported: `ui/center/agent/evidence_list.dart`; the decisions history with stale marks: `ui/center/agent/review_history.dart`; models `models/assignment.dart`; logic `state/assignment_logic.dart`; the sign-off call `signoffAssignment` next to `reviewAssignment` in `api/api_client.dart`; providers `assignmentsProvider` and `verificationProvider` in `state/api_providers.dart` (404 = none), refetched on `assignment.updated` in `ui/home.dart`.
- The work queue (docs/api.md "Work queue"): model `models/work.dart`; typed calls `workQueue`, `enqueueWork`, `reorderWork`, `completeWork`… in `api/api_client.dart`; `workQueueProvider` (replaced by `work.updated` in `ui/home.dart`) in `state/work.dart`; pure rules (sections, badge count, reorder, capture modes, default target) `state/work_logic.dart`; the Work tab `ui/center/work/work_tab.dart` with `work_row.dart`, `work_edit_dialog.dart` (edit, transfer), `work_receipt.dart` (receipt, Mark done) and the "Queue this" dialog `queue_this_dialog.dart` (used by message bubbles, Purr and Hairball cards); composer capture (⊕ menu, Cmd+Enter) in `ui/center/chat/composer.dart`.
- The shared project backlog (docs/api.md "Shared backlog"): model `models/backlog.dart`; typed calls `backlog`, `createBacklogItem`, `patchBacklogItem`, `claimBacklogItem`, `backlogNext`… in `api/api_client.dart`; `backlogProvider` (replaced by `backlog.updated` in `ui/home.dart`) in `state/backlog.dart`; pure rules (sections and order, blocked label, label/priority parsing, plain-language claim errors, which Purrvisors can claim) `state/backlog_logic.dart`; the view is the project tab `AppView.projectBacklog` in `ui/center/project_shell.dart`, UI in `ui/center/backlog/`. Test: `test/backlog_test.dart` (fake node behind the real `ApiClient`).
- Queue this selection and "open the source": the `source_ref` shape (`SourceRef` in `models/work.dart`; `sourceRef()` builder, excerpt cap and calm "gone" sentences in `state/source_logic.dart`); the read-only navigation `openSource` and the highlight (`sourceFocusProvider`) in `state/source_focus.dart`; the source chip and the highlight banner `ui/center/work/source_link.dart`; selecting text offers the chip and menu item via `ui/common/queueable_selection.dart` (wraps message bubbles and Purr/Hairball cards; `MarkdownText(selectable: false)` inside it); scrolling a lazy list to a target `ui/common/reveal.dart` (chat `chat_view.dart`, feeds `feed_page.dart`); right-click over selectable text is `ui/common/secondary_click.dart` (a raw Listener, since a `SelectionArea` wins the gesture arena). Tests: `test/source_nav_test.dart` (a fake node behind the real `ApiClient`, every request recorded).
- The heavy task queue (docs/api.md "Heavy task queue"): the task model `models/task.dart` (`queued`, `queue_position`, `heavy`, `TaskSlots`, `TaskLimits`); typed calls `nodeTasks`, `taskSlots`, `taskLimits`, `setTaskLimits` in `api/api_client.dart`; providers `nodeTasksProvider`, `taskSlotsProvider`, `taskLimitsProvider` in `state/api_providers.dart` (refetched on every `task.*` in `ui/home.dart`); pure rules (state text, Cancel vs Kill, slot summary, heavy list order, limit validation) `state/task_logic.dart`; a cat's queued row and Cancel `ui/center/tasks/tasks_tab.dart`; the litter-box line `ui/left/heavy_tasks_chip.dart`, its dialog `heavy_tasks_dialog.dart` and the slot field `heavy_slots_form.dart`.
- Placed tasks (docs/api.md "Placed tasks"): the model fields and `unknown`, `placed`, `canRetry`, `workerUnreachable` in `models/task.dart`; the pure texts ("on <node>", snapshot line, unknown chip text, worker summary, exclude list parse) in `state/task_logic.dart`; the "on <node>" lines and reason `ui/center/tasks/placed_task_lines.dart`; the unknown chip `task_state_chip.dart`; the Retry button in `tasks_tab.dart` (`retryTask`). Worker settings: model `models/worker.dart` (`WorkerSettings`, `WorkerCaps` from `node.capabilities.worker`), typed calls `workerSettings`, `setWorkerSettings`, `snapshotExclude`, `setSnapshotExclude` in `api/api_client.dart`, providers `workerSettingsProvider`, `snapshotExcludeProvider` in `state/api_providers.dart`; the "Work for other nodes" form `ui/left/worker_settings_form.dart` (in the heavy tasks dialog); the snapshot excludes editor `ui/settings/snapshot_exclude_section.dart` (project settings); the worker pill on the nodes list `ui/settings/nodes_tab.dart`. Tests: `test/placed_task_test.dart`.
- The vault (docs/api.md "Vault"): the model `models/secret.dart` (`VaultSecret`, no value); typed calls `secrets`, `createSecret`, `updateSecret`, `deleteSecret` in `api/api_client.dart`; provider `secretsProvider` (per scope: '' = global, else the project id; refreshed by `secrets.changed` in `ui/home.dart`) in `state/api_providers.dart`; pure rules (name and value checks, masked text, request bodies, the note) `state/secret_logic.dart`; the global list is Settings → Secrets `ui/settings/secrets_tab.dart`, the list for both scopes `ui/settings/secrets_section.dart` (also the project settings' Secrets section), one row `secret_row.dart`, the add and edit dialog `secret_dialog.dart`. Tests: `test/secrets_test.dart`.
- The context ring: `ui/common/context_ring.dart`, `status_dot.dart`.
- Node keys (fingerprint, identity changed, secrets pending, unpair): `ui/settings/nodes_tab.dart` (card, Remove), `sync_status.dart` (peer and secrets lines), `add_node_dialog.dart` (409 key_changed), texts and `peerKeyLines`/`unpairWarning` in `state/sync_logic.dart`.
- A replicated cat (another node owns it): the read-only rules live in `state/replica_logic.dart` (`ownerOffline`, `withOwner`, `replicaNote`); the composer (`composer.dart`), header (`agent_header.dart`), cat menu (`cat_menu.dart`), feed card, boops page, diff pane and Cat Trees replica lines (`ui/settings/sync_status.dart`, `state/sync_logic.dart`).
- A Settings tab: `ui/settings/<name>_tab.dart` (`ui_tab`, `accounts_tab`, `nodes_tab`, `connection_tab`, `storage_tab`, `mcp_servers_tab`); Tool use: `tool_use_tab.dart`. MCP server form and its pure logic: `ui/settings/mcp_server_dialog.dart`, `state/mcp_server_logic.dart`.
- A provider for a plain fetch: `state/api_providers.dart` (memory sync status: `syncStatusProvider`, refetched on `sync.updated`). Memory and shared-table sync lines, "Sync now" and parked changes on Cat Trees: `ui/settings/sync_status.dart`; their pure text and tone rules: `state/sync_logic.dart`. The new-kitten form disables Spawn for a project with no replica: `ui/settings/spawn_screen.dart`. Knowledge logs (paged, live) and manuals: `state/knowledge.dart`, pure helpers (manual names, day grouping, day labels) `state/knowledge_logic.dart`. Transcript: `state/messages.dart`. Canvas: `canvas_state.dart`. Cat-to-cat traffic: `cat_messages.dart`. Drafts: `drafts.dart`. Selected view: `selection.dart`. Settings tab, cat tab and files ref: `ui_state.dart`. Purr read state: `purrs.dart`. Search: `search.dart`. Project row activity dot (pure rule): `project_activity.dart`.
- The right pane's changes (groups, Commit and Merge enable rules, the "Nothing to commit" and empty-state texts): `state/changes_logic.dart`; the model `ChangeSet` in `models/git.dart`; the diff layer is part of `DiffQuery` and `Selection.diffLayer`.
- A write to the backend followed by a refresh: `state/actions.dart` (`patchCatSettings`), otherwise `ref.read(apiProvider)` plus `ref.invalidate`.
- Login wizard: pure step logic `state/login_wizard_logic.dart`, UI `ui/settings/login_wizard.dart`.
- Which providers a WS event refreshes: `ui/home.dart`.
- Balancing suggestions (docs/api.md "Balancing suggestions"): the typed calls `usageSuggestions`, `usageSuggestionsExplain`, `balanceSettings`, `setBalanceSettings` in `api/api_client.dart`; models `models/balance.dart`; providers `balanceExplainProvider` (refetched on `usage.suggestions`) and `balanceSettingsProvider` in `state/api_providers.dart`; pure rules (threshold check, "N suggested moves", who can move, the confirm note) in `state/balance_logic.dart`. The litter-box line: `ui/left/balance_chip.dart`; the list `ui/left/balance_dialog.dart`, one move `ui/left/balance_row.dart` (Move calls `switchAccount` with `keepModel` and a `note`, in `ui/center/chat/account_switch.dart`); the thresholds form `ui/settings/balance_section.dart` (in the Accounts tab).
- A model's fields: `models/<domain>.dart`.
- Left pane's collapsible header is `ui/left/left_section_header.dart` (not the shared `ui/common/section_header.dart`).

## How it fits

`ApiClient` (`api/`) is read by the providers in `state/`. Widgets read them with `ref.watch`, and call mutations through `ref.read(apiProvider)`. Live updates arrive on `/ws/events`: `ui/home.dart` invalidates the matching providers, and `MessagesNotifier` applies message events directly.

## Conventions

- File names are snake_case and name the main class in the file. Aim for under about 250 lines; split by concern.
- One public widget per file. Private helpers stay in the file of their owner.
- Barrels (`models.dart`, `providers.dart`, `widgets.dart`) only re-export their folder. Import the barrel or the file, whichever is clearer.
- Imports are `package:meowstro/...`, never relative.
