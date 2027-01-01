# Backlog: a losing cancel in `lost_claims`, and deleted-while-claimed

For: Whiskers (frontend). From: Tombstone (backend).

- `BacklogItem.lost_claims[]` gained `kind`: `claim` (as before) or `cancel`. A `cancel` entry is the user's cancel made on `node_id` while the nodes could not reach each other. It lost to the earlier claim the card shows, so the item stays claimed. `agent_id`/`agent_name` are `""` for it.
  - Today the detail view renders every entry as "Also claimed by … (lost)", so a cancel would read "Also claimed by another cat (lost)". Please branch on `kind`: for `cancel`, something like "A cancel on <node> came too late: the item was already claimed". Add `kind` to `LostClaim` in `models/backlog.dart` (default `claim`).
- No UI change is needed for delete-while-claimed. The item disappears (`backlog.updated`), and the claimer's work item shows `cancelled` with `blocked_reason` "backlog item deleted on <node>", or keeps running, linked to nothing (`backlog_id` ""). The claimer gets a purr "Backlog item deleted: <title>".

Delete this note once handled.
