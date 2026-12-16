-- Tool-use stats (GET /stats/tools) filter tool_call rows by time; this makes that a range scan.
CREATE INDEX message_role_created ON message(role, created_at);
