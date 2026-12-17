# Extra boop sources: `cat_context` and `cat_idle`

For Pixel. Contract: `docs/api.md` (the `/boops` row).

New values for `Boop.source` (the list/edit UI under Purrs > Boops must show and let the user create them):

- `cat_context`: `config = {agent: "<cat id or name>", tokens: <int > 0>, once?: bool}`. Pokes the boop's cat when the watched cat reaches `tokens` context tokens.
- `cat_idle`: `config = {agent: "<cat id or name>", once?: bool}`. Pokes the boop's cat when the watched cat has ended its turn and runs no background tasks.

What the frontend must do:
- Source picker: add "Cat context size" and "Cat idle"; a cat picker for `config.agent` (the stored value is always the cat id) and, for `cat_context`, a token number field. A "once" toggle, default on (the backend stores `once: true` explicitly).
- List rows: no `next_fire_at` (it is `0`), so show e.g. "when <cat> reaches 100,000 tokens" / "when <cat> is idle" instead of a next time. Show `last_fired_at`, `fire_count` and `last_error` as for other boops.
- A `once` boop disappears after firing: `boop.deleted` (payload `{id}`), as for one-time schedule boops. Any `boop.*` event = re-fetch `GET /boops`. A boop is also deleted when the watched cat is archived.
- Errors: `400` with one sentence (unknown watched cat, bad `tokens`).
