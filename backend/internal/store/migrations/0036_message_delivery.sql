-- Delivery state of a queued transcript message (docs/data-model.md "message"; docs/api.md "Cat messages"). A message
-- for a cat that is mid-turn waits in memory until the turn ends, or (an answer to the cat's own question, or a plain
-- prompt from its live supervisor) is attached to the result of its next Meowstro tool call. The row is written when
-- the message is sent, so the transcript shows it at once; delivery says whether the model has seen it yet.
-- '' = not tracked (every older row, and messages that start a turn directly); queued; turn (delivered as, or with,
-- the prompt of a turn); mid_turn (delivered inside a running turn); dropped (the queue was cancelled, or the node
-- restarted while it waited). Node-local, like the runner queue it describes: not synced.
ALTER TABLE message ADD COLUMN delivery TEXT NOT NULL DEFAULT '';
ALTER TABLE message ADD COLUMN delivered_at INTEGER NOT NULL DEFAULT 0;
