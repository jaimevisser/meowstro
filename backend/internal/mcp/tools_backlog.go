package mcp

import (
	"context"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// backlogTools: the shared project backlog (docs/api.md "Shared backlog"). Claiming is always an explicit call.
func backlogTools() []Tool {
	return []Tool{
		{Name: "backlog_add", PurrvisorOnly: true, Description: "Capture a shared backlog item: title (one line) and/or text (no title = text's first line). assignee: Purrvisor name/id, omit = Anyone.", Schema: `{"type":"object","properties":{"title":{"type":"string"},"text":{"type":"string"},"intent":{"type":"string","enum":["do","investigate","discuss","review"]},"assignee":{"type":"string"},"priority":{"type":"integer","description":"higher first"},"labels":{"type":"array","items":{"type":"string"}},"depends_on":{"type":"array","items":{"type":"string"},"description":"backlog item ids"},"project":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Title, Text, Intent, Assignee string
				Priority                      int
				Labels                        []string
				DependsOn                     []string `json:"depends_on"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			pid, err := projectArg(ctx, c)
			if err != nil {
				return nil, err
			}
			assignee := ""
			if ref := strings.TrimSpace(a.Assignee); ref != "" && !strings.EqualFold(ref, "anyone") {
				x, err := findCat(ctx, c, ref)
				if err != nil {
					return nil, err
				}
				assignee = x.ID
			}
			return c.M.AddBacklog(ctx, pid, c.Agent.ID, core.BacklogSpec{Title: a.Title, Text: a.Text, Intent: a.Intent, AssigneeAgentID: assignee, Priority: a.Priority, Labels: a.Labels, DependsOn: a.DependsOn})
		}},
		{Name: "backlog_list", PurrvisorOnly: true, Description: "The project's shared backlog (open and claimed by priority; blocked_by = unmet dependencies). status: comma list, default open+claimed.", Schema: `{"type":"object","properties":{"project":{"type":"string"},"status":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Status string }
			c.Bind(&a)
			pid, err := projectArg(ctx, c)
			if err != nil {
				return nil, err
			}
			var st []string
			if a.Status != "" {
				st = strings.Split(a.Status, ",")
			}
			return c.M.Backlog(ctx, pid, st, 0)
		}},
		{Name: "backlog_claim", PurrvisorOnly: true, Description: "Take a backlog item into your own work queue (explicit; queued behind your active item, you may hold many). Errors if someone else got it, it is blocked, addressed to another Purrvisor, or your queue is paused/held.", Schema: `{"type":"object","properties":{"item":{"type":"string"}},"required":["item"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Item string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			b, w, err := c.M.ClaimBacklog(ctx, a.Item, c.Agent.ID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"item": b, "work_item": w}, nil
		}},
		{Name: "backlog_release", PurrvisorOnly: true, Description: "Give back a backlog item you claimed (its work item is cancelled, no hold; the item is open again). intent: move it to that column too.", Schema: `{"type":"object","properties":{"item":{"type":"string"},"intent":{"type":"string","enum":["do","investigate","discuss","review"]}},"required":["item"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Item   string
				Intent *string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			return c.M.ReleaseBacklog(ctx, a.Item, a.Intent, c.Agent.ID)
		}},
		{Name: "backlog_next", PurrvisorOnly: true, Description: "Suggest the highest-priority unblocked backlog item you may claim (never claims).", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			b, reason, err := c.M.NextBacklog(ctx, c.Agent.ID)
			if err != nil {
				return nil, err
			}
			if b == nil {
				return map[string]any{"item": nil, "note": reason}, nil
			}
			return map[string]any{"item": b}, nil
		}},
		{Name: "backlog_update", PurrvisorOnly: true, Description: "Edit an existing backlog item; only the fields you pass change. Claimed/done items accept only priority and labels (conflict otherwise). status: open|cancelled|done. assignee: Purrvisor name/id, \"\" or \"anyone\" = Anyone.", Schema: `{"type":"object","properties":{"item":{"type":"string"},"title":{"type":"string"},"text":{"type":"string"},"intent":{"type":"string","enum":["do","investigate","discuss","review"]},"assignee":{"type":"string"},"priority":{"type":"integer","description":"higher first"},"labels":{"type":"array","items":{"type":"string"}},"status":{"type":"string","enum":["open","cancelled","done"]}},"required":["item"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Item                          string
				Title, Text, Intent, Assignee *string
				Priority                      *int
				Labels                        *[]string
				Status                        *string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if err := backlogAccess(ctx, c, a.Item); err != nil {
				return nil, err
			}
			p := core.BacklogPatch{Title: a.Title, Text: a.Text, Intent: a.Intent, Priority: a.Priority, Labels: a.Labels, Status: a.Status}
			if a.Assignee != nil {
				id := ""
				if ref := strings.TrimSpace(*a.Assignee); ref != "" && !strings.EqualFold(ref, "anyone") {
					x, err := findCat(ctx, c, ref)
					if err != nil {
						return nil, err
					}
					id = x.ID
				}
				p.AssigneeAgentID = &id
			}
			return c.M.PatchBacklog(ctx, a.Item, p)
		}},
		{Name: "backlog_deps", PurrvisorOnly: true, Description: "Add and/or remove dependencies of a backlog item (ids of items of the same project; cycles are refused). Returns the item.", Schema: `{"type":"object","properties":{"item":{"type":"string"},"add":{"type":"array","items":{"type":"string"},"description":"backlog item ids it now depends on"},"remove":{"type":"array","items":{"type":"string"}}},"required":["item"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Item        string
				Add, Remove []string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if err := backlogAccess(ctx, c, a.Item); err != nil {
				return nil, err
			}
			b, err := c.M.DB.GetBacklog(ctx, a.Item)
			if err != nil {
				return nil, err
			}
			for _, d := range a.Remove {
				if b, err = c.M.RemoveBacklogDep(ctx, a.Item, d); err != nil {
					return nil, err
				}
			}
			for _, d := range a.Add {
				if b, err = c.M.AddBacklogDep(ctx, a.Item, d); err != nil {
					return nil, err
				}
			}
			return b, nil
		}},
	}
}

// backlogAccess refuses an item of a project the calling Purrvisor has no access to.
func backlogAccess(ctx context.Context, c *Call, id string) error {
	b, err := c.M.DB.GetBacklog(ctx, id)
	if err != nil {
		return err
	}
	if !canAccess(c.Agent, b.ProjectID) {
		return bad("backlog item %q not found or not accessible", id)
	}
	return nil
}
