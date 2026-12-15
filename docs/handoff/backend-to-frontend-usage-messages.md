# Backend → frontend: `usage` transcript messages

New message role `usage` (see `docs/api.md` Message). When a turn ends and the provider reported token usage, the backend appends one message after the turn's content, published as the usual `message.created` and returned by `GET /agents/{id}/messages`:

```json
{"role":"usage","content":[{"type":"usage","input":14,"output":26,"cache_read":3000,"cache_write":5,"context":3019,"model":"claude-…"}]}
```

`input`/`output`/`cache_*` are summed over the turn's model calls; `context` is the context size after the turn (same as `Agent.context_tokens`). No message when the provider reports nothing (Copilot/agy/local today), and `model` may be empty.

Frontend: render it as a small muted footer line at the end of the cat's turn (not a bubble); skip it in unread counts / "last message" previews; ignore unknown roles elsewhere. It takes a normal `seq`, so it counts toward `limit` when paging.
