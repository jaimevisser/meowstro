package mcp

import (
	"context"
	"encoding/json"
)

// permissionTools is the registry area for the provider's permission prompt (not offered as a toy).
func permissionTools() []Tool {
	return []Tool{
		{Name: "approve", Description: "Permission prompt (used by the provider, not you).", Schema: `{"type":"object","properties":{"tool_name":{"type":"string"},"input":{"type":"object"}},"required":["tool_name"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				ToolName string          `json:"tool_name"`
				Input    json.RawMessage `json:"input"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			ok, _, err := c.M.RequestApproval(ctx, c.Agent.ID, a.ToolName, a.Input)
			if err != nil {
				return nil, err
			}
			if ok {
				in := a.Input
				if len(in) == 0 {
					in = json.RawMessage("{}")
				}
				return map[string]any{"behavior": "allow", "updatedInput": in}, nil
			}
			return map[string]any{"behavior": "deny", "message": "The user denied this action."}, nil
		}},
	}
}
