-- A session started by an account switch has no provider memory: its first turn gets a recap of the earlier transcript.
ALTER TABLE session ADD COLUMN recap_pending INTEGER NOT NULL DEFAULT 0;
