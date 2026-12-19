# General delegation (G1, G2): contract draft

Status: G1 backend implemented (branch agent/gearbox-g1; contract in api.md "General delegation (G1)", `review_assignment`, `POST .../assignments/{aid}/review`); G1 UI implemented (branch agent/pixel-g1: Assignment tab completion, Approve/Return); G2 backend implemented on branch agent/cogs-g2 (migration 0027; contract in api.md "General delegation (G2)"); G2 UI implemented (branch agent/pixel-g1: evidence claims, read-only peer review, sign-off, stale labels). Original status: draft for Miso review. Additive to assignments (docs/api.md, migration 0024+). Delete when both slices land.

## G2 decisions to review
- Pending from Cogs (Whiskers, not yet in docs/api.md): evidence kind `note` (a claim, never fetched) and an evidence-only completion reads verdict `unverified` with a reason, not `reviewed`. Pixel already renders both from the API (`Note`; unknown kinds as "Unknown kind"; evidence-only never shown as reviewed; completion reasons shown). Delete this line when the wording lands.
- Evidence kinds are `file | link | commit` (Whiskers' list); `note` from the Miso draft is not a reference kind and is refused.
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
