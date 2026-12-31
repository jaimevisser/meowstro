# Data model

Source of truth: [`backend/internal/store/migrations/0001_init.sql`](../backend/internal/store/migrations/0001_init.sql). Validated with `sqlite3`.

## Data folder names

Folders carry the names the user sees, not ids, always lowercase (easier in a terminal): `repos/<project>.git`, `work/<project>/<cat>/` (worktrees), `scratch/<project>/<cat>/` (`scratch/_no-project/<cat>/` for cats without a project, e.g. Purrvisors; canvas terminals use `scratch/<project>/terminal-<n>`), and new accounts get `accounts/<provider>-<label>/home` (existing account homes are never renamed: a browser login's keychain credential is tied to the home path). A name is the display name lowercased, spaces turned into `-`, everything outside `[a-z0-9._-]` dropped and repeats collapsed (`dirname.Safe`, e.g. "Gandalf the Grey Tabby" → `gandalf-the-grey-tabby`); a taken name gets `-2`, `-3`, ... (`dirname.Claim`, atomic `mkdir`; the check is case-insensitive because the default macOS filesystem is). The folder is chosen once at creation and is the source of truth afterwards: it is stored in `worktree.path`, `project_replica.repo_path` and, for cats without a worktree, in the agent setting `scratch_dir` (relative to `scratch/`, e.g. `_no-project/whiskers`). Renaming a project or cat does not move its folder. A project's folder name (the `<project>` part of its `repos/<project>.git`) is reused under `work/` and `scratch/`.

`storage.MigrateNames` runs at every start (after the path repair, before any cat starts) and moves folders still at the old id-named locations (`repos/<project-id>.git`, `work/<project-id>/<agent-id>`, `scratch/<agent-id>`) to the new names: it updates the stored paths, runs `git worktree repair` both ways and renames Claude's per-cwd session folders (`<home>/.claude/projects/<mangled cwd>`) so resumed cats keep their history (Copilot and agy sessions are keyed by session id, not cwd). It is idempotent, never overwrites or deletes anything (emptied id folders are removed), and first writes `meowstro.db.pre-names` (`VACUUM INTO`) when there is something to move.

## Principles

- One SQLite file per node, WAL, foreign keys on. Copying the file (plus the `repos/` folder if you want history without upstream) moves a node.
- ULID text IDs, so rows can originate on any node without collisions.
- Blobs (screenshots) in `attachment`, deduplicated by sha256.
- Transcripts are normalized (`message.content` is JSON blocks) so the UI doesn't care whether ACP or Claude produced them.
- `event` is an append-only log driving the live UI stream and audit; the UI reconnects by asking for events after `id > N`.
- `search_index` (FTS5) backs the left-pane search across projects, agents, messages, feed.

## Entities

```
node ─┬─< project_replica >─ project ─┬─< canvas_item >─< canvas_edge
      │                               ├─< agent_project >─ agent (purrvisor: many projects)
      └─< agent >── provider_account  └─< worktree >── agent
agent ─< session ─< message ;  agent ─< feed_item ─< feed_attachment >─ attachment

`session.recap_pending` (migration 0007): set on the session an account switch (`PATCH /agents/{id} {account_id}`) starts; the first turn of that session gets a recap of the earlier sessions' text messages prepended to the prompt (not stored), and the flag is cleared once the provider reports its session.

`agent_project.pos` (migration 0016): the order of a cat's projects; the first of a Purrvisor is its primary project. Backfilled in project id order. A Purrvisor's worktree is a normal `worktree` row (`agent_id` = the Purrvisor, `project_id` = the primary project, branch `purrvisor/...`); after a primary change the old row is set `abandoned` (directory and branch stay) and is made `active` again if that project becomes primary again.

agent ─< cat_message >─ agent   (cat-to-cat messages: from_agent_id, to_agent_id; message.from_agent_id attributes a transcript row to the sending cat)
worktree.base_ref is the spawn-time commit; it is only the fallback base. "Changes to review" are diffed from the merge-base with the project's default branch (see api.md `GET /agents/{id}/changes`), computed on the fly.
provider_account.settings (JSON): provider specific, e.g. the local model account {model, idle_stop_secs}. The local model server's pid file (`<data>/local-model.pid`) is a file, not DB state: it only lets a restarted node kill a server it left behind.
agent ─< cat_message_cc   (supervisor copies: message_id, agent_id; API-only, never delivered)
cat_pair(a_id < b_id, count, paused, feed_id)   (loop guard per pair of peer cats; feed_id = the open "stuck in a loop" Hairball)
agent ─< task ─< task_output   (background terminal tasks)
agent.parent_id → agent (Purrvisor spawn tree)
```

## Tables

Every table of a freshly migrated database (`sqlite_master`), columns in declaration order (`pk` = primary key column). FTS shadow tables are left out.

<!-- BEGIN GENERATED: data-model-tables -->
<!-- Generated from the code by `cd backend && go run ./cmd/gendocs`: edit the code, not this section. -->

| Table | Columns |
|---|---|
| `account_node` | `account_id` text pk, `node_id` text pk, `home_path` text not null, `status` text not null |
| `account_secret` | `account_id` text pk, `node_id` text pk, `env_name` text pk, `ciphertext` blob not null, `updated_at` integer not null |
| `account_usage` | `account_id` text pk, `window` text pk, `used` real not null, `quota` real, `resets_at` integer, `sampled_at` integer not null |
| `agent` | `id` text pk, `name` text not null, `kind` text not null, `avatar_seed` text not null, `project_id` text, `parent_id` text, `node_id` text not null, `account_id` text not null, `status` text not null, `status_text` text not null, `epoch` integer not null, `failover` integer not null, `context` text, `settings` text not null, `created_at` integer not null, `ended_at` integer |
| `agent_project` | `agent_id` text pk, `project_id` text pk, `pos` integer not null |
| `assignment` | `id` text pk, `agent_id` text not null, `seq` integer not null, `goal` text not null, `scope` text not null, `acceptance` text not null, `checks` text not null, `kind` text not null, `base_head` text not null, `state` text not null, `created_at` integer not null, `closed_at` integer, `ack_by` text, `ack_at` integer, `ack_note` text, `reported_summary` text, `reported_at` integer, `reported_head` text, `unverified_reports` integer not null, `escalated_at` integer, `constraints` text not null, `deliverables` text not null, `requirements` text not null, `submission_seq` integer not null, `evidence` text not null |
| `assignment_review` | `assignment_id` text pk, `submission_seq` integer pk, `requirement_id` text pk, `decision` text not null, `by` text not null, `note` text not null, `head` text not null, `at` integer not null, `by_id` text not null |
| `attachment` | `id` text pk, `mime` text not null, `sha256` text not null, `data` blob not null, `created_at` integer not null, `size` integer not null, `blob_state` text not null |
| `backlog_dep` | `item_id` text pk, `depends_on_id` text pk |
| `backlog_item` | `id` text pk, `project_id` text not null, `text` text not null, `intent` text not null, `assignee_agent_id` text, `priority` integer not null, `labels` text not null, `status` text not null, `claimed_by` text, `work_item_id` text, `created_by` text not null, `created_at` integer not null, `claimed_at` integer not null, `done_at` integer not null, `rank` integer not null, `title` text not null |
| `boop` | `id` text pk, `name` text not null, `agent_id` text not null, `source` text not null, `config` text not null, `prompt` text not null, `enabled` integer not null, `next_fire_at` integer not null, `last_fired_at` integer not null, `fire_count` integer not null, `last_error` text not null, `created_at` integer not null |
| `canvas_edge` | `id` text pk, `project_id` text not null, `from_item` text not null, `to_item` text not null, `label` text |
| `canvas_item` | `id` text pk, `project_id` text not null, `type` text not null, `x` real not null, `y` real not null, `w` real not null, `h` real not null, `z` integer not null, `data` text not null, `created_at` integer not null, `updated_at` integer not null |
| `cat_message` | `id` text pk, `from_agent_id` text not null, `to_agent_id` text not null, `kind` text not null, `text` text not null, `reply_to` text, `chat_message_id` text, `created_at` integer not null |
| `cat_message_cc` | `message_id` text pk, `agent_id` text pk |
| `cat_pair` | `a_id` text pk, `b_id` text pk, `count` integer not null, `paused` integer not null, `feed_id` text, `updated_at` integer not null |
| `crdt_clock` | `tbl` text pk, `pk` text pk, `col` text pk, `hlc` text not null |
| `event` | `id` integer pk, `at` integer not null, `agent_id` text, `project_id` text, `type` text not null, `payload` text not null |
| `feed_attachment` | `feed_item_id` text pk, `attachment_id` text pk |
| `feed_item` | `id` text pk, `agent_id` text not null, `kind` text not null, `title` text not null, `body` text, `options` text, `diff_ref` text, `state` text not null, `answer` text, `created_at` integer not null, `resolved_at` integer |
| `git_credential` | `id` text pk, `kind` text not null, `label` text not null, `host` text not null, `username` text not null, `created_at` integer not null |
| `git_credential_secret` | `credential_id` text pk, `node_id` text pk, `ciphertext` blob not null, `updated_at` integer not null |
| `issue_link` | `id` text pk, `project_id` text not null, `provider` text not null, `host` text not null, `repo` text not null, `number` integer not null, `url` text not null, `title` text not null, `backlog_item_id` text, `state` text not null, `remote_updated` text not null, `content_hash` text not null, `gate_actor` text not null, `note` text not null, `created_at` integer not null, `updated_at` integer not null |
| `issue_sync` | `project_id` text pk, `enabled` integer not null, `label` text not null, `state` text not null, `assignee` text not null, `comment_back` integer not null, `etag` text not null, `last_run` integer not null, `last_ok` integer not null, `last_error` text not null, `gate_mode` text not null, `allow_label_only` integer not null, `truncated` integer not null, `writeback_error` text not null |
| `job` | `id` text pk, `origin` text not null, `project_id` text not null, `base_head` text not null, `snapshot` text not null, `dirty` integer not null, `command` text not null, `cwd` text not null, `timeout_secs` integer not null, `state` text not null, `exit_code` integer, `reason` text not null, `unconfirmed` integer not null, `created_at` integer not null, `started_at` integer not null, `ended_at` integer not null |
| `job_output` | `job_id` text pk, `seq` integer pk, `data` blob not null |
| `knowledge_entry` | `id` text pk, `ts` integer not null, `date` text not null, `cat` text not null, `project` text not null, `scope` text not null, `text` text not null, `file` text not null, `line` integer not null |
| `knowledge_fts` (virtual) | `kind`, `ref_id`, `title`, `body` |
| `mcp_server` | `name` text pk, `type` text not null, `command` text not null, `args` text not null, `env` text not null, `url` text not null, `headers` text not null, `description` text not null, `updated_at` integer not null |
| `message` | `id` text pk, `session_id` text not null, `seq` integer not null, `role` text not null, `content` text not null, `created_at` integer not null, `from_agent_id` text, `delivery` text not null, `delivered_at` integer not null |
| `node` | `id` text pk, `name` text not null, `is_self` integer not null, `url` text, `auth_token` text, `capabilities` text not null, `last_seen_at` integer, `created_at` integer not null |
| `node_key` | `node_id` text pk, `ed25519` blob not null, `x25519` blob not null, `sig` blob not null, `pinned_at` integer not null, `reg_sent` integer not null |
| `oplog` | `origin` text pk, `seq` integer pk, `hlc` text not null, `tbl` text not null, `pk` text not null, `op` text not null, `ins` integer not null, `cols` text |
| `oplog_horizon` | `origin` text pk, `seq` integer not null |
| `project` | `id` text pk, `name` text not null, `upstream_kind` text not null, `upstream_url` text, `default_branch` text not null, `context` text, `settings` text not null, `created_at` integer not null, `git_credential_id` text |
| `project_replica` | `project_id` text pk, `node_id` text pk, `repo_path` text not null, `is_origin` integer not null, `synced_at` integer |
| `provider_account` | `id` text pk, `provider` text not null, `protocol` text not null, `label` text not null, `credential_kind` text not null, `command` text not null, `env` text not null, `created_at` integer not null, `settings` text not null |
| `schema_migrations` | `name` text pk, `checksum` text not null, `applied_at` integer not null |
| `search_index` (virtual) | `kind`, `ref_id`, `title`, `body` |
| `secret_envelope` | `kind` text pk, `owner_id` text pk, `env_name` text pk, `recipient_node` text pk, `sender_node` text not null, `version` integer not null, `ciphertext` blob not null, `sig` blob not null, `updated_at` integer not null |
| `secret_version` | `kind` text pk, `owner_id` text pk, `env_name` text pk, `version` integer not null |
| `session` | `id` text pk, `agent_id` text not null, `provider_session_id` text, `started_at` integer not null, `ended_at` integer, `recap_pending` integer not null, `context_tokens` integer not null, `credits_nano` integer not null, `context_window` integer not null |
| `setting` | `key` text pk, `value` text not null |
| `sync_ack` | `peer_id` text pk, `origin` text pk, `seq` integer not null, `at` integer not null |
| `sync_backfill` | `tbl` text pk |
| `sync_cursor` | `origin` text pk, `last_seq` integer not null, `updated_at` integer not null |
| `sync_parked` | `origin` text pk, `seq` integer pk, `tbl` text not null, `pk` text not null, `op` text not null, `error` text not null, `at` integer not null, `rejected` integer not null |
| `sync_peer` | `node_id` text pk, `memory_tip` text not null, `memory_ok_at` integer not null, `attempt_at` integer not null, `last_error` text not null, `updated_at` integer not null, `ops_ok_at` integer not null, `ops_behind` integer not null, `ops_error` text not null, `needs_resync` integer not null |
| `sync_snapshot` | `peer_id` text pk, `origins` text not null, `tbl` text not null, `last_pk` text not null, `rows` integer not null, `started_at` integer not null |
| `sync_state` | `id` integer pk, `origin` text not null, `applying` integer not null, `ms` integer not null, `ctr` integer not null, `seq` integer not null, `schema_hash` text not null, `backfilled` integer not null |
| `task` | `id` text pk, `agent_id` text not null, `worktree_id` text, `name` text not null, `command` text not null, `cwd` text not null, `state` text not null, `exit_code` integer, `wake_on` text not null, `woke_at` integer, `detached` integer not null, `started_at` integer not null, `ended_at` integer, `assignment_id` text, `head_start` text not null, `head_end` text not null, `dirty_start` integer not null, `dirty_end` integer not null, `heavy` integer not null, `queued_at` integer not null, `node_id` text not null, `placement` text not null, `snapshot` text not null, `base_head` text not null, `snapshot_dirty` integer not null, `remote_seq` integer not null, `reason` text not null, `retry_of` text not null |
| `task_output` | `task_id` text pk, `seq` integer pk, `data` blob not null |
| `turn_usage` | `id` text pk, `agent_id` text not null, `session_id` text not null, `ts` integer not null, `input` integer not null, `output` integer not null, `cache_read` integer not null, `cache_write` integer not null, `model` text not null, `credits` real |
| `vault_access` | `id` text pk, `secret_id` text, `name` text not null, `project_id` text, `agent_id` text not null, `agent_name` text not null, `reason` text not null, `outcome` text not null, `asked` integer not null, `why` text not null, `at` integer not null |
| `vault_secret` | `id` text pk, `project_id` text, `name` text not null, `description` text not null, `expose` integer not null, `created_at` integer not null, `updated_at` integer not null, `mode` text not null, `kittens` integer not null |
| `vault_secret_value` | `secret_id` text pk, `node_id` text pk, `ciphertext` blob not null, `updated_at` integer not null |
| `work_item` | `id` text pk, `agent_id` text not null, `seq` integer not null, `text` text not null, `intent` text not null, `state` text not null, `source_ref` text not null, `blocked_reason` text not null, `assignment_id` text, `receipt` text, `created_at` integer not null, `started_at` integer not null, `dispatched_at` integer not null, `completed_at` integer not null |
| `work_queue` | `agent_id` text pk, `paused` integer not null, `hold` integer not null |
| `worktree` | `id` text pk, `project_id` text not null, `agent_id` text, `node_id` text not null, `path` text not null, `branch` text not null, `base_ref` text not null, `state` text not null, `created_at` integer not null |
<!-- END GENERATED -->

## Not in SQLite

Worktrees and repos are stored as absolute paths in the DB and git links them to each other by absolute path too. They live at `<data>/repos/<project>.git` and `<data>/work/<project>/<cat>` (folder names are the project and cat names, see below); `storage.Repair` (run at every `serve` start, or `meowstro repair`) re-points any stored path (keeping the `<project>.git` / `<project>/<cat>` names it holds) that differs when that location exists under the current data dir, then runs `git worktree repair`. Account homes live in the state dir and are not repaired.

Git object stores (`repos/*.git`, worktrees), account home directories (provider credentials), and the node's own TLS/identity key. Config that must exist before the DB opens (data dir, listen address) lives in a small TOML/flag set.

## Memory repo and its search index

The memory repo `<data>/memory/` (its own git repo, `git init` at node start, local commits only for now) is content and the source of truth, not SQLite:

```
manuals/README.md            index (hand-written; seeded only when manuals/ is empty)
manuals/<name>.md            first line = "Use when..." description
general/log/YYYY-MM-DD-<cat>.md
projects/<lowercase project dir name>/log/YYYY-MM-DD-<cat>.md
```

Log files are append-only, one entry per line `HH:MM > [Cat] text` (text <= 400 chars), one file per day and cat so two nodes never edit the same file (sync-friendly). Manuals are whole files. The cat part of the file name is the lowercase cat folder name. No migration is needed for the files. SQLite holds only the search index (migration `0017_knowledge.sql`): `knowledge_entry(id, ts, date, cat, project, scope, text, file, line)` (one row per log line; `project` is the project folder name, the API maps it to the project id) with indexes for paging, and `knowledge_fts` (FTS5 `kind` log\|manual, `ref_id`, `title`, `body`) for full-text search. Both are rebuilt from the files at node start (full rescan) and updated on every write; dropping them loses nothing. Writes to the repo are serialised by the node, and its commits (debounced, one per batch, authored by the node as `Meowstro`, message `log: <cat>` / `manual: <name>`) are local only.

## mcp_server

User-defined MCP servers (migration 0014), node-local: `name` (PK, lowercase `[a-z0-9_-]`), `type` (`stdio`|`http`), `command`, `args` (JSON array), `env` (JSON object), `url`, `headers` (JSON object), `description`, `updated_at` (unix ms). `env` and `headers` hold secrets: stored in the DB like account tokens' siblings, never returned unmasked except by `GET /mcp-servers/{name}?reveal=true`, never logged. Which cat uses which server is `settings.mcp_servers` (a JSON array of names) on the agent or the project, not a table. Merged into the provider's MCP config next to `meowstro` ([api.md](api.md)).

## vault_secret

Credential vault (migration 0033): `vault_secret(id (derived: 26 Crockford-base32 chars of sha256(`vault_secret\0<project_id or ''>\0<name>`), not random), project_id NULL=global → project ON DELETE CASCADE, name `^[A-Z][A-Z0-9_]*$`, description, expose, created_at, updated_at)` with a unique index on `(COALESCE(project_id,''), name)`. The name never changes; because the id follows from (scope, name), two nodes creating the same name concurrently produce the same row and merge by LWW, so the index cannot reject a synced op. Shared, per-column LWW in the oplog (no secret in it). The value is **not** here: `vault_secret_value(secret_id, node_id, ciphertext, updated_at)` holds it sealed per node with `node.key`, exactly like `git_credential_secret` (not synced; cascades with the secret). Other nodes receive the value only as a `secret_envelope` of kind `vault_secret` (owner = secret id) sealed to their key; `secret_version` tracks it. Values are never returned, logged or indexed (api.md "Vault"). Migration 0035 adds `mode` (`on_demand` \| `ask` \| `auto`; column default `on_demand`, so every existing secret becomes on-demand too: the vault had never shipped with injection, so no cat relied on `$NAME`) and `kittens` (1; 0 = agent-kind cats are refused), both shared per-column LWW like the other columns (an older peer ignores them). `vault_access(id, secret_id (NULL when the name matched nothing; no FK, so a deleted secret's history stays until pruned), name, project_id, agent_id, agent_name, reason, outcome granted|denied, asked, why (unknown, scope, not_exposed, kittens, no_value, refused, timeout, abandoned, changed), at)` is the node-local access log of on-demand fetches (not synced: the log belongs to the node the cat fetched on; at most 200 rows per secret, older ones pruned on insert). It never holds a value.

## git_credential

Repo credentials (migration 0015), `git_credential`: `id` (ULID), `kind` (`github`|`gitlab`), `label`, `host`, `username` (from the host's API when added), `created_at`. The personal access token is not in this table: `git_credential_secret(credential_id, node_id, ciphertext, updated_at)` holds it sealed per node exactly like `account_secret` (same `seal`/`open`, wrapped to the node key), so a node without the secret cannot use the credential. `project.git_credential_id` (nullable, `ON DELETE SET NULL`) is the explicit choice; when null the credential is auto-matched by host or the ambient `gh` login is used (api.md "Credential resolution"). Tokens are never returned, logged or put in git config/URLs.

## turn_usage

Token accounting per turn, no content: `id` (ULID), `agent_id` (FK, cascades), `session_id`, `ts` (unix ms), `input`, `output`, `cache_read`, `cache_write`, `model`, `credits` (REAL, NULL = not reported or unknown; Copilot only, from migration `0012_turn_credits`); index `(agent_id, ts)`. One row per turn, summed over the turn's model calls; providers that report no usage write nothing. Each recorded turn also appends a transcript `message` with role `usage` (one block `{type:"usage", input, output, cache_read, cache_write, context, model, credits?}`, `context` = the context size after the turn), published as `message.created`; none when the provider reported nothing. Role `usage` is display-only: never sent to providers, not indexed for search, not part of recaps, `/pin` or cat-to-cat delivery. Rows older than 90 days are pruned at startup and daily. `session.context_tokens` (same migration, `0010_turn_usage`) holds the last model call's total input (input+cache_read+cache_write) of that session; a new session starts at 0. A turn that reports no context (0, e.g. Claude's `/compact`) leaves the session's value unchanged. `agent.context_tokens` in the API is the latest session's value, `tokens_total` the sum over `turn_usage`, `weighted_tokens` the cost-weighted sum (`input + 5·output + 0.1·cache_read + 1.25·cache_write`, rounded), `credits_total` the sum of `turn_usage.credits` (omitted when all NULL). `session.context_window` (migration `0013_context_window`, 0 = unknown) is the model's context window as the provider reported it (Copilot `maxPromptTokens`); a turn that reports none leaves it unchanged; `agent.context_window` is the latest session's value. `session.credits_nano` is the last cumulative Copilot `totalNanoAiu` seen in that session, the baseline for the next turn's delta.

## message delivery (migration `0036_message_delivery`)

Two node-local columns on `message` (not in the sync column list, so replicas keep the defaults): `delivery` (`''` = not tracked: every older row and every message that is not a cat message; `queued`, `turn`, `mid_turn`, `dropped`) and `delivered_at` (unix ms, 0 while queued or untracked). A cat message's transcript row is written with `queued` when it is sent and moved once, by a compare-and-set on `delivery='queued'`, when the turn loop starts a turn with it (`turn`), when it rides on a Meowstro tool result inside a running turn (`mid_turn`), or when the in-memory queue is cancelled (`dropped`). At node start every row still `queued` becomes `dropped` (the in-memory queue did not survive). A cat message for a cat that does not run on this node stays untracked. See api.md "Cat message delivery".

## Project deletion

`DELETE /projects/{id}` (api.md) runs `store.DB.DeleteProject` in one transaction. Every table with a `project_id` column is cleaned, except `event`, which keeps `project_id` as an audit reference. A store test checks that no such table keeps a row for the project and that `PRAGMA foreign_key_check` is clean afterwards.

- Removed: `canvas_item`, `canvas_edge`, `worktree` rows (after the tasks that reference them), `project_replica`, `agent_project` rows, the `search_index` entry, the `project` row.
- Cats working in the project (`agent.project_id`): their `task` rows, `session` and `message` rows (transcripts), `cat_message` rows to or from them, `cat_pair`, `boop` rows; their open `feed_item`s are dismissed. The agent rows stay (archived, `ended_at` set by the core), with `project_id` set to NULL. `turn_usage` stays (token accounting, no content).
- Cats that only have the project in `agent_project` just lose it.
- Not removed: `attachment` (blobs are shared by sha256), `event` rows.
- Folders on this node (core, outside the DB): `repos/<project>.git` (from the stored replica path), `work/<project>/` and `scratch/<project>/` (cat scratch folders and canvas terminals). Only paths strictly inside those roots are removed.

## Migrations

Files in `backend/internal/store/migrations/`, tracked by **name** in `schema_migrations(name TEXT PRIMARY KEY, checksum TEXT NOT NULL, applied_at INTEGER NOT NULL)` (`checksum` = sha256 hex of the file). The migrator (`store/migrate.go`) creates that table itself; it is not a numbered migration. Node-local, not synced (`syncNotSynced`).

- **Naming:** new migrations are `YYYYMMDDHHMM_slug.sql` (UTC time of writing, lowercase `[a-z0-9_]` slug), so two branches never pick the same name. `0001`..`0036` keep their 4-digit names and sort before the dated ones; that set is frozen (`TestMigrationNames` fails on a new 4-digit file, a duplicate prefix or an invalid date).
- **Apply:** every file whose name is not recorded, in name order, each in its own transaction together with its `schema_migrations` row. A migration from a branch merged later applies even if a newer-named one already ran, so a migration must not depend on a sibling branch's migration it does not sort after.
- **Never edit an applied migration:** a recorded migration whose checksum no longer matches its file stops startup with an error naming the file. A recorded name without a file (a database opened by an older or other build) is logged as a warning.
- **Carry-over:** a database from the positional migrator (before schema_migrations) has `schema_migrations` missing or empty and `PRAGMA user_version = N > 0`; the first N files are then recorded as applied, with their current checksums, in one transaction, without running them. N larger than the number of 4-digit files is refused (that database came from a newer build).
- `PRAGMA user_version` is still kept equal to the number of applied migrations, so older tools and notes that read it see a sensible value; it is consulted only for the carry-over.

## boop

Automation that activates (pokes) an agent. `id`, `name`, `agent_id` (FK, cascades), `source` (`schedule`, `node_start`, `cat_context`, `cat_idle`, `project_idle` or `queue_drained`; free text, no migration needed), `config` (JSON, source-specific; `{}` for `node_start`, whose `next_fire_at` stays 0 and which fires once per node start; `{agent, tokens?, once}` for `cat_context` / `cat_idle` / `queue_drained`, `agent` = id of the watched cat, `{project, once}` for `project_idle`, `once` default true, `next_fire_at` 0; the armed/tripped state is kept in memory only: after a node restart a boop that already fired is not fired again until the condition has been false once), `prompt`, `enabled`, `next_fire_at`, `last_fired_at`, `fire_count`, `last_error`, `created_at`. Added in migration `0003_boop`.

Wake-ups are one-time boops: migration 0009 converted pending `wakeup` rows into once-boops (name "Wake-up", prompt = the note) and dropped the `wakeup` table. A one-time boop (schedule `kind: once`) is deleted after it fired successfully (a failed one stays with `last_error`); a manual fire does not delete it. `cat_context` / `cat_idle` boops with `once` (default) are deleted the same way; when the watched cat is archived the boop is deleted (a `cat_idle` one fires a last time first).

## Work queue

Migration `0028_work_queue`. Node-local (not synced; a Purrvisor's queue runs on its node). `work_item(id, agent_id FK cascade = owning Purrvisor, seq, text, intent do|investigate|discuss|review|note, state queued|active|waiting|saved|done|cancelled, source_ref JSON (object; `{kind, id}` plus optional `agent_id`, `seq`, `quote`, `quote_truncated`, see api.md; stored as given, no schema), blocked_reason, assignment_id (nullable, no FK: completion is gated by that assignment's requirements while it is active), receipt JSON NULL {outcome, commits, verification, decisions, conversation}, created_at, started_at, dispatched_at, completed_at)`. A partial unique index `ON work_item(agent_id) WHERE state='active'` allows one active item per Purrvisor. `seq` orders open items ascending (`next`/`now` take MIN-1, `queue`/`later` MAX+1, reorder renumbers 1..n). Notes and `saved` items never dispatch. `dispatched_at` is set when a turn starts on the dispatch message (0 on an active item = `dispatch_pending`: a node start or `POST /work/{id}/redeliver` re-delivers it; it is never set merely because the message was queued in memory). **Guarantee:** before the claim a lost message is re-delivered (at-least-once); the claim is atomic and precedes the provider call, so after it delivery is at-most-once: a crash between the claim and the provider receiving the prompt loses that dispatch (the item stays active, `dispatch_pending` false; the Purrvisor or user must nudge it). Exactly-once provider delivery is not claimed. Only an `active` item can be completed. `work_queue(agent_id PK FK cascade, paused, hold)` holds "pause after current" (`paused`, user) and, from migration `0029_work_hold`, the cancel `hold` (set when the active item is cancelled; cleared by work_next, resume or an explicit `now` dispatch; durable so a restart or a new item cannot start the queue). `queue_drained` trip flags are in memory only like the other watch boops; the boop is edge-triggered by completions, so a restart cannot fire it.

## Shared backlog

Migration `0031_work_backlog`. Node-local (not synced). `backlog_item(id, project_id FK cascade, text, intent do|investigate|discuss|review, assignee_agent_id (no FK; NULL = Anyone. An archived or deleted assignee leaves the id in place so the item is never silently widened to Anyone: reassign it with PATCH), priority INTEGER (higher first), labels JSON [string], status open|claimed|done|cancelled, claimed_by (agent id), work_item_id (the personal queue item made by the claim, no FK), created_by, created_at, claimed_at, done_at)` and `backlog_dep(item_id FK cascade, depends_on_id FK cascade, PK both, CHECK item_id<>depends_on_id)`. Blocked is derived (an unmet dependency = a dep whose item is not `done`), never stored. A claim is one transaction: conditional `UPDATE backlog_item SET status='claimed' ... WHERE id=? AND status='open'` + the `work_item` insert; the loser of a race updates zero rows. Triggers on `work_item` keep the two in step: state -> `done` marks the backlog item done; state -> `cancelled` or row deletion (also the cascade of a removed Purrvisor) reopens it (`status='open'`, `claimed_by`/`work_item_id` cleared, `claimed_at=0`); an `agent_id` change (transfer) updates `claimed_by`. `work_item` itself is unchanged (the link lives on `backlog_item.work_item_id`; the work item JSON's `backlog_id` is read through it). A release (`POST /backlog/{id}/release`) cancels the work item in the same transaction without touching `work_queue.hold`, and the cancel trigger reopens the item. Migration `202612311000_backlog_rank` adds `rank INTEGER NOT NULL DEFAULT 0`: the board order within one priority (`ORDER BY priority DESC, rank, created_at, id`); `POST /backlog/{id}/move` renumbers the ranks of the target's priority tier in one transaction. Migration `202612311200_backlog_title` adds `title TEXT NOT NULL DEFAULT ''` (one line, at most 200 characters, validated by core) and backfills existing rows with the first non-blank line of `text`, trimmed, at most 80 characters (`text` unchanged).

## Issue sync

Migration `0034_issue_sync`. Node-local (not synced; the poller runs on the node that owns the project). `issue_sync(project_id PK FK cascade, enabled, label default 'meowstro', state 'open', assignee, comment_back, etag, last_run, last_ok, last_error, gate_mode triage|label_only|unverified, allow_label_only, truncated, writeback_error)`: configuration and last-run state, never a token. `issue_link(id, project_id FK cascade, provider github|gitlab, host, repo, number, url, title, backlog_item_id FK set null, state imported|skipped|closed, remote_updated, content_hash, gate_actor, note, created_at, updated_at, UNIQUE(project_id, provider, host, repo, number))`: the dedupe key and the link from an issue to its backlog item (`skipped` = the label was not set by a triager; it is looked at again only when the issue changes). The item itself is an ordinary `backlog_item`; `BacklogItem.issue` is derived from the link.

## Assignments and check binding

**Stage W2 (migration `0024_assignments`).** `assignment(id PK, agent_id FK cascade, seq, goal, scope, acceptance, checks JSON [{label, command}], kind code|review|research, base_head, state active|closed, created_at, closed_at, ack_by, ack_at, ack_note, reported_summary, reported_at, reported_head (the cat's last report_done on it; NULL = none; head `""` unless the tree was clean), UNIQUE(agent_id, seq))` with a partial unique index `WHERE state='active'` so a cat has at most one active assignment. `task` gains `assignment_id` (NULL = historical, informational only), `head_start`, `head_end` (`""` = git unknown), `dirty_start`, `dirty_end` (uncommitted file counts), captured when the task starts and when it ends. Verification is derived on read (api.md `GET /agents/{id}/verification`), never stored. A new assignment is opened before the message that carries it is delivered and undone (the previous one active again) if delivery fails. A turn binds its runs and report to the assignment active when it started; between turns they bind to the active one.

**Stage G2 (migration `0027_general_delegation_g2`, builds on `0026_general_delegation`).** `assignment` gains `evidence` (JSON `[{kind file|link|commit|note, ref, note}]`, the references the last `report_done` claimed; overwritten by each report, so it belongs to the current submission and is never verified). `assignment_review` gains `by_id` (the authenticated agent id of a peer reviewer; `''` for a supervisor or the user). Requirement types `evidence`, `peer_review` (`params.reviewer` = agent id) and `human_signoff` live in `assignment.requirements` JSON; completion stays derived on read, never stored. Reviews keep their primary key `(assignment_id, submission_seq, requirement_id)`, so a decision is per submission.

**Stage W3 (migration `0025_assignment_escalation`).** `assignment` gains `unverified_reports` (consecutive `report_done`s that left a code assignment with declared checks unverified; reset by a verified one) and `escalated_at` (when the supervising Purrvisor was told to step in; NULL = not yet, set once). Failed-run streaks are derived from the bound tasks, not stored.

## Task queue (migration `0030_task_queue`)
`task` gains `heavy` (0/1) and `queued_at` (unix ms, 0 = never queued). State `queued` is a row with no process; it becomes `running` (and `started_at` is reset) when a heavy slot frees. Cancelled queued tasks end `killed` with no exit code. The slot limit is the node-local `setting` key `task_limits` (`{"heavy_slots": n}`), never synced. The queue itself is in memory: after a restart queued rows are marked `failed` like running ones.

## Task placement (migration `0032_task_placement`)
`task` gains `node_id` (worker node of a placed task, `''` = local), `placement` (`local`|`pinned`), `snapshot` (snapshot commit sha, `''` = not yet / not placed), `base_head`, `snapshot_dirty`, `remote_seq` (last job output chunk mirrored), `reason` (display only) and `retry_of` (the task this one replaces; a unique partial index `task_retry_of` on `retry_of<>''` gives a task at most one replacement, written in one transaction with it: the durable retry guard). State `unknown` is added; a placed task is a `running` row with no process until it ends, and a node restart re-attaches to it (`RemoteTasks`) instead of marking it `failed`: no snapshot recorded = never submitted = `failed` (except a retry replacement, whose dispatch resumes). New node-local tables (worker side, never synced): `job(id = origin task id, origin node, project_id, base_head, snapshot, dirty, command, cwd, timeout_secs, state queued|running|exited|cancelled|lost, exit_code, reason, unconfirmed (lost at a worker restart while running: the process may still run), created_at, started_at, ended_at)` and `job_output(job_id FK cascade, seq, data)`. Worker opt-in is the node-local `setting` key `worker` (`{enabled, projects}`; `heavy_slots` there is an alias of `task_limits`), the per-project extra excludes the key `snapshot_exclude.<project id>`. Job bundles and workspaces live under `<data>/jobs/` and are deleted when a job ends or at the next start.

## Tool-use stats

No new table. `GET /stats/tools` (api.md) aggregates `message` rows with `role = 'tool_call'` (tool name in `content[0].name`, `mcp__meowstro__` prefix stripped) joined to `session` for the agent. Each call is paired with the first `tool_result` after it in the same session: the stored blocks carry no tool id, and `message.seq` is per agent, not per session. Migration `0011_tool_stats_index` adds `message(role, created_at)` so the time window is a range scan. Stored results are truncated at 8000 chars when written, so the reported result sizes are capped there too.


## sync_peer

Memory-repo sync state per peer (migration `0018_sync_peer`; stage 1 of [sync.md](sync.md)): `node_id` (PK, no FK so the row survives a peer being re-paired), `memory_tip` (peer HEAD last merged, also kept as git ref `refs/peers/<node_id>` in the memory repo), `memory_ok_at` (unix ms, 0 = never), `attempt_at`, `last_error` (`''` = none), `updated_at`. Migration `0019_oplog` adds `ops_ok_at`, `ops_behind`, `ops_error`, `needs_resync`. Rows are deleted with the node (`DELETE /nodes/{id}`).

Memory log files written from migration 0018's release on are named `<date>-<cat>-<node6>.md` (`node6` = last 6 chars of the writing node's id, lowercased) so two nodes never write the same file; older `<date>-<cat>.md` files stay valid and are only appended to by the node that wrote them. The repo carries a `.gitattributes` (`*/log/*.md merge=union`) as a safety net for legacy same-named files.


## oplog and clocks (shared-table sync)

Migration `0019_oplog`; stage 2 of [sync.md](sync.md). Every write to a synced table is captured by SQLite triggers (generated in Go at startup, regenerated when the registry hash changes) so all write paths and FK cascades are covered.

- `sync_state` (one row): `origin` (this node's id), `applying` (1 while remote ops are applied; silences the triggers), `ms`/`ctr` (hybrid logical clock state: last wall ms and counter), `seq` (last local op sequence), `schema_hash`, `backfilled`. HLC text = `<ms %013d>-<ctr %04d>-<origin>`.
- `oplog(origin, seq, hlc, tbl, pk, op, ins, cols)` PK `(origin, seq)`: local ops and received remote ops (kept so a node relays what it received). `cols` is JSON.
- `crdt_clock(tbl, pk, col, hlc)`: the hlc of the winning value of each column; special cols `_born` (last full insert) and `_deleted` (tombstone). A column applies iff its op hlc is greater than the stored one.
- `sync_cursor(origin, last_seq)`: last op of that origin applied here. Per origin, not per peer: an origin's seqs are contiguous, so any peer serving that origin continues it.
- `sync_ack(peer_id, origin, seq, at)`: what a peer said it has (`after` of its `/mesh/ops` calls); the compaction horizon.
- `sync_parked(origin, seq, tbl, pk, op, error, at)`: ops that failed to apply (FK parent missing, unique clash); retried each round.

**Stage 3 (migration `0020_sync_owned`).** Owned tables sync in *pointer mode*: the trigger writes `(tbl, pk)` with `cols NULL` and deletes the older op of the same row (an index `oplog_row(origin, tbl, pk)` supports it); there are no `crdt_clock` rows for them. Owned: `agent` (owner = `node_id`), `agent_project`, `session`, `message`, `turn_usage`, `cat_message`, `cat_message_cc`, `cat_pair`, `feed_item`, `feed_attachment`, `boop` (owner = the agent's node), `worktree` and `project_replica` (owner = their `node_id`; `path`/`repo_path` are not sent), `attachment` (the origin). Composite keys travel as `a/b`. New tables/columns: `sync_backfill(tbl)` (registry tables already backfilled; a restart backfills only new ones), `oplog_horizon(origin, seq)` (newest compacted seq per origin; `/mesh/cursors.min_seq` = it + 1), `sync_parked.rejected`, `attachment.size` (set by a trigger on insert) and `attachment.blob_state` (`local|remote`; a replicated row is `remote` with empty `data` until `FillBlob` verifies the sha256). `provider_account` joined the shared (LWW) tables **without `env`** (free-form, may hold a secret: it stays node-local, so `MEOWSTRO_QUOTA_*` does not sync either). `project.upstream_url` is sent without `user:token@` userinfo and without a `?query` (stripped again on receive), so a credentialed URL never leaves the node; the owning node keeps the original. `node` rows are never synced: a receiver creates a stub (`name = "node <id8>"`, no URL, no token) for every node id an owned row points at, so the foreign keys hold; pairing the real node later overwrites it.

**Stage 4b (migrations `0022_node_key`, `0023_secret_envelope`).** `node_key(node_id PK, ed25519, x25519, sig, pinned_at, reg_sent)`: the pinned identity of a paired peer (not synced; deleted with the node). `secret_version(kind, owner_id, env_name, version)`: monotonic version (ms) of each secret held here, bumped on write; `secret_envelope(kind, owner_id, env_name, recipient_node, sender_node, version, ciphertext, sig, updated_at)`: cached envelopes sealed to a peer (ciphertext only, pruned when a node is unpaired). Neither is synced. `mcp_server` is now a shared table (per-column LWW) without `env`/`headers`.

**Stage 4a (migration `0021_sync_snapshot`).** `sync_snapshot(peer_id PK, origins, tbl, last_pk, rows, started_at)`: one row while a snapshot of that peer runs (`origins` = JSON `{origin: max_seq}` recorded before the scan, the cursors move there at the end; `tbl`/`last_pk` = the resume point). Deleted when the snapshot completes.

Synced (stage 2): `project`, `canvas_item`, `canvas_edge`, `git_credential` (never `git_credential_secret`), `vault_secret` (never `vault_secret_value`), and `setting` rows with the keys `general_context`, `attribution_email`, `agent_defaults`, `toy_defaults` (a received op for any other setting key is ignored). Everything else is not in the oplog: `account_node`, `account_usage`, `task*`, secrets (`account_secret`, `git_credential_secret`, `mcp_server`) and node-local state (`node`, `sync_*`, `event`, `knowledge_*`). A test fails when a table or column is neither registered nor listed as excluded. Compaction: own ops older than 7 days that every active peer (seen in the last 30 days) acknowledged; received ops older than 30 days; never when no peer is paired.

**General delegation, stage G1 (migration `0026_general_delegation`).** `assignment` gains `constraints`, `deliverables` (JSON `[string]`), `requirements` (JSON `[{id, type, label, params}]`; `[]` = the defaults of the kind, derived on read) and `submission_seq` (report_dones on it; each `report_done` increments). New `assignment_review(assignment_id FK cascade, submission_seq, requirement_id, decision approve|return, by, note, head, at, PK(assignment_id, submission_seq, requirement_id))`: an explicit decision on one requirement of one submission, `head` the clean HEAD submitted (`''` = none). Node-local like `assignment`. A `return` row closes its whole submission: inside the writing transaction the store refuses any other decision for any requirement of the same `(assignment, submission)`; an identical repeat returns the recorded row and reports `changed=false` (the cat is told of a return only when the transaction changed something). Completion is derived on read (api.md, General delegation), never stored. `kind` also admits `general`.
