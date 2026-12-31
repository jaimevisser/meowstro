package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// canvasTools is the registry area for the project canvas.
func canvasTools() []Tool {
	return []Tool{
		{Name: "canvas_list", Description: "Canvas index (id, type, title, bytes) and edges; then read one item in full with id.", Schema: `{"type":"object","properties":{"project":{"type":"string"},"id":{"type":"string"},"type":{"type":"string"},"q":{"type":"string","description":"Title substring."},"layout":{"type":"boolean"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				ID, Type, Q string
				Layout      bool
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			pid, err := projectArg(ctx, c)
			if err != nil {
				return nil, err
			}
			items, edges, err := c.M.DB.Canvas(ctx, pid)
			if err != nil {
				return nil, err
			}
			if a.ID != "" {
				for _, it := range items {
					if it.ID == a.ID {
						return canvasRows([]store.CanvasItem{it}, a.Layout)[0], nil
					}
				}
				return nil, fmt.Errorf("no canvas item %q in this project: call canvas_list without id for the index", a.ID)
			}
			out := map[string]any{"items": canvasIndex(items, a.Type, a.Q)}
			if len(edges) > 0 {
				out["edges"] = edges
			}
			for _, it := range items {
				if it.Type == "terminal" {
					out["terminal_note"] = "Terminal items are live shells shared with the user: type into one with terminal_send(text, item_id) and read it with terminal_read(item_id); omit item_id to use your own terminal."
					break
				}
			}
			return out, nil
		}},
		{Name: "canvas_add", Description: "Add an item to the project canvas. type: note{title,text} | diagram{title,mermaid} | file{title,path} | image{title,attachment_id} | terminal{task_id}.", Schema: `{"type":"object","properties":{"project":{"type":"string"},"type":{"type":"string","enum":["note","diagram","file","image","terminal"]},"data":{"type":"object"},"x":{"type":"number"},"y":{"type":"number"},"w":{"type":"number"},"h":{"type":"number"}},"required":["type","data"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Type       string
				Data       json.RawMessage
				X, Y, W, H float64
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			pid, err := projectArg(ctx, c)
			if err != nil {
				return nil, err
			}
			if a.W == 0 {
				a.W = 280
			}
			if a.H == 0 {
				a.H = 180
			}
			it, err := c.M.DB.CreateCanvasItem(ctx, store.CanvasItem{ProjectID: pid, Type: a.Type, X: a.X, Y: a.Y, W: a.W, H: a.H, Data: a.Data})
			if err == nil {
				c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, events.CanvasChanged{ItemID: it.ID})
			}
			return it, err
		}},
		{Name: "canvas_update", Description: "Update a canvas item's data or geometry.", Schema: `{"type":"object","properties":{"id":{"type":"string"},"data":{"type":"object"},"x":{"type":"number"},"y":{"type":"number"},"w":{"type":"number"},"h":{"type":"number"}},"required":["id"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				ID         string
				Data       json.RawMessage
				X, Y, W, H *float64
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			pid, err := c.M.DB.ProjectOfCanvasItem(ctx, a.ID)
			if err != nil {
				return nil, err
			}
			if !canAccess(c.Agent, pid) {
				return nil, bad("project not accessible")
			}
			err = c.M.DB.UpdateCanvasItem(ctx, a.ID, a.X, a.Y, a.W, a.H, nil, a.Data)
			c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, events.CanvasChanged{ItemID: a.ID})
			return "ok", err
		}},
		{Name: "canvas_remove", Description: "Remove a canvas item.", Schema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ ID string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			pid, err := c.M.DB.ProjectOfCanvasItem(ctx, a.ID)
			if err != nil {
				return nil, err
			}
			if !canAccess(c.Agent, pid) {
				return nil, bad("project not accessible")
			}
			err = c.M.DB.DeleteCanvasItem(ctx, a.ID)
			c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, events.CanvasChanged{})
			return "ok", err
		}},
		{Name: "canvas_link", Description: "Connect two canvas items with an edge.", Schema: `{"type":"object","properties":{"from":{"type":"string"},"to":{"type":"string"},"label":{"type":"string"}},"required":["from","to"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ From, To, Label string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			pid, err := c.M.DB.ProjectOfCanvasItem(ctx, a.From)
			if err != nil {
				return nil, err
			}
			if !canAccess(c.Agent, pid) {
				return nil, bad("project not accessible")
			}
			e, err := c.M.DB.CreateCanvasEdge(ctx, store.CanvasEdge{ProjectID: pid, From: a.From, To: a.To, Label: a.Label})
			c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, events.CanvasChanged{})
			return e, err
		}},
	}
}
