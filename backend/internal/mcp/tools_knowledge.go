package mcp

import (
	"context"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// knowledgeTools is the registry area for project info, the memory log, manuals and search.
func knowledgeTools() []Tool {
	return []Tool{
		{Name: "project_info", Description: "Upstream, default branch, replicas and project context.", Schema: `{"type":"object","properties":{"project":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			pid, err := projectArg(ctx, c)
			if err != nil {
				return nil, err
			}
			return c.M.DB.GetProject(ctx, pid)
		}},
		{Name: "log_note", Description: "Append one line to the shared memory log: a decision, gotcha or 'this failed because'.", Schema: `{"type":"object","properties":{"text":{"type":"string"},"scope":{"type":"string","enum":["project","general"]}},"required":["text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Text, Scope string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			e, trunc, err := c.M.LogNote(ctx, c.Agent, a.Text, a.Scope)
			if err != nil {
				return nil, err
			}
			res := map[string]any{"logged": true, "scope": e.Scope, "project": e.Project, "id": e.ID, "truncated": trunc}
			if trunc {
				res["kept_chars"] = core.MaxLogText
			}
			return res, nil
		}},
		{Name: "read_manual", Description: "Shared manuals: no name = index, name = that manual.", Schema: `{"type":"object","properties":{"name":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Name string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			return c.M.ReadManual(a.Name)
		}},
		{Name: "search", Description: "Full-text search across agents, messages, feed, projects, memory logs and manuals.", Schema: `{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Query string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			return c.M.DB.Search(ctx, a.Query, 20)
		}},
	}
}
