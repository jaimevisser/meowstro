-- On-demand vault secrets (docs/api.md "Vault"): how a secret reaches a cat, and who fetched what.
-- mode: on_demand = fetched with `meowstro secret` (the default, also for every existing row: the vault never shipped
-- with injection, so no cat relies on $NAME yet); ask = fetched only after the user allows it; auto = injected into
-- the cat's env at spawn (opt-in). kittens = 0 denies agent-kind cats (only Purrvisors may fetch it).
-- Both columns are shared (per-column LWW) like the rest of vault_secret.
ALTER TABLE vault_secret ADD COLUMN mode TEXT NOT NULL DEFAULT 'on_demand';
ALTER TABLE vault_secret ADD COLUMN kittens INTEGER NOT NULL DEFAULT 1;

-- Node-local access log of on-demand fetches. Never holds a value. secret_id is NULL when the name matched no secret
-- the node knows; no foreign key, so the history of a deleted secret stays readable until it is pruned.
CREATE TABLE vault_access (
  id         TEXT PRIMARY KEY,
  secret_id  TEXT,
  name       TEXT NOT NULL,
  project_id TEXT,                      -- the project the cat fetched for (NULL = none)
  agent_id   TEXT NOT NULL,
  agent_name TEXT NOT NULL DEFAULT '',
  reason     TEXT NOT NULL DEFAULT '',  -- the cat's --reason, redacted and capped
  outcome    TEXT NOT NULL,             -- granted | denied
  asked      INTEGER NOT NULL DEFAULT 0,-- 1 = the user was asked (mode ask)
  why        TEXT NOT NULL DEFAULT '',  -- denial code: unknown, scope, not_exposed, kittens, no_value, refused, timeout, abandoned, changed
  at         INTEGER NOT NULL
);
CREATE INDEX vault_access_secret ON vault_access(secret_id, at);
CREATE INDEX vault_access_at ON vault_access(at);
