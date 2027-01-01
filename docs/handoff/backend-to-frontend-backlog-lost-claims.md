# Backlog: lost claims and dependency conflicts (sync slice 2)

The backlog now syncs between nodes ([sync.md](../sync.md) "Shared backlog and the claim log"). Two additive `BacklogItem` fields (in the contract):

- `lost_claims: [{agent_id, agent_name, node_id, at}]`: claims made on another node while the nodes could not reach each other, that lost to the claim (or cancel) the item shows. Usually `[]`. Suggested card line: "also claimed by <agent_name> (lost)". The losing Purrvisor is already told by the node (notification + purr); nothing to do for the winner.
- `dep_conflict: bool`: the item is on a dependency cycle two nodes created at the same time. One edge of the cycle is ignored for `blocked`/`blocked_by` but is still listed in `depends_on`. Suggested: a warning on the card asking the user to remove one of the dependencies (`DELETE /backlog/{id}/deps/{dep}`).

Nothing else changes for the app: `backlog.updated` is published after applied remote changes too. Storyboard/prototype updates are up to the frontend (design note slice 8).
