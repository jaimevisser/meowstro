package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// workItem loads an item and checks it is in the caller's own queue.
func workItem(ctx context.Context, c *Call, id string) (store.WorkItem, error) {
	w, err := c.M.DB.GetWorkItem(ctx, id)
	if err != nil || w.AgentID != c.Agent.ID {
		return w, errors.New("no such item in your queue")
	}
	return w, nil
}

// workTools are the Purrvisor's view of its work queue (docs/mcp-tools.md).
func workTools() []Tool {
	return []Tool{
		{Name: "work_add", PurrvisorOnly: true, Description: "Add to your work queue. mode: queue (default), next, now, later (saved). intent: do (default), investigate, discuss, review, note (never run).", Schema: `{"type":"object","properties":{"text":{"type":"string"},"intent":{"type":"string","enum":["do","investigate","discuss","review","note"]},"mode":{"type":"string","enum":["now","next","queue","later"]},"source_ref":{"type":"object"},"assignment":{"type":"string","description":"Assignment id gating completion."}},"required":["text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Text, Intent, Mode string
				SourceRef          json.RawMessage `json:"source_ref"`
				Assignment         string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			return c.M.EnqueueWork(ctx, c.Agent.ID, core.WorkSpec{Text: a.Text, Intent: a.Intent, Mode: a.Mode, SourceRef: a.SourceRef, AssignmentID: a.Assignment})
		}},
		{Name: "work_list", PurrvisorOnly: true, Description: "Your work queue.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			return c.M.Queue(ctx, c.Agent.ID)
		}},
		{Name: "work_complete", PurrvisorOnly: true, Description: "Mark a queue item (active, parked or saved) really finished, not just waiting on kittens, checks or approval. Idempotent; refused while its assignment is unmet.", Schema: `{"type":"object","properties":{"item":{"type":"string"},"receipt":{"type":"object","properties":{"outcome":{"type":"string"},"commits":{"type":"array","items":{"type":"string"}},"verification":{"type":"string"},"decisions":{"type":"array","items":{"type":"string"}},"conversation":{"type":"string"}}}},"required":["item"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Item    string
				Receipt core.WorkReceipt
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if _, err := workItem(ctx, c, a.Item); err != nil {
				return nil, err
			}
			w, changed, err := c.M.CompleteWork(ctx, a.Item, a.Receipt)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"item": w, "changed": changed}
			if h := c.M.ContextHint(ctx, c.Agent.ID); h != "" { // the context guard never resets a Purrvisor: it decides
				out["hint"] = h
			}
			return out, nil
		}},
		{Name: "work_block", PurrvisorOnly: true, Description: "Park a queue item as waiting (with reason); starts the next one. work_next resumes it.", Schema: `{"type":"object","properties":{"item":{"type":"string"},"reason":{"type":"string"}},"required":["item","reason"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Item, Reason string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if _, err := workItem(ctx, c, a.Item); err != nil {
				return nil, err
			}
			return c.M.BlockWork(ctx, a.Item, a.Reason)
		}},
		{Name: "work_next", PurrvisorOnly: true, Description: "Your active queue item, else start the next ready one, else resume a parked one (item: that one). Null when nothing is left.", Schema: `{"type":"object","properties":{"item":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Item string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.Item != "" {
				if _, err := workItem(ctx, c, a.Item); err != nil {
					return nil, err
				}
			}
			w, err := c.M.NextWork(ctx, c.Agent.ID, false, a.Item)
			if err != nil {
				return nil, err
			}
			if w == nil {
				return map[string]any{"item": nil, "note": "nothing ready"}, nil
			}
			return map[string]any{"item": w}, nil
		}},
	}
}
