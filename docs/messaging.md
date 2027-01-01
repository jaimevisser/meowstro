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
`message` gets a nullable `from_agent_id` (new migration). The transcript API adds an optional `from: {id, name, avatar_seed, kind}` to a Message, resolved at read time (also for ended/archived cats). Rows without it render as today. The delivered text keeps the form the model needs ("Message from X: …" / the notification text), but the UI uses `from` to render the sender. Every delivered cat message ends with a line `[message id: <cat_message id>]` so the recipient can use it as `reply_to`; the stored `cat_message.text` stays without it.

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
- `message_agent` → `prompt` by default; optional `kind` argument (`prompt | answer | note`) and `reply_to`. A known slash command in `text` (`/new`, `/compact`, …) runs as that command in the child, the same as a user's message.
- Kitten `ask_user` to a supervising Purrvisor → `question`; `report_done` → `report`; `request_review` → `review`. These still reach the Purrvisor as notifications; the record and `from` make them attributable.
- Unsupervised agents behave as today (they talk to the user's feed, not to a cat).

### UI
- Each cat screen (Purrvisor and kitten) gets two tabs below the header: **Chat** (as today) and **Messages**.
- **Messages**: all cat messages to and from that cat. Purrvisor: incoming kitten questions/reports/reviews, outgoing prompts/answers. Kitten: incoming prompts/answers from its Purrvisor, outgoing questions/reports/reviews. Chronological, grouped by day; row = counterpart avatar and name, direction (in/out), kind chip, time, markdown text, "open in chat"; filters by counterpart and kind; live via `cat_message.created`. Read-only (the user answers in Chat); user messages are not shown.
- **Chat**: a message with `from` shows the sender's avatar and name above the bubble, styled differently from the user's messages, so it is clear it is not from the user.

## Phase 2: direct messaging (shipped)

### Tools (kittens and Purrvisors)
- **`send_message(to, text, kind?, reply_to?, attachments?)`**: `to` is a cat's name or id. `kind` is `note` (default, FYI/question between peers) or `answer` (with `reply_to`); `prompt` is only accepted when `to` is one of the caller's own children (that is what `message_agent` already does, which stays). The recipient sees "Message from X: …" attributed to the sender, like phase 1. Refused with a clear error when the recipient has ended, is the caller, or is out of reach.
- **`find_cats(project?, name?)`**: read-only directory of live cats on the node: `id, name, kind, status, status_text, parent {id,name}, projects [names], branch, files_changed, relation, can_message`. `relation` is how the cat relates to the caller: `parent | child | sibling | same_project | other`. `can_message` applies the reach rules below, so a cat can see whom it may write to. `list_agents` stays as is (existing allow-lists name it).
- **`whoami`** gains `relations: {parent, children: [..], siblings: [..], projects: [{id,name}]}`.
  (Since the slim `whoami`, `relations` is only in `include: ["all"]`; the default output has `parent`, `children`, `siblings` and `projects` at the top level, empty ones omitted. See mcp-tools.md.)
- New toys `send_message` and `find_cats` are added to the Toybox (on by default for both kinds). Existing kittens with an explicit `enabled_toys` allow-list do not get them until their list is edited.

### Reach rules (one function, e.g. `canMessage(from, to)`)
- Self or an ended recipient: never.
- Parent ↔ child, and siblings (same live parent): always.
- Purrvisor → any Purrvisor: always. Purrvisor → any kitten on a project the Purrvisor can access: yes.
- Kitten → anything else (a non-sibling kitten, another Purrvisor): only when they share a project (project_id / project set intersects); otherwise refused with "ask your Purrvisor to relay".

### Supervisor copy
A supervising Purrvisor sees a **copy** of every cat message its kitten sends or receives where the other end is not that Purrvisor itself (sibling messages, messages from other Purrvisors or kittens). The copy is only visible in the supervisor's Messages tab; it is **not** delivered to its transcript and does not interrupt it. Data: `cat_message_cc(message_id, agent_id)` (or equivalent). API: `CatMessage` gains `cc: [CatRef]` (empty when none) and `GET /agents/{id}/cat-messages` also returns messages where `{id}` is in `cc`; the `cat_message.created` event is delivered for those too. Messages between a kitten and its own Purrvisor get no copy.

### Delivery and loop protection
- Delivery interrupts the recipient like today (queued when mid-turn).
- **Rate cap:** at most 10 cat messages per sender per rolling minute, across all recipients; over the cap the send is refused with a "slow down" error (no record).
- **Loop guard**, for pairs where neither is the other's parent (peers; hierarchy traffic stays unrestricted): count the cat messages exchanged between the two since the last *outside input*, where outside input is anything addressed to either cat that is not from the other one: a message from the user (Chat), from their Purrvisor, from a third cat, or the user's "continue" answer below. At **12 messages** the exchange is *paused*: further sends between that pair are refused ("paused: waiting for your Purrvisor or the user"), the supervisors (if any) are poked, and a **Hairball is created for the user**: question "X and Y look stuck in a loop", body = their last messages (markdown), options `Let them continue` / `Keep paused`. Answering `Let them continue` clears the pause and resets the count; `Keep paused` leaves it. One open Hairball per pair; the pause survives restarts (persisted; new numbered migration). Thresholds are constants in one place.
- The loop Hairball is an ordinary `question` feed item (the existing card and answer endpoint work); the backend recognises it by a stored reference, not by title.

### UI (small)
- Messages tab: rows where this cat is only in `cc` render as a copy: "A → B (copy)", visually quieter than direct rows, with the same kind chip and text. Counterpart filter works on either end.
- The loop Hairball needs no new UI (normal question card).

## Phase 3 (later)
User answers a cat's question from the Messages tab; search across cat messages; `flag` surfaced to the user; a global cross-project view if per-cat turns out not to be enough.

## Out of scope
Group chats or rooms, memory (separate feature), editing or deleting messages.
