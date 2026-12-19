# General delegation (G1, G2): contract draft

Status: G1 backend implemented (branch agent/gearbox-g1; contract in api.md "General delegation (G1)", `review_assignment`, `POST .../assignments/{aid}/review`); G1 UI implemented (branch agent/pixel-g1: Assignment tab completion, Approve/Return); G2 backend implemented on branch agent/cogs-g2 (migration 0027; contract in api.md "General delegation (G2)"); G2 UI pending (Pixel). Original status: draft for Miso review. Additive to assignments (docs/api.md, migration 0024+). Delete when both slices land.

## G2 backend: what the UI needs (Pixel)
- **Completion.** `GET /agents/{id}/verification` and `list_agents` agree: `completion.requirements[]` now has types `check | supervisor_review | evidence | peer_review | human_signoff`, state `pending | satisfied | failed | returned`, `submission` (the submission the state is about: enable a decision only when it equals `completion.submission`), `reason`, `by`, `at`. Show each `reason`; `returned` means the cat must report again. `list_agents` rows carry `pending_requirements` for the active assignment.
- **A return closes the submission.** Once any requirement of a submission is returned, the other requirements of that submission cannot be decided (`400`): show them as closed, not as pending.
- **Evidence list.** `GET /agents/{id}/assignments` → `assignment.evidence: [{kind: file|link|commit|note, ref, note?}]` is the current submission's claim (Pixel: add the `note` kind to the typed model).
- **Verdict change (G2 review fixes).** Evidence alone is now `state: unverified` with a reason (completion stays `satisfied`); `reviewed` needs a supervisor, peer or sign-off decision. Show the reason. Label it "claimed by the cat, not verified"; do not link it as checked. The `evidence` requirement is satisfied by presence only.
- **Peer review.** `requirements[].params.reviewer` is the reviewer's agent id; the review row carries `by` (name) and `by_id`. The UI shows it read-only: a peer decides over MCP only. A peer review is refused on REST (`400`).
- **Sign-off buttons.** `POST /agents/{id}/assignments/{aid}/signoff` `{submission, requirement, decision: approve|return, note?}` is the user's path for `human_signoff` only (new in this slice; the Dart client needs a `signoffAssignment` next to `reviewAssignment`). `POST .../review` refuses it, and `signoff` refuses every other type. Send the `submission` from `completion.submission`; `400 stale review` means re-fetch. A `return` needs a note and closes the whole submission: the other requirements of it show as closed, not pending. Sign-off grants no action: the UI must not imply it unlocks merges or approvals.
- **Result shape.** Every decision (`review`, `signoff`, `peer_review_assignment`) returns `{...review, changed, delivered?, warning?}`. `changed: false` is a repeat (nothing written, nobody told again). `delivered: false` with `warning` means the decision is saved but the cat did not get the message: show it, don't retry as if it were delivered.
- **Stale labels.** A review whose `submission` is not `completion.submission` is stale: never shown as done (the backend already counts it as pending).
- **Spawn/create form (optional).** `requirements` accepts the five types; `peer_review` takes `params: {reviewer: name or id}`; invalid ones are a `400` before anything is created.

## G2 decisions to review
- Evidence kinds are `file | link | commit | note` (Whiskers' list plus `note` for non-file, non-link work; a claim only, never fetched).
- `peer_review_assignment` is a **locked** toy: a cat named as reviewer can always decide, and it is honoured only for that cat. Locking it adds it to every cat's tool list.
- Reviewers get a notification (`review` cat message) when a submission arrives naming the assignment, submission and requirement ids. It only notifies; the decision is still the MCP call.
- The tool-list size budget in `mcp/compact_test.go` was raised (purrvisor 17000 -> 17800, agent 11100 -> 11600) for the new tool and schema text.


## Model
An assignment states what to deliver and what must be true before it counts as complete. Completion is derived on read from composable **requirements**, never stored, never inferred from the cat's report.

Fields (all optional except `goal`; plain-text spawn/message stays a legacy assignment-less task as today):
- `goal`, `scope`, `constraints` (text), `deliverables` (list of short strings), `acceptance` (text, human readable).
- `kind`: `code` | `review` | `research` | `general` (default unchanged: `code` when checks are declared, else as given). `kind` only picks defaults; it never limits requirements.
- `requirements`: list of `{id, type, label, params}`; types: `check` (G1, exact command + normalized cwd, as today), `supervisor_review` (G1, ack by the supervisor), `evidence` (G2, report must carry >=1 reference), `peer_review` (G2, `params.reviewer` = another agent id), `human_signoff` (G2, user via UI).
- Defaults when `requirements` is absent: `code` -> one `check` per declared check; `review`/`research` -> `supervisor_review`; `general` -> `supervisor_review`.
- Legacy non-code assignment that declares checks: checks stay informational (label/cwd/command shown), no instruction to run, commit or auto-verify, no `check` requirement is derived.

## Derived state (per assignment, per current submission)
`completion`: `incomplete` | `satisfied` | `returned`, plus per-requirement `{id, type, state: pending|satisfied|failed|returned, by, at}`. Terms: *submission* = a report (seq `n`); *criteria satisfied/pending* = requirements; *return for changes* = reviewer/user sends back with a note (state `returned`, cat is told); *action permission* is a separate system (existing approvals) that an assignment sign-off never grants or replaces.
- Every review/sign-off binds to the current submission seq (and HEAD where code). A new submission resets non-check requirements to `pending`; stale reviews are shown as stale, never counted.
- No self approval: the assignee cannot satisfy `supervisor_review`/`peer_review`; the peer reviewer must be a different agent than assignee and not the supervisor-of-record unless named explicitly; `human_signoff` only through the UI/REST user session, not MCP.
- Evidence on report: `report_done` may carry `evidence: [{kind: link|file|note, ref, note}]`, stored as a claim (labelled "claimed by the cat"), never counted as verification.
- No shell/git needed for manual-only requirement sets (no `check`, no HEAD binding).
- No new command execution anywhere; checks stay strict.

## Slices and owners
1. **G1 backend** (Gearbox): migration, store, `core/assignments.go`, requirement derivation, legacy-informational fix, REST + MCP spawn/message schemas, brief text, tests (code compat, legacy non-code with checks, proposal = general + supervisor_review, hybrid invoice = checks + supervisor_review). docs/api.md, mcp-tools.md, data-model.md.
2. **G1 UI** (Pixel): typed model, requirement list in Assignment tab, create-spec fields if a form exists; storyboard/prototype.
3. **G2 backend** (Cogs after /new): evidence, peer review + return, human sign-off endpoints (REST only for user), bind/stale rules, tests incl. self/stale denial and "sign-off grants no action".
4. **G2 UI** (Pixel): evidence list, return/sign-off buttons, stale labels.
Each slice: separate branch off main, gate on merged result, merge, notify Miso with SHAs and checks.

## Risky decisions flagged to Miso
- `kind` default for specs without checks stays as today (not `general`), to protect legacy behaviour.
- Human sign-off is UI/REST only, deliberately absent from MCP.
- Peer reviewer is a kitten/purrvisor agent id; reviewing happens via a new MCP tool (G2), not by chat.

## Approved by Miso (binding)
- Plain spawn creates a checkless assignment (not assignment-less); plain follow-ups unchanged. Defaults as above, `kind` default unchanged.
- human_signoff user-only. peer_review via MCP with authenticated caller identity, project access check and designated-reviewer check, never via chat.
- Guards: no vacuous success (empty requirements or checkless legacy never "satisfied"); reject unknown types, duplicate ids and invalid check refs before delivery/creating anything.
- Explicit review decisions carry expected assignment id + submission seq, compared atomically; return blocks completion until resubmitted.
- Mixed check+review binds to the submitted clean HEAD regardless of kind; a later HEAD passing checks must not inherit an old review.
- Manual-only needs no git. Evidence = presence of claimed refs, never validated, never auto-fetched.
- Legacy `ack` behavior stays separate from new explicit reviews.
- list_agents, brief, report_done and UI must agree on pending requirements; no early success on check alone.
