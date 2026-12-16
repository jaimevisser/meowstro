# Backend to frontend: Copilot context ring, `context_window`

`Agent` has a new field `context_window` (int, see [api.md](../api.md)): the model's context window in tokens, 0 = unknown. Copilot cats now also have `context_tokens` (before: always 0). `agent.updated` events carry `{context_tokens, context_window?}`; `/new` sends `context_window: 0`.

Frontend (`frontend/lib/ui/common/widgets.dart`): the ring divides by the constant `kContextWindowTokens` (200000). Please:
- parse `context_window` in `Agent` (`models.dart`), default 0;
- use it as the denominator when > 0, else keep 200000 (`contextFraction(tokens, window)`); Copilot windows vary a lot (100000, 200000, 872000, 922000 seen);
- the warn threshold (`kContextWarnTokens`, 100000) should become half the window when it is known;
- show the window in the tooltip, e.g. "26k / 200k context".
