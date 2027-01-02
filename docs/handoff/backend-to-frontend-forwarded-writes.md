# Writes on replica cats are forwarded (mesh slice F2)

**What changed (backend).** A write on a cat another node runs is no longer refused by the node the app talks to: it is forwarded to the owner and the app gets the owner's own answer (same status and body as calling the owner). This covers messages, cancel, PATCH/DELETE of the cat, Hairball answer/dismiss, work items and the queue, assignment ack/review/sign-off, task stop/retry/input, boop edit/fire, commit/merge/pr. Details: [api.md "Forwarded writes"](../api.md#forwarded-writes).

Still refused with `409 replica` (no `owner_offline`): `POST /agents/{id}/terminal`, `POST /boops` and backlog claims for a replica cat (slice F3), `?node=` routes and spawn on another node (F3).

**What the contract cannot say.**
- `409 replica` now has two meanings. Without `owner_offline`: not forwarded (as before; `reason: "unsupported"` = the owner runs an older version). With `owner_offline: true`: the forward failed, `reason` is `no_route` | `timeout` | `key_changed` | `revoked`, `since` = when the owner last answered (ms). Only `timeout` is ambiguous ("may have been applied; Retry is safe"); the others mean nothing was applied.
- Send an `Idempotency-Key` header (1-64 of `A-Za-z0-9-_`, e.g. a ULID) per user action and reuse it on Retry. A repeat gets the stored answer with the response header `Meowstro-Replayed: 1`; a replayed `2xx` may have an **empty body** (the stored answer was over 64 KiB or older than 24 h): treat it as success and refetch. The same key with a different body is `409 conflict`.
- The changed rows arrive through sync shortly after (the owner nudges the entry node), as `*.updated`/`*.created` events like any replicated change.

**What the frontend may do.** The read-only gating of replica cats (composer, feed card, Purrvisor form, agent header's "Read-only" pill) can become "runs on <node>" with writes enabled, showing the `owner_offline` toast from the design ([§6](../design/mesh-one-workspace.md#6-reachability-ux)) when a write comes back with it. The full app switch (F5) is separate; this only needs the backend of the node the app talks to to run F2, and the owner to run it too (otherwise `reason: "unsupported"`).
