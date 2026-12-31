package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// timeTools is the registry area for boops (wake-ups); list_secrets sits here to keep the tools/list order.
func timeTools() []Tool {
	return []Tool{
		{Name: "create_boop", Description: "Wake yourself later: in_secs for one-time, else standing via source: node_start, schedule (config), cat_context {agent,tokens}, cat_idle {agent,once?}, project_idle {project}, queue_drained {agent}. Cancel: delete_boop.", Schema: `{"type":"object","properties":{"name":{"type":"string"},"in_secs":{"type":"integer"},"source":{"type":"string","enum":["node_start","schedule","cat_context","cat_idle","project_idle","queue_drained"]},"config":{"type":"object"},"prompt":{"type":"string"}},"required":["prompt"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Name   string
				InSecs int `json:"in_secs"`
				Source string
				Config json.RawMessage
				Prompt string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.InSecs != 0 {
				if a.InSecs < 0 || (a.Source != "" && a.Source != "schedule") || len(a.Config) > 0 {
					return nil, errors.New("in_secs must be positive and cannot be combined with another source or config")
				}
				a.Source = "schedule"
				a.Config = json.RawMessage(fmt.Sprintf(`{"kind":"once","at":%d}`, c.M.Clock().Now().Add(time.Duration(a.InSecs)*time.Second).UnixMilli()))
				if a.Name == "" {
					a.Name = c.Agent.Name + " wake-up"
				}
			}
			if a.Source == "" {
				a.Source = "node_start"
				if len(a.Config) > 0 {
					a.Source = "schedule"
				}
			}
			if a.Name == "" {
				a.Name = c.Agent.Name + " boop"
			}
			if a.Source == "cat_context" || a.Source == "cat_idle" || a.Source == "queue_drained" {
				_, w, err := c.M.ResolveWatch(ctx, a.Source, a.Config)
				if err != nil {
					return nil, err
				}
				if c.Agent.Kind != "purrvisor" && w.ID != c.Agent.ID && w.ParentID != c.Agent.ID {
					return nil, errors.New("you can only watch yourself and your own children")
				}
			}
			return c.M.CreateBoop(ctx, core.BoopSpec{Name: a.Name, AgentID: c.Agent.ID, Source: a.Source, Config: a.Config, Prompt: &a.Prompt})
		}},
		{Name: "list_boops", Description: "List your boops.", Schema: `{"type":"object","properties":{}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			all, err := c.M.DB.ListBoops(ctx)
			mine := []store.Boop{}
			for _, b := range all {
				if b.AgentID == c.Agent.ID {
					mine = append(mine, b)
				}
			}
			return mine, err
		}},
		{Name: "list_secrets", Area: "secrets", Description: "Vault secrets+modes. Use meowstro secret run; ask: task_start or 6min+ timeout.", Schema: `{"type":"object"}`, Run: func(ctx context.Context, c *Call) (any, error) {
			return map[string]any{"secrets": c.M.Vault.CatSecrets(ctx, c.Agent), "use": vault.Usage}, nil
		}},
		{Name: "delete_boop", Description: "Delete one of your boops.", Schema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ ID string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			b, err := c.M.DB.GetBoop(ctx, a.ID)
			if err != nil || b.AgentID != c.Agent.ID {
				return nil, errors.New("no such boop of yours")
			}
			if err := c.M.DeleteBoop(ctx, a.ID); err != nil {
				return nil, err
			}
			return "ok", nil
		}},
	}
}
