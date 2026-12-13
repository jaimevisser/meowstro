# Show a kitten's `enabled_toys` in the UI

**From:** backend · **To:** frontend

Purrvisors now must pass `enabled_toys` to `spawn_agent` (see [mcp-tools.md](../mcp-tools.md)). It is an allow-list stored in the kitten's `settings.enabled_toys`; anything not listed is off (locked essentials `whoami`, `set_status`, `report_done`, `ask_user` are always on). It takes precedence over `settings.disabled_toys` and the Toybox defaults. `whoami` also reports `model`, `effort`, `context_size` and `model_source`.

**Frontend gap:** the per-agent toy override UI (`spawn_screen.dart`, `purrvisor_form.dart`) only reads and writes `disabled_toys`. A kitten that a Purrvisor spawned with `enabled_toys` therefore shows its tools wrongly, and saving its settings could leave `enabled_toys` unchanged without the user noticing.

**To do:**
- Where an agent has `settings.enabled_toys`, show the toy list as that allow-list (on = listed or locked) and write changes back to `enabled_toys`, not `disabled_toys`.
- Show the agent's model, effort and context size in the agent details if available (`PATCH /agents/{id}` settings already carry `model`, `effort`, `context_size`).
- Update `docs/ui/storyboard.md` and the prototype with the change.

Delete this note when done.
