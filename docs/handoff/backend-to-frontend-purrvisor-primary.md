# Purrvisor primary project and worktree

Contract: [api.md](../api.md) row "Purrvisor primary project and worktree" (under `POST /agents`/`PATCH /agents/{id}`).

## What changed
- A Purrvisor needs at least one project. `POST /agents {kind: "purrvisor"}` without `project_ids`/`project_id` answers **400** "a Purrvisor needs at least one project"; `PATCH {project_ids: []}` on a Purrvisor that has projects is **400** too. Purrvisors created before this and without projects keep working (and can be given projects).
- The **primary project** is `Agent.project_ids[0]`. `project_ids` now keeps the order that was written (it used to be sorted by id; old Purrvisors keep that order as their starting point). Reorder with `PATCH /agents/{id} {project_ids: [...]}`: the first id becomes primary from the cat's next turn.
- A Purrvisor now has `Agent.worktree_path` and `Agent.branch` (`purrvisor/<name>-<shortid>`): its cwd, a worktree of the primary project. `project_id` stays `""`. Existing Purrvisors with a project get it before their next turn (`agent.updated` is published when it appears or moves). Old worktrees are never deleted.
- The Purrvisor can merge its own branch (`merge_agent_work` with its own name); without `can_merge` this posts the usual "merge?" diff feed item for itself.

## What Pixel needs to do
- Create dialog: require at least one project for a Purrvisor (send `project_ids`, first = primary); show the 400 message otherwise.
- Project list of a Purrvisor (the row hidden in 0ebb226): mark the first one "primary", allow reordering / "make primary" (PATCH the reordered `project_ids`), and block removing the last project.
- Show `worktree_path` (and `branch`) in the Purrvisor's details; after a primary change it updates on the next turn, not at once.
- Anything that assumed `worktree_path == ""` means Purrvisor (or "has no changes to review") must use `kind` instead. `Agent.changes` now counts a Purrvisor's own uncommitted/unmerged work too.
