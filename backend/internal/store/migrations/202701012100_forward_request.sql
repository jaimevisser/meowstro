-- Writes other nodes forwarded to this one (POST /mesh/forward, mesh slice F2, docs/design/mesh-one-workspace.md §4).
-- The idempotency key is (from_node, id): ids are made by each entry node (or its UI), so two entry nodes never
-- replay each other's answers. status 0 = the request is running (or the node stopped while it ran: its outcome is
-- unknown and a replay is refused). response holds the answer's body while it is at most 64 KiB and younger than 24 h
-- (NULL otherwise: a replay then gets the status alone); the row itself is the audit trail and goes after 30 days.
CREATE TABLE forward_request (
  from_node      TEXT    NOT NULL,
  id             TEXT    NOT NULL,
  caller_kind    TEXT    NOT NULL,
  caller_subject TEXT    NOT NULL DEFAULT '',
  method         TEXT    NOT NULL,
  path           TEXT    NOT NULL,
  body_sha256    TEXT    NOT NULL,
  status         INTEGER NOT NULL DEFAULT 0,
  content_type   TEXT    NOT NULL DEFAULT '',
  response       BLOB,
  created_at     INTEGER NOT NULL,
  PRIMARY KEY (from_node, id)
);
CREATE INDEX forward_request_created ON forward_request(created_at);
