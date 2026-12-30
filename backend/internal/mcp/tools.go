package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func isErr(err, target error) bool { return errors.Is(err, target) }

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", core.ErrBadRequest, fmt.Sprintf(format, a...))
}

const noArgs = `{"type":"object","properties":{}}`

// toolArea is one entry of the tool registry: an area name (docs/mcp-tools.md) and the func in its tools_<area>.go
// file that lists that area's tools.
type toolArea struct {
	Name  string
	Tools func() []Tool
}

// toolAreas is the tool registry. tools/list shows the tools in this order, then in each area's order; the golden
// test (testdata/tools_list.golden) pins it, so a move between files cannot change what cats see.
func toolAreas() []toolArea {
	return []toolArea{
		{"status", statusTools},
		{"talk", talkTools},
		{"tasks", taskTools},
		{"git", gitTools},
		{"canvas", canvasTools},
		{"knowledge", knowledgeTools},
		{"time", timeTools},
		{"permissions", permissionTools},
		{"supervise", superviseTools},
		{"kittens", kittenTools},
		{"cats", catTools},
		{"work", workTools},
		{"backlog", backlogTools},
	}
}

// allTools is every tool in registry order, each with its Area set (a tool may name its own).
func allTools() []Tool {
	var out []Tool
	for _, a := range toolAreas() {
		for _, t := range a.Tools() {
			if t.Area == "" {
				t.Area = a.Name
			}
			out = append(out, t)
		}
	}
	return out
}

// ---- helpers ----

func ifEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	l = strings.TrimLeft(l, "# ")
	if len(l) > 100 {
		l = l[:100] + "…"
	}
	return l
}

func canAccess(a store.Agent, projectID string) bool {
	if a.ProjectID == projectID {
		return true
	}
	for _, id := range a.ProjectIDs {
		if id == projectID {
			return true
		}
	}
	return false
}

func projectArg(ctx context.Context, c *Call) (string, error) {
	var a struct{ Project string }
	json.Unmarshal(c.Args, &a)
	if a.Project == "" {
		if c.Agent.ProjectID != "" {
			return c.Agent.ProjectID, nil
		}
		if len(c.Agent.ProjectIDs) == 1 {
			return c.Agent.ProjectIDs[0], nil
		}
		return "", bad("project is required")
	}
	ps, _ := c.M.DB.ListProjects(ctx)
	for _, p := range ps {
		if (p.ID == a.Project || strings.EqualFold(p.Name, a.Project)) && canAccess(c.Agent, p.ID) {
			return p.ID, nil
		}
	}
	return "", bad("project %q not found or not accessible", a.Project)
}

// ownTask loads one of the caller's tasks. The id may also be a canvas terminal item id (or the word
// "terminal"), which resolves to the task that terminal is showing.
func ownTask(ctx context.Context, c *Call, id string) (store.Task, error) {
	t, err := c.M.DB.GetTask(ctx, id)
	if err != nil {
		if tid := terminalTaskID(ctx, c, id); tid != "" {
			t, err = c.M.DB.GetTask(ctx, tid)
		}
	}
	if err != nil {
		return t, err
	}
	if t.AgentID != c.Agent.ID {
		return t, bad("task belongs to another agent")
	}
	return t, nil
}

// terminalTaskID maps a canvas terminal item (by id, or "terminal" for the project's first one) to its task id.
func terminalTaskID(ctx context.Context, c *Call, ref string) string {
	if c.Agent.ProjectID == "" {
		return ""
	}
	items, _, _ := c.M.DB.Canvas(ctx, c.Agent.ProjectID)
	for _, it := range items {
		if it.Type != "terminal" || (it.ID != ref && ref != "terminal") {
			continue
		}
		var d struct {
			TaskID string `json:"task_id"`
		}
		if json.Unmarshal(it.Data, &d) == nil && d.TaskID != "" {
			return d.TaskID
		}
	}
	return ""
}

// child resolves an agent the caller manages.
func child(ctx context.Context, c *Call, ref string) (store.Agent, error) {
	as, _ := c.M.DB.ListAgents(ctx, "", "", false)
	for _, x := range as {
		if x.ID == ref || strings.EqualFold(x.Name, ref) {
			if x.ParentID != c.Agent.ID {
				return x, bad("%s was not spawned by you", x.Name)
			}
			return x, nil
		}
	}
	return store.Agent{}, bad("unknown agent %q", ref)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// diffSmall is the size under which get_diff returns the whole patch unasked; diffPatchCap bounds an explicit
// `patch: true`, diffPathCap a `path` request.
const (
	diffSmall    = 3 * 1024
	diffPatchCap = 20 * 1024
	diffPathCap  = 60 * 1024
)

// supervisor returns the live Purrvisor that spawned the calling agent, if any. A supervised kitten reports,
// asks and requests reviews through it instead of posting to the user's feed.
func supervisor(ctx context.Context, c *Call) (store.Agent, bool) {
	if c.Agent.ParentID == "" {
		return store.Agent{}, false
	}
	sup, err := c.M.DB.GetAgent(ctx, c.Agent.ParentID)
	if err != nil || sup.Kind != "purrvisor" || sup.EndedAt != 0 {
		return store.Agent{}, false
	}
	return sup, true
}

func changeSummary(ch store.Changes) string {
	return fmt.Sprintf("%d files +%d -%d", ch.Files, ch.Added, ch.Removed)
}

func nothingUnmergedText(ctx context.Context, c *Call, a store.Agent) string {
	b := c.M.ReviewBranch(ctx, a.ID)
	if b == "" {
		return "nothing unmerged"
	}
	return "nothing unmerged (all merged to " + b + ")"
}

func nothingUnmerged(ctx context.Context, c *Call, a store.Agent) map[string]string {
	return map[string]string{"status": "nothing_to_merge", "note": a.Name + ": " + nothingUnmergedText(ctx, c, a)}
}
