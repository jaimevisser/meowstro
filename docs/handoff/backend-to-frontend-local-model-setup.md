# Local model: setup, download and add (backend -> frontend)

Contract: `docs/api.md` (`GET /local-model/setup`, `POST|DELETE /local-model/pull`, WS `local_model.pull`, `POST /accounts` for a local model). Implemented in the backend.

Flow for Settings > Accounts > Add account > "Local model" (provider `ollama`):
1. `GET /local-model/setup` (may take a few seconds: it starts the server briefly to read `/api/tags`).
   - `binary.found == false`: show "Ollama is not installed. Install it with:" and a copyable `binary.install_hint` plus **Check again** (re-call setup). Meowstro never runs brew.
   - else show a picker: `models` (installed) and `suggested` (`installed` flag; `qwen3:4b` first); free-text name allowed.
2. Installed model: `POST /accounts {provider:"ollama", protocol:"local-llm", label, settings:{model}}`. No login wizard. `400` messages are one sentence, show them.
3. Not installed: after the user confirms "Download (about N GB)", `POST /local-model/pull {model}` (202). Progress arrives as WS `local_model.pull` `{model, state: pulling|done|error, completed, total, error?}` (bytes of the current layer, `total` 0 until known; about 4 frames/s). On `done`, do step 2. Cancel with `DELETE /local-model/pull` (the final frame is `error` "cancelled"). `409` = a pull is already running; `GET /local-model/setup` -> `pull` gives the current/last pull (use it to resume the progress view after a reload).
4. The account row reads `GET /local-model` + `local_model.state` (chip, Start/Stop via `POST /local-model/start|stop`).
