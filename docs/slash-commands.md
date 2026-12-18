# Slash commands

Typed in the chat composer of an agent or Purrvisor. Typing `/` opens an autocomplete menu (see the prototype). Three prefixes share the composer:

| Prefix | Meaning |
|---|---|
| `/command` | Meowstro command (below) |
| `@name` | mention: `@file path`, `@agent Biscuit`, `@node lab-box`, `@account claude·work`, `@project lab-site` — expands to a reference the agent can resolve |
| `!cmd` | run a shell command in the agent's worktree as a visible [background task](architecture.md#background-tasks-non-blocking-terminals); output is shown to you and added to the agent's context |

## Who handles a command

1. **UI** — purely client-side (open a pane, copy).
2. **Node** — handled by the backend, never sent to the model (state changes, git, accounts).
3. **Provider** — passed through to the provider session when its adapter supports it (e.g. Claude's own `/compact`, `/model`); unsupported ones are hidden from the menu for that account.
4. **Prompt** — expands to a prompt template sent to the agent (e.g. `/finish`, `/plan`).

Commands that destroy state (`/new`, `/handoff`, `/stop` on a task) ask for confirmation. Unknown `/x` is forwarded to the provider unchanged (so provider-native commands and skills keep working). Custom markdown commands are not implemented yet.

## Both agents and Purrvisors

| Command | Handler | Does |
|---|---|---|
| `/help` | UI | list commands for this chat |
| `/status` | node | agent state, current task, background tasks, node, account, branch, usage |
| `/stop` (alias `/cancel`) | node | interrupt the current turn; keeps the session |
| `/new` | node | start a fresh session with the same context/worktree (old session stays in history) |
| `/resume` | node | pick and resume an earlier session |
| `/compact [focus]` | provider | summarize history to free context (a Purrvisor queues it for itself with the MCP tool `compact_self`; `/new` with `new_self`) |
| `/model [name]` | provider | show/switch model |
| `/account [name]` | node | switch the provider account (new session if the provider can't hot-swap) |
| `/context` | node | show the composed context (Meowstro base + Purrvisor role + General instructions + role + project context + repo AGENTS.md); `/context edit` opens settings |
| `/tasks` | node | list background tasks; `/tasks attach <n>`, `/tasks kill <n>` |
| `/attach <file>` | UI/node | attach a file or image to the next message |
| `/pin` | UI | pin the last reply (or selection) to the project canvas as a note |
| `/fork [task]` | node | branch this conversation into a new agent (own worktree) |
| `/usage` | node | credit/limits of the current account |
| `/rename <name>`, `/reroll` | node | rename; generate a new cat face |
| `/pause`, `/archive` | node | stop work but keep state; archive the agent |
| `/copy` | UI | copy last reply |

## Agents (worktree-bound)

| Command | Handler | Does |
|---|---|---|
| `/diff` | UI | open changes in the right pane |
| `/checkpoint [msg]` | node | WIP commit + push to a peer (survives node loss) |
| `/review` | node | send current changes to the feed as a diff item |
| `/commit [msg]` | prompt/node | commit with an agent-written message (or yours) |
| `/pr [title]` | node | open a PR via the upstream driver (honours the "approval before PR" setting) |
| `/merge` | node | merge the branch into the default branch locally |
| `/sync` | node | fetch upstream / mesh peers, report divergence; `/rebase [ref]` rebases |
| `/terminal` | UI | open an interactive shell in the worktree (a canvas terminal card) |
| `/handoff <node>` | node | move the agent to another node (checkpoint → resume there) |
| `/finish` | prompt | ask the agent to wrap up: tests, summary, `report_done` |
| `/test` | prompt/node | run the project's test command as a background task and report |

## Purrvisors (orchestration)

| Command | Handler | Does |
|---|---|---|
| `/spawn <project> <task> [@node] [@account]` | node | spawn an agent (same as the `spawn_agent` tool, without a model round-trip) |
| `/agents` | node | list managed agents with status; click to open |
| `/tell <agent> <msg>` | node | message a child agent |
| `/stop-agent <agent>` | node | cancel a child |
| `/nodes` | node | nodes with capabilities (docker mode), load, online state |
| `/projects` | node | show/grant/revoke project access for this Purrvisor |
| `/summary` | prompt | status report across agents posted to the feed |
| `/plan <goal>` | prompt | draft a plan (tasks, nodes, accounts) and ask before spawning |
| `/schedule <when> <note>` | node | wake the Purrvisor later (creates a one-time boop) |
| `/limits` | node | show/adjust max children, depth |

## Custom commands

Markdown files define extra prompt commands, in three places (later overrides earlier): `<data>/commands/` (global), the project (`.meowstro/commands/*.md`, versioned with the repo), or the Purrvisor's settings. Frontmatter gives `description`, `scope: agent|purrvisor|both`, `args`; the body is the prompt with `$ARGS`. Example `.meowstro/commands/release.md`:

```markdown
---
description: Prepare a release
scope: agent
args: <version>
---
Bump the version to $ARGS, update CHANGELOG.md, run the tests as a background task, then call report_done.
```

## Implementation notes

- Parsed in `internal/agent` before a message reaches the adapter; the same registry feeds the UI autocomplete via `GET /commands?agent=<id>`.
- Node commands reuse the same code paths as the MCP tools ([mcp-tools.md](mcp-tools.md)), so a command typed by you and a tool called by a Purrvisor behave identically and are audited the same way.
