-- Copilot reports AI credits (nano AI units) per process run, cumulative for the session.
ALTER TABLE turn_usage ADD COLUMN credits REAL; -- NULL = not reported / unknown
ALTER TABLE session ADD COLUMN credits_nano INTEGER NOT NULL DEFAULT 0; -- last cumulative totalNanoAiu seen (the baseline for the next delta)
