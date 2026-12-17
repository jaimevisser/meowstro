-- User-defined MCP servers (node-local registry). env/headers hold secrets.
CREATE TABLE mcp_server (
  name        TEXT PRIMARY KEY,
  type        TEXT NOT NULL,
  command     TEXT NOT NULL DEFAULT '',
  args        TEXT NOT NULL DEFAULT '[]',
  env         TEXT NOT NULL DEFAULT '{}',
  url         TEXT NOT NULL DEFAULT '',
  headers     TEXT NOT NULL DEFAULT '{}',
  description TEXT NOT NULL DEFAULT '',
  updated_at  INTEGER NOT NULL DEFAULT 0
);
