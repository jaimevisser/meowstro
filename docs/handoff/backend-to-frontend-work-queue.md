# Work queue API for the frontend (slice 2)

Backend slice 1 is in; contract in [api.md](../api.md) "Work queue" and [data-model.md](../data-model.md) "Work queue". Summary of what the UI needs:

- Queue of a Purrvisor: `GET /agents/{id}/work` → `{agent_id, paused, items[], finished[]}`. `items` = open (`active` first, then queued/waiting/saved by position), `finished` = last 20 done/cancelled.
- SSE `work.updated` (agent id on the event) carries the same queue JSON: replace the cached queue, no re-fetch needed.
- Item: `{id, agent_id, seq, text, intent do|investigate|discuss|review|note, state queued|active|waiting|saved|done|cancelled, source_ref {kind,id}, blocked_reason, assignment_id?, receipt? {outcome, commits[], verification, decisions[], conversation}, created_at, started_at, completed_at}`.
- Capture: `POST /agents/{id}/work {text, intent?, mode?: now|next|queue|later, source_ref?}` (notes are always `saved`, never run).
- Edit/move: `PATCH /work/{id}`, `DELETE /work/{id}`, `POST /agents/{id}/work/reorder {ids}`, `POST /work/{id}/transfer {agent_id}`.
- Control: `.../work/pause`, `.../work/resume` ("pause after current"), `POST /agents/{id}/work/next` (start the next item by hand, e.g. after cancelling the active one: cancelling never advances).
- User completion: `POST /work/{id}/complete {receipt?}` → `{item, changed}`; `400` with a reason when the linked assignment is unmet (show it). `POST /work/{id}/block {reason}`.
- New boop sources `project_idle` `{project, once?}` and `queue_drained` `{agent, once?}` in the boop editor (api.md "Boops").
- Only Purrvisors have queues (`400` otherwise); a replica Purrvisor answers `409 replica` on writes.
