# Work queue API for the frontend (slice 2)

Contract: [api.md](../api.md) "Work queue", [data-model.md](../data-model.md) "Work queue". What the UI needs:

- Queue of a Purrvisor: `GET /agents/{id}/work` → `{agent_id, paused, hold, items[], finished[]}`. `items` = open (`active` first, then queued/waiting/saved by position), `finished` = last 20 done/cancelled. `paused` = user's "pause after current"; **`hold`** (new) = the active item was cancelled and nothing starts until Next or Resume (show it like a pause: "held after cancel" + a Next / Resume button).
- SSE `work.updated` (agent id on the event) carries the same queue JSON: replace the cached queue.
- Item: `{id, agent_id, seq, text, intent do|investigate|discuss|review|note, state queued|active|waiting|saved|done|cancelled, source_ref {kind,id}, blocked_reason, assignment_id?, receipt?, created_at, started_at, dispatched_at, dispatch_pending (new), completed_at}`. `dispatch_pending` = active item whose dispatch message has not started a turn (show "not delivered yet" + `POST /work/{id}/redeliver`).
- Capture: `POST /agents/{id}/work {text, intent?, mode?: now|next|queue|later, source_ref?}`. `now` and `next` both put the item at the front and **never touch the active item**; "Send now" in the UI is ordinary chat, not a queue operation. Notes are always `saved`.
- Edit/move: `PATCH /work/{id}`, `DELETE /work/{id}`, `POST /agents/{id}/work/reorder {ids}`, `POST /work/{id}/transfer {agent_id}`. Cancelling the active item (`PATCH state:cancelled`) sets `hold`.
- Control: `.../work/pause`, `.../work/resume` (also lifts `hold`), `POST /agents/{id}/work/next` (user override: starts the next item even when paused/held).
- Completion: `POST /work/{id}/complete {receipt?}` → `{item, changed}`. Only the **active** item completes (`400` for queued/waiting/saved: a waiting item first goes back with `PATCH state:queued`). `400` with a reason when the linked assignment is unmet, superseded or unreadable (show it). `POST /work/{id}/block {reason}`.
- New boop sources `project_idle` `{project, once?}` and `queue_drained` `{agent, once?}` in the boop editor (api.md "Boops").
- Only Purrvisors have queues (`400` otherwise); a replica Purrvisor answers `409 replica` on writes.
