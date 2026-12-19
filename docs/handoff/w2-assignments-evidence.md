# W2: structured assignments and bound evidence (design, backend -> frontend)

Status: design for review (Miso). Backend builds first, then UI (Pixel). Delete this note when handled.

## Model
- **Assignment** (new table, migration 0024): `id` ULID, `agent_id`, `seq` (per agent, 1..n), `goal`, `scope` (text), `acceptance` (text), `checks` (JSON array of `{label, command}`; may be empty), `kind` (`code` | `review` | `research`; default `code`), `base_head` (HEAD observed when assigned, ""), `state` (`active` | `closed`), `created_at`, `closed_at`. Plain-text tasks still work: they create an assignment with `goal` = the text, other fields empty, `checks` empty.
- Created by `spawn_agent` (new optional `assignment` object; `task` stays and is the goal when absent) and by `message_agent` with kind `prompt` plus optional `assignment` (reused kitten: closes the previous active assignment, opens the next). Persisted; never edited in place.
- **Check run binding**: `task` rows gain `assignment_id` and `revision` (HEAD id plus `dirty` flag and a hash of `git status --porcelain` + `git diff` digest) captured when the task starts and again when it ends. Historical tasks (NULL assignment) stay informational only.
- **Verification** (computed, not stored as a verdict; derived on read from assignment + current revision + bound tasks): `state` = `verified` only if, for the active assignment, EVERY declared check has a task bound to that assignment whose start and end revision both equal the agent's current revision, which is clean, and exit 0. Otherwise `unverified` with `reasons` (missing / failed / stale / interrupted / dirty / no-checks-declared). An assignment with no declared checks is never `verified` for kind `code`; kind `review`/`research` can be `reviewed` by the supervisor's explicit acknowledgement (`POST /agents/{id}/assignments/{aid}/ack`, with note), recorded as such, never `verified`.
- Verification is separate from agent status/approvals: no gate changes.

## Surfaces
- REST (additive, `docs/api.md`): `GET /agents/{id}/assignments`, `GET /agents/{id}/verification` (active assignment, per-check status, reported-vs-verified), assignment objects embedded read-only in agent detail. Events: `assignment.updated`.
- MCP: `list_agents`/`report_done`/supervisor delivery show `reported` and `verification {state, reasons, checks[]}` side by side; `get_diff` unchanged. Compact output (tool-list budget).
- UI (Pixel): agent detail shows the assignment, and a "reported" vs "verified" chip with reasons; list shows an "unverified" dot only when a report is outstanding. Update `docs/ui/storyboard.md` + prototype.

## Tests
Reused kitten pass on A then edit B -> unverified; dirty tree at same HEAD; interrupted check; failed check; stale (HEAD moved after check); research with zero files; plain-task spawn still works; historical task never verifies; assignment survives restart.

## Open tradeoffs (flagged to Miso)
1. Revision = HEAD + dirty digest costs a few git calls per check start/end (cheap); alternative is HEAD only, which misses same-HEAD edits (rejected).
2. Checks are declared by the supervisor; a kitten cannot add its own passing check to verify itself.
3. Existing kittens' running tasks have no binding until restarted with an assignment.

## Approved amendments (Miso) — these override the text above
1. Revision = clean HEAD only: record HEAD + dirty flag at start, end and read; no dirty digest. Dirty or unknown git/HEAD never verifies (fail closed). A check binds to the exact supervisor-declared command AND normalized cwd (default: worktree root). The latest matching attempt wins: pass then later fail/interrupted/running = unverified. Legacy tasks: informational only.
2. The active assignment is replaced only by an explicit new assignment (reused kitten); normal follow-up prompts, answers, /compact and /new do not. Persist the assignment before delivery. Old in-flight work or a late report must not attach to the new assignment B. Reported state binds to assignment + revision, not to agent status.
3. Review/research: explicit supervisor acknowledgement only; record who/when, show it, never 'verified'. The supervisor must be able to acknowledge via MCP and the UI.
4. `list_agents` stays cheap (state + reasons summary only); per-check detail on demand (`GET .../verification`, an MCP call).
5. Test transitions and restart persistence.
6. D2 note: the default task name is derived from the command, so use the task ID, not the name, in evidence text.
