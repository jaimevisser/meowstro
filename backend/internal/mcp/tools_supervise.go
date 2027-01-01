package mcp

import (
	"context"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// superviseTools is the registry area for Purrvisor fleet tools: projects, nodes, accounts, spawning, models, self commands.
func superviseTools() []Tool {
	return []Tool{
		{Name: "list_projects", PurrvisorOnly: true, Description: "Projects you may access.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			var out []store.Project
			for _, id := range c.Agent.ProjectIDs {
				if p, err := c.M.DB.GetProject(ctx, id); err == nil {
					out = append(out, p)
				}
			}
			return out, nil
		}},
		{Name: "list_nodes", PurrvisorOnly: true, Description: "Nodes with status and capabilities (docker mode, browser).", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			return c.M.DB.ListNodes(ctx)
		}},
		{Name: "list_accounts", PurrvisorOnly: true, Description: "Provider accounts with per-node login status and current usage.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			accs, err := c.M.DB.ListAccounts(ctx)
			us, _ := c.M.DB.ListUsage(ctx)
			return map[string]any{"accounts": accs, "usage": us}, err
		}},
		{Name: "spawn_agent", PurrvisorOnly: true, Description: "Spawn a kitten in its own worktree. preset and/or enabled_toys (list_toys). model/effort/context_size: list_models.", Schema: spawnSchema, Run: toolSpawnAgent},
		{Name: "shutdown_app", PurrvisorOnly: true, Description: "Quit the UI and this node (restart=true: relaunch). Refused while other cats work/wait unless force=true. Ends your own turn: post_purr first.", Schema: `{"type":"object","properties":{"restart":{"type":"boolean"},"force":{"type":"boolean"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Restart, Force bool }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if busy := c.M.BusyCats(ctx, c.Agent.ID); len(busy) > 0 && !a.Force {
				var who []map[string]string
				for _, b := range busy {
					who = append(who, map[string]string{"id": b.ID, "name": b.Name, "status": b.Status})
				}
				return map[string]any{"status": "refused", "busy": who, "note": "These cats are working or waiting. Wait for them, or pass force=true to cut them off."}, nil
			}
			c.M.ScheduleShutdown(a.Restart)
			return map[string]any{"status": "shutting_down", "restart": a.Restart, "note": "The UI and the node stop in about a second; your own turn ends with them."}, nil
		}},
		{Name: "request_deploy", PurrvisorOnly: true, Description: "Queue a rebuild+restart of this app from local main. Batched; the user approves when idle; you get the verified result.", Schema: `{"type":"object","properties":{"reason":{"type":"string"}},"required":["reason"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Reason string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			return c.M.Deploy.Request(ctx, c.Agent.ID, a.Reason)
		}},
		{Name: "list_toys", PurrvisorOnly: true, Description: "Toys and presets you may give a kitten via spawn_agent.", Schema: noArgs, Run: toolListToys},
		{Name: "list_models", PurrvisorOnly: true, Description: "Models, efforts and context sizes on an account (default: yours), with the node's kitten defaults.", Schema: `{"type":"object","properties":{"account":{"type":"string"}}}`, Run: toolListModels},
		{Name: "usage_suggestions", PurrvisorOnly: true, Description: "Account moves suggested for your idle kittens (no LLM): {suggestions, skipped}.", Schema: noArgs, Run: toolUsageSuggestions},
		{Name: "switch_account", PurrvisorOnly: true, Description: "Move your idle kitten to another account, keeping its model (new session + recap).", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"account":{"type":"string"}},"required":["agent","account"]}`, Run: toolSwitchAccount},
		{Name: "compact_self", PurrvisorOnly: true, Description: "Queue /compact for yourself; runs after this turn ends.", Schema: noArgs, Run: toolSelfCommand("/compact")},
		{Name: "new_self", PurrvisorOnly: true, Description: "Queue /new for yourself; runs after this turn ends.", Schema: noArgs, Run: toolSelfCommand("/new")},
	}
}

// toolSelfCommand queues a slash command for the calling Purrvisor to run after its turn.
func toolSelfCommand(cmd string) func(ctx context.Context, c *Call) (any, error) {
	return func(ctx context.Context, c *Call) (any, error) {
		if err := c.M.QueueSelfCommand(ctx, c.Agent.ID, cmd); err != nil {
			return nil, err
		}
		return map[string]string{"status": "queued", "note": cmd + " runs after this turn ends, not now: finish with a short note; what you must remember belongs in docs, the canvas or memory."}, nil
	}
}
