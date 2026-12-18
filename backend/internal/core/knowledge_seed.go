package core

// seedManuals are written to manuals/ only when that folder is empty. Each starts with a "Use when..." line.
var seedManuals = map[string]string{
	"README.md": `# Manuals

Shared how-tos for every cat. Read one with read_manual(name); read_manual() with no name lists them all.
Each manual starts with a "Use when..." line. Add one (a short markdown file in manuals/) when you learn
something every cat will hit again; log one-off facts with log_note instead.

- git-gotchas: use when git or gh behaves oddly in a Meowstro worktree.
- briefing-kittens: use when you write the brief for a kitten.
`,
	"git-gotchas.md": `Use when git or gh behaves oddly in a Meowstro worktree, or commits come out without the Meowstro trailer.

- Commits in a worktree get a Co-Authored-By trailer from Meowstro's git wrapper and hooks. They rely on the
  environment variables GIT_CONFIG_COUNT / GIT_CONFIG_KEY_* / GIT_CONFIG_VALUE_*, so never export or override
  GIT_CONFIG_*: pass one-off settings with git -c key=value (for example git -c safe.bareRepository=all ...).
- Every worktree shares one stash stack with all other cats: never use bare git stash / git stash pop. Use a WIP
  commit, or git stash push -m "<unique tag>" and apply it by sha.
- Never push or merge to main yourself unless your brief says so: commit on your branch and report.
- Project repos are bare (repos/<name>.git) and worktrees link to them by absolute path; do not move worktrees by hand.
- Never commit secrets, tokens or provider home directories.
`,
	"briefing-kittens.md": `Use when you write the brief (first message) for a kitten.

- Start with the goal and why, then the files or areas in scope and what is out of scope.
- Point to the docs, canvas notes and handoff notes it must read first; do not paste them.
- Give the acceptance checks exactly (the commands to run) and say what to report: branch, commit sha, check
  results, what was not verified.
- Say which decisions it may take alone and which go through ask_user.
- Hand it only the toys the task needs, and check its context_tokens before reusing a kitten (/new or /compact).
- Tell it to log decisions and gotchas with log_note before it finishes.
`,
}
