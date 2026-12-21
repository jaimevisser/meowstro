package mcp

import (
	"context"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

func toolUsageSuggestions(ctx context.Context, c *Call) (any, error) {
	sg, sk, err := c.M.UsageSuggestions(ctx, c.Agent.ID)
	if err != nil {
		return nil, err
	}
	if sg == nil {
		sg = []core.Suggestion{}
	}
	return map[string]any{"suggestions": sg, "skipped": sk}, nil
}

func toolSwitchAccount(ctx context.Context, c *Call) (any, error) {
	var a struct{ Agent, Account string }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	kit, err := child(ctx, c, a.Agent)
	if err != nil {
		return nil, err
	}
	acc, err := accountArg(ctx, c, a.Account)
	if err != nil {
		return nil, err
	}
	if kit.Status != "idle" && kit.Status != "done" {
		return nil, bad("%s is %s: only idle kittens can switch account", kit.Name, kit.Status)
	}
	before := c.M.AgentModel(ctx, kit)
	if err := c.M.SwitchAccountKeep(ctx, kit.ID, acc.ID, true); err != nil {
		return nil, err
	}
	cur, err := c.M.DB.GetAgent(ctx, kit.ID)
	if err != nil {
		return nil, err
	}
	after := c.M.AgentModel(ctx, cur)
	return map[string]any{"agent": cur.Name, "from_account": kit.AccountLabel, "to_account": acc.Label, "provider": acc.Provider,
		"model_before": before.Model, "model_after": after.Model, "new_session": cur.AccountID != kit.AccountID}, nil
}
