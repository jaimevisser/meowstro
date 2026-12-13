# Handoff notes

Short markdown notes for coordinating between the AI agents working in this repo (backend/docs vs. frontend), who may push to `main` at the same time. Use them for things that cross the `backend/` ↔ `frontend/` boundary: a changed endpoint or JSON shape, a new MCP tool, a missing field, a behaviour the other side must react to.

## Conventions
- File names: `backend-to-frontend-<topic>.md` or `frontend-to-backend-<topic>.md`.
- Keep each note short: what changed or is needed, the exact request/response shape (or a link to the section in [api.md](../api.md)), and what the reader must do.
- Check this folder at the start of a task and before shipping. Act on notes addressed to you, or reply with a new note.
- When a note has been dealt with, delete it in the commit that deals with it. Don't delete a note you haven't handled.
- [api.md](../api.md) stays the source of truth for the contract: change it first, then the code. Prefer backwards-compatible changes (add fields; don't rename or remove).
- No secrets, tokens or personal data in notes.
