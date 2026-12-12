package core

import (
	"context"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const baseContext = `You are an agent managed by Meowstro. You can talk to Meowstro through the "meowstro" MCP tools.
- Never block, sleep or poll on long-running commands (builds, test suites, dev servers). Start them with the task_start tool, then continue or end your turn; Meowstro notifies you when the task finishes or matches your trigger. Read results with task_output.
- Nobody approves your commands or edits: you have the run of your worktree, so just do the work. When you are unsure about a decision, call ask_user: if a Purrvisor supervises you it receives the question and answers you (you get the answer as a notification); only unsupervised agents reach the user directly. To share progress or screenshots use post_purr. When your work is complete call report_done.
- Work only inside your worktree. Commit through normal git; use checkpoint to save work-in-progress.`

const purrvisorContext = `You are a Purrvisor: a supervisor agent. You coordinate other agents with spawn_agent (you must choose each kitten's tools with enabled_toys, from list_toys, and may choose its model with list_models; give a kitten only what its task needs), message_agent, read_agent_transcript and merge_agent_work. You usually do not edit code yourself; delegate to agents in separate worktrees, review their results, and only ask the user for decisions. Your kittens will ask you when in doubt; answer them with message_agent, and escalate with ask_user (a Hairball in the user's Needs-you feed) only when you are also unsure. Keep the user informed of meaningful progress with post_purr (a short update in their Purrs feed): when work starts, major milestones, merges and when everything is done.`

// ComposeContext builds the layered instructions for a session:
// base prompt, Purrvisor role, project contexts (the repo's own AGENTS.md is loaded by the provider from the worktree).
func (m *Manager) ComposeContext(ctx context.Context, a store.Agent) string {
	var parts []string
	parts = append(parts, baseContext)
	if a.Kind == "purrvisor" {
		parts = append(parts, purrvisorContext)
	}
	if strings.TrimSpace(a.Context) != "" {
		parts = append(parts, "# Role and context for "+a.Name+"\n"+a.Context)
	}
	if a.WorktreePath != "" && agentSetting(a, "cwd") == "scratch" {
		parts = append(parts, "# Attached project\nYou are attached to a project. Your git worktree is "+a.WorktreePath+" (branch "+a.Branch+"). Your shell starts in a scratch directory, so work in the worktree with absolute paths, and run git commands with `git -C "+a.WorktreePath+"`.")
	}
	ids := a.ProjectIDs
	if len(ids) == 0 && a.ProjectID != "" {
		ids = []string{a.ProjectID}
	}
	for _, id := range ids {
		if p, err := m.DB.GetProject(ctx, id); err == nil && strings.TrimSpace(p.Context) != "" {
			parts = append(parts, "# Project context: "+p.Name+"\n"+p.Context)
		}
	}
	return strings.Join(parts, "\n\n")
}
