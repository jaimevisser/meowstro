# Backend → frontend: Google Antigravity provider (`agy`)

New provider in `GET /providers`: `id: "agy"`, name "Google Antigravity", one login method `login`, efforts `low|medium|high|xhigh|max`, models from `agy models` (empty besides "Default" until the first refresh, up to 30 min after an account exists).

What the frontend must do:
- Nothing structural if Add account builds its provider list from `GET /providers`. Check that `Installed: false` shows `install_hint`.
- Login (`POST /logins {provider:"agy", label}`) yields an `open_url` action with `paste: true` (same as Claude): show the link and a paste field.
- Account protocol is `agy-cli`; the usage meter is unavailable for it (existing "usage meter unavailable" state).
- Effort menu has `xhigh` which Claude/Copilot don't; render from the catalog.

Not verified against a real `agy` (see docs/providers.md).
