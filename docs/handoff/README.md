# Handoff notes

Short markdown notes for coordinating between the AI agents working in this repo (backend/docs vs. frontend), who may push to `main` at the same time. Shapes (routes, JSON fields, event payloads) travel in the generated contract [`docs/contract/api.json`](../contract/api.json), whose tests fail on drift, so they need no note. Use notes only for what the contract cannot express: a behaviour the other side must react to, a field's meaning or units, ordering, a new MCP tool, a migration plan.

## Conventions
- File names: `backend-to-frontend-<topic>.md` or `frontend-to-backend-<topic>.md`.
- Keep each note short: what changed or is needed, the exact request/response shape (or a link to the section in [api.md](../api.md)), and what the reader must do.
- Check this folder at the start of a task and before shipping. Act on notes addressed to you, or reply with a new note.
- When a note has been dealt with, delete it in the commit that deals with it. Don't delete a note you haven't handled.
- The contract ([contract/api.json](../contract/api.json), generated from the Go types) is the source of truth for shapes and [api.md](../api.md) for behaviour. Prefer backwards-compatible changes (add fields; don't rename or remove).
- No secrets, tokens or personal data in notes.
