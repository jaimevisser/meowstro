# Messaging between cats

Status: designed and agreed with the user; phase 1 shipped, phase 2 next. Source of truth for the feature; the API contract lands in [api.md](api.md) and the tool changes in [mcp-tools.md](mcp-tools.md) as each phase ships.

## Goal
Cats talk to each other through **structured messages the user can always see**. A cat knows who is writing to it, and the user can follow every cat-to-cat exchange without it passing through them. Phase 1 covers the existing Purrvisor ↔ kitten hierarchy; phase 2 opens up direct cat ↔ cat messages.

## Starting point (before phase 1)
- A Purrvisor's `message_agent` lands in the kitten's transcript as a plain `user` message prefixed "Message from X:", so the UI cannot tell a cat from the user. The spawn task prompt is also stored as a `user` message.
- A kitten's `ask_user`, `report_done` and `request_review` reach its Purrvisor as `system` pokes with no link to the sender.
- `message_agent` only works Purrvisor → its own children; `list_agents` only shows cats on the same project.
- Transcripts are per session (`/new` starts a new one) and carry no sender or recipient.

## Design

### Data: one record per cat-to-cat message
New table `cat_message` (new numbered migration): `id` (ULID), `from_agent_id`, `to_agent_id`, `kind`, `text` (markdown), `reply_to` (nullable `cat_message.id`), `chat_message_id` (nullable: the transcript message that delivered it to the recipient, for "open in chat"), `created_at` (unix ms). Written when the message is sent, so it survives `/new` and is queryable from both ends. Messages from the user are not stored here (they live in Chat). System notifications (task exited, wake-ups) are not cat messages. No backfill of old "Message from X:" rows.

`kind`: `prompt` (task or instruction, including the spawn task), `answer`, `question` (`ask_user` to a Purrvisor), `report` (`report_done`), `review` (`request_review`), `note` (FYI between peers, phase 2), `flag` (non-blocking "blocked / mis-scoped / brief looks wrong", phase 3).

### Attribution in the transcript
`message` gets a nullable `from_agent_id` (new migration). The transcript API adds an optional `from: {id, name, avatar_seed, kind}` to a Message, resolved at read time (also for ended/archived cats). Rows without it render as today. The delivered text keeps the form the model needs ("Message from X: …" / the notification text), but the UI uses `from` to render the sender.

### API (additive)
```
CatMessage {id, from: CatRef, to: CatRef, kind, text, reply_to, chat_message_id, created_at}
CatRef     {id, name, avatar_seed, kind: "agent|purrvisor"}      // resolved at read time, also for ended cats

GET /agents/{id}/cat-messages?with=<agent id>&kind=&before=<cat_message id>&limit=
    → {items: [CatMessage], has_more}      both directions, newest first; limit default 50, max 200;
                                           `before` returns items older than that id; `with` filters to one counterpart
WS event  cat_message.created   payload: CatMessage   (delivered to clients like the other agent events)
Message (transcript) gets optional  from: CatRef
```

### Who writes records (phase 1)
- `spawn_agent` task text → `prompt` from the spawning Purrvisor to the new kitten (attributed in the kitten's Chat).
- `message_agent` → `prompt` by default; optional `kind` argument (`prompt | answer | note`) and `reply_to`.
- Kitten `ask_user` to a supervising Purrvisor → `question`; `report_done` → `report`; `request_review` → `review`. These still reach the Purrvisor as notifications; the record and `from` make them attributable.
- Unsupervised agents behave as today (they talk to the user's feed, not to a cat).

### UI
- Each cat screen (Purrvisor and kitten) gets two tabs below the header: **Chat** (as today) and **Messages**.
- **Messages**: all cat messages to and from that cat. Purrvisor: incoming kitten questions/reports/reviews, outgoing prompts/answers. Kitten: incoming prompts/answers from its Purrvisor, outgoing questions/reports/reviews. Chronological, grouped by day; row = counterpart avatar and name, direction (in/out), kind chip, time, markdown text, "open in chat"; filters by counterpart and kind; live via `cat_message.created`. Read-only (the user answers in Chat); user messages are not shown.
- **Chat**: a message with `from` shows the sender's avatar and name above the bubble, styled differently from the user's messages, so it is clear it is not from the user.

## Phase 2: direct messaging (agreed rules, not started)
- **Tools:** `send_message(to, text, kind?)` for kittens and Purrvisors; `find_cats(project?)`, a read-only directory (name, kind, status_text, parent, projects, branch, files touched; replaces the narrow `list_agents`); `whoami` gains relations (parent, children, siblings, shared projects).
- **Reach:** parent ↔ child and siblings (same parent) always; a Purrvisor may message any Purrvisor and any kitten on a project it can access; a kitten reaches another Purrvisor's kitten through its own Purrvisor unless they share a project.
- **Parent sees sibling messages:** a copy shows in the parent's Messages tab, not injected into its context.
- **Delivery:** a message interrupts the recipient like today (queued when mid-turn). Loop protection: a cap on cat messages per cat per minute, and an auto-stop after M back-and-forths between the same two cats without a user or Purrvisor message in between. **When the guard trips, the exchange is paused and a Hairball is created for the user** ("X and Y look stuck in a loop"), with the recent messages attached.

## Phase 3 (later)
User answers a cat's question from the Messages tab; search across cat messages; `flag` surfaced to the user; a global cross-project view if per-cat turns out not to be enough.

## Out of scope
Group chats or rooms, memory (separate feature), editing or deleting messages.
