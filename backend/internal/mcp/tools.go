package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func isErr(err, target error) bool { return errors.Is(err, target) }

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", core.ErrBadRequest, fmt.Sprintf(format, a...))
}

const noArgs = `{"type":"object","properties":{}}`

func allTools() []Tool {
	return append([]Tool{
		// ---- context and status ----
		{Name: "whoami", Description: "Your id, context size, capabilities, permissions, limits, model. include: context or all.", Schema: `{"type":"object","properties":{"include":{"type":"array","items":{"type":"string"}}}}`, Run: toolWhoami},
		{Name: "set_status", Description: "Set your status line in the UI.", Schema: `{"type":"object","properties":{"text":{"type":"string"},"state":{"type":"string","enum":["working","waiting","blocked"]}},"required":["text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Text, State string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.State != "" {
				st := map[string]string{"working": "working", "waiting": "waiting", "blocked": "waiting"}[a.State]
				if st == "" {
					return nil, bad("state must be working, waiting or blocked")
				}
				c.M.DB.SetAgentStatus(ctx, c.Agent.ID, st, a.Text)
			} else {
				c.M.DB.SetAgentStatusText(ctx, c.Agent.ID, a.Text)
			}
			c.M.Bus.Publish("agent.updated", c.Agent.ID, c.Agent.ProjectID, map[string]any{"status_text": a.Text})
			return "ok", nil
		}},
		{Name: "report_done", Description: "Declare work finished (your Purrvisor is told, or the feed gets the summary). evidence: refs you claim, never checked; meets evidence requirements only.", Schema: `{"type":"object","properties":{"summary":{"type":"string"},"needs_review":{"type":"boolean"},"evidence":{"type":"array","items":{"type":"object","properties":{"kind":{"type":"string","enum":["file","link","commit","note"]},"ref":{"type":"string"},"note":{"type":"string"}},"required":["kind","ref"]}}},"required":["summary"]}`, Run: toolReportDone},
		{Name: "list_agents", Description: "Agents on your projects, to avoid collisions.", Schema: `{"type":"object","properties":{"project":{"type":"string"}}}`, Run: toolListAgents},

		// ---- talking to the user ----
		{Name: "ask_user", Description: "Ask for a decision you cannot make; it goes to your Purrvisor if you have one, else the user. Returns at once; the answer arrives as a notification.", Schema: `{"type":"object","properties":{"question":{"type":"string","description":"Plain text."},"body":{"type":"string","description":"Markdown details."},"options":{"type":"array","items":{"type":"string"}},"attachments":{"type":"array","items":{"type":"string"},"description":"Attachment ids."}},"required":["question"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Question, Body       string
				Options, Attachments []string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if sup, ok := supervisor(ctx, c); ok {
				text := fmt.Sprintf("%s (agent id %s) asks you: %s", c.Agent.Name, c.Agent.ID, a.Question)
				if a.Body != "" {
					text += "\n\n" + a.Body
				}
				if len(a.Options) > 0 {
					text += "\nOptions: " + strings.Join(a.Options, " | ")
				}
				record := strings.TrimPrefix(text, fmt.Sprintf("%s (agent id %s) asks you: ", c.Agent.Name, c.Agent.ID))
				text += "\n\nAnswer with message_agent. If you cannot decide this yourself, escalate with ask_user (it goes to the user as a Hairball) and relay the answer."
				if _, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: sup, Kind: "question", Text: record, Deliver: text}); err != nil {
					return nil, err
				}
				return map[string]string{"note": "Question sent to your Purrvisor " + sup.Name + ". Continue other work or end your turn: the answer is attached to the result of your next Meowstro tool call, or starts a new turn once this one has ended."}, nil
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "question", Title: a.Question, Body: a.Body, Options: a.Options, Attachments: a.Attachments})
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID, "note": "Question posted for the user. End your turn or continue other work; the answer will arrive as a notification."}, nil
		}},
		{Name: "post_to_feed", Hidden: true, Description: "Alias of post_purr.", Schema: `{"type":"object","properties":{"markdown":{"type":"string","description":"The update text, in markdown. Required; the argument is named markdown, not text or message."},"title":{"type":"string","description":"Plain text, no markdown."},"attachments":{"type":"array","items":{"type":"string"},"description":"attachment_ids from attach_file or screenshot."}},"required":["markdown"],"additionalProperties":false}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Markdown, Title     string
				Text, Body, Message string // common mistakes for markdown: accepted
				Attachments         []string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Markdown) == "" {
				a.Markdown = ifEmpty(a.Text, a.Body, a.Message)
				if a.Markdown != "" {
					slog.Warn("post_purr: used an alias argument for markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				}
			}
			if strings.TrimSpace(a.Markdown) == "" {
				slog.Warn("post_purr rejected: empty markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				return nil, fmt.Errorf("markdown is required: post_purr(markdown, title?, attachments?); got arguments %s", truncate(string(c.Args), 200))
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "purr", Title: ifEmpty(a.Title, firstLine(a.Markdown), "Message"), Body: a.Markdown, Attachments: a.Attachments})
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID}, nil
		}},
		{Name: "post_purr", Description: "Post a progress update to the user's Purrs feed (never blocks; use ask_user for answers).", Schema: `{"type":"object","properties":{"markdown":{"type":"string","description":"Update text in markdown (required)."},"title":{"type":"string","description":"Plain text."},"attachments":{"type":"array","items":{"type":"string"},"description":"Attachment ids."}},"required":["markdown"],"additionalProperties":false}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Markdown, Title     string
				Text, Body, Message string // common mistakes for markdown: accepted
				Attachments         []string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Markdown) == "" {
				a.Markdown = ifEmpty(a.Text, a.Body, a.Message)
				if a.Markdown != "" {
					slog.Warn("post_purr: used an alias argument for markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				}
			}
			if strings.TrimSpace(a.Markdown) == "" {
				slog.Warn("post_purr rejected: empty markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				return nil, fmt.Errorf("markdown is required: post_purr(markdown, title?, attachments?); got arguments %s", truncate(string(c.Args), 200))
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "purr", Title: ifEmpty(a.Title, firstLine(a.Markdown), "Message"), Body: a.Markdown, Attachments: a.Attachments})
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID}, nil
		}},
		{Name: "request_review", Description: "Ask for your worktree changes to be reviewed (your Purrvisor, else the user's feed).", Schema: `{"type":"object","properties":{"message":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Message string }
			c.Bind(&a)
			if sup, ok := supervisor(ctx, c); ok {
				ch := c.M.AgentViewFresh(ctx, c.Agent).Changes
				summary := changeSummary(ch)
				if ch.Files == 0 {
					summary = nothingUnmergedText(ctx, c, c.Agent)
				}
				text := fmt.Sprintf("%s (agent id %s) asks for a review of its changes (%s). Look at them with get_diff; forward to the user only what needs the user (post_purr / ask_user / request_review).", c.Agent.Name, c.Agent.ID, summary)
				if a.Message != "" {
					text += "\n\n" + a.Message
				}
				record := a.Message
				if record == "" {
					record = "Please review my changes (" + summary + ")."
				}
				if _, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: sup, Kind: "review", Text: record, Deliver: text}); err != nil {
					return nil, err
				}
				return map[string]string{"note": "Review request sent to your Purrvisor " + sup.Name + "."}, nil
			}
			if files, err := c.M.AgentChanges(ctx, c.Agent.ID); err == nil && len(files) == 0 {
				return nothingUnmerged(ctx, c, c.Agent), nil
			}
			f, err := c.M.RequestReview(ctx, c.Agent.ID, a.Message)
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID}, nil
		}},
		{Name: "attach_file", Description: "Store a worktree image or file as an attachment; returns attachment_id.", Schema: `{"type":"object","properties":{"path":{"type":"string"},"mime":{"type":"string"}},"required":["path"]}`, Run: toolAttach},
		{Name: "screenshot", Description: "Screenshot a URL (needs a headless browser on this node); returns attachment_id.", Schema: `{"type":"object","properties":{"url":{"type":"string"},"width":{"type":"integer"},"height":{"type":"integer"}},"required":["url"]}`, Run: toolScreenshot},

		// ---- background tasks ----
		{Name: "task_start", Description: "Background command in your worktree; notified on exit, don't poll. node: run on a paired worker.", Schema: `{"type":"object","properties":{"name":{"type":"string"},"command":{"type":"string"},"cwd":{"type":"string"},"wake_on":{"type":"object","properties":{"exit":{"type":"boolean"},"match":{"type":"string","description":"regex on output"},"idle_secs":{"type":"integer"},"timeout_secs":{"type":"integer"}}},"detached":{"type":"boolean","description":"survives your finish"},"heavy":{"type":"boolean"},"node":{"type":"string"}},"required":["command"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var s core.TaskSpec
			if err := c.Bind(&s); err != nil {
				return nil, err
			}
			t, err := c.M.StartTask(ctx, c.Agent.ID, s)
			if err != nil {
				return nil, err
			}
			res := map[string]any{"task_id": t.ID, "name": t.Name, "state": t.State}
			if t.State == "queued" {
				res["queue_position"] = t.QueuePos
				res["note"] = fmt.Sprintf("queued (position %d)", t.QueuePos)
			}
			return res, nil
		}},
		{Name: "terminal_send", Description: "Type into your shared canvas terminal and return output once quiet. enter=false sends raw keys (Ctrl-C).", Schema: `{"type":"object","properties":{"text":{"type":"string"},"enter":{"type":"boolean"},"wait_secs":{"type":"integer"},"item_id":{"type":"string","description":"canvas terminal item (default: your own)"}},"required":["text"]}`, Run: toolTerminalSend},
		{Name: "terminal_read", Description: "Recent output of your shared canvas terminal, including what the user typed.", Schema: `{"type":"object","properties":{"lines":{"type":"integer","description":"default 60"},"item_id":{"type":"string"}}}`, Run: toolTerminalRead},
		{Name: "task_list", Description: "Your background tasks.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			ts, err := c.M.DB.ListTasks(ctx, c.Agent.ID)
			return c.M.DecorateTasks(ts), err
		}},
		{Name: "task_status", Description: "State, exit code and last output lines of a task.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"},"lines":{"type":"integer"}},"required":["task_id"]}`, Run: toolTaskStatus},
		{Name: "task_output", Description: "Task output; pass the returned cursor as since for new output only.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"},"since":{"type":"integer"},"tail":{"type":"integer","description":"only the last N lines"},"grep":{"type":"string","description":"only matching lines (regex)"}},"required":["task_id"]}`, Run: toolTaskOutput},
		{Name: "task_send_input", Description: "Send text (e.g. an answer or Ctrl-C as \\u0003) to a running task.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"},"text":{"type":"string"}},"required":["task_id","text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				TaskID string `json:"task_id"`
				Text   string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := ownTask(ctx, c, a.TaskID)
			if err != nil {
				return nil, err
			}
			return "sent", c.M.TaskInput(t.ID, a.Text)
		}},
		{Name: "task_stop", Description: "Terminate a task.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"}},"required":["task_id"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				TaskID string `json:"task_id"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := ownTask(ctx, c, a.TaskID)
			if err != nil {
				return nil, err
			}
			return "stopping", c.M.StopTask(t.ID)
		}},
		{Name: "task_wait", Description: "Wait up to 60s for a task. Discouraged: end your turn and wait for the notification.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"},"timeout_secs":{"type":"integer"}},"required":["task_id"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				TaskID      string `json:"task_id"`
				TimeoutSecs int    `json:"timeout_secs"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.TimeoutSecs <= 0 || a.TimeoutSecs > 60 {
				a.TimeoutSecs = 60
			}
			deadline := time.Now().Add(time.Duration(a.TimeoutSecs) * time.Second)
			for {
				t, err := ownTask(ctx, c, a.TaskID)
				if err != nil {
					return nil, err
				}
				if (t.State != "running" && t.State != "queued") || time.Now().After(deadline) {
					return t, nil
				}
				select {
				case <-time.After(300 * time.Millisecond):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}},

		// ---- git and worktree ----
		{Name: "checkpoint", Description: "Commit work-in-progress in your worktree so it is safe.", Schema: `{"type":"object","properties":{"message":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Message string }
			c.Bind(&a)
			ok, err := c.M.CommitAgent(ctx, c.Agent.ID, ifEmpty(a.Message, "", "WIP checkpoint"))
			return map[string]bool{"committed": ok}, err
		}},
		{Name: "get_diff", Description: "Worktree diff vs base: patch if small, else stat + hint. path: one file/dir; patch: all (20 KB cap); stat: files only.", Schema: `{"type":"object","properties":{"agent_id":{"type":"string","description":"Purrvisors: a child agent"},"path":{"type":"string","description":"A file or directory."},"stat":{"type":"boolean","description":"Files with +/- counts only."},"patch":{"type":"boolean","description":"Whole patch."},"exclude":{"type":"array","items":{"type":"string"}}}}`, Run: toolGetDiff},
		{Name: "sync_upstream", Description: "Fetch the project's upstream into this node's replica.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			return "synced", c.M.SyncProject(ctx, c.M.ProjectOf(ctx, c.Agent))
		}},
		{Name: "push_branch", Description: "Push. Purrvisor: ref,to,force,expect,delete", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Ref, To, Expect string
				Force, Delete   bool
			}
			c.Bind(&a)
			wt, err := c.M.DB.AgentWorktree(ctx, c.Agent.ID)
			if err != nil {
				return nil, bad("no worktree")
			}
			gctx := c.M.GitCtxForProject(ctx, c.M.ProjectOf(ctx, c.Agent))
			if c.Agent.Kind != "purrvisor" || (a.Ref == "" && a.To == "" && !a.Force && !a.Delete && a.Expect == "") {
				// origin's pushurl is a guard (gitx.GuardPush) so only this tool publishes
				err = gitx.PushOrigin(gctx, wt.Path, wt.Branch, wt.Branch)
				return "pushed " + wt.Branch, err
			}
			// Purrvisors manage their project's repo with full authority.
			dst := a.To
			if dst == "" {
				dst = strings.TrimPrefix(ifEmpty(a.Ref, "", wt.Branch), "refs/heads/")
			}
			if !strings.HasPrefix(dst, "refs/") {
				dst = "refs/heads/" + dst
			}
			url, err := gitx.PushURL(gctx, wt.Path)
			if err != nil {
				return nil, err
			}
			remoteSHA := func() string {
				out, _ := gitx.Run(gctx, wt.Path, "ls-remote", url, dst)
				if f := strings.Fields(out); len(f) > 0 {
					return f[0]
				}
				return ""
			}
			old := remoteSHA()
			var args []string
			switch {
			case a.Delete:
				args = append(args, ":"+dst)
			default:
				src := ifEmpty(a.Ref, "", wt.Branch)
				if a.Force || a.Expect != "" {
					lease := old
					if a.Expect != "" {
						lease = a.Expect
					}
					args = append(args, "--force-with-lease="+dst+":"+lease)
				}
				args = append(args, src+":"+dst)
			}
			if err := gitx.PushOrigin(gctx, wt.Path, "", args...); err != nil {
				return nil, err
			}
			return map[string]string{"pushed": dst, "old": old, "new": remoteSHA()}, nil
		}},
		{Name: "open_pr", Description: "Open a pull request for your branch through the project's upstream (GitHub PR or GitLab MR).", Schema: `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Title, Body string }
			c.Bind(&a)
			url, err := c.M.OpenPR(ctx, c.Agent.ID, a.Title, a.Body)
			return map[string]string{"url": url}, err
		}},
		{Name: "rebase_onto", Description: "Rebase your branch onto a ref; aborts and reports on conflict.", Schema: `{"type":"object","properties":{"ref":{"type":"string"}},"required":["ref"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Ref string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			wt, err := c.M.DB.AgentWorktree(ctx, c.Agent.ID)
			if err != nil {
				return nil, bad("no worktree")
			}
			if _, err := gitx.Run(ctx, wt.Path, "rebase", a.Ref); err != nil {
				gitx.Run(ctx, wt.Path, "rebase", "--abort")
				return nil, bad("rebase conflict, aborted: %v", err)
			}
			return "rebased", nil
		}},

		// ---- canvas, knowledge, search, time ----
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
				c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, map[string]string{"item_id": it.ID})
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
			c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, map[string]string{"item_id": a.ID})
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
			c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, nil)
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
			c.M.Bus.Publish("canvas.changed", c.Agent.ID, pid, nil)
			return e, err
		}},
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
				a.Config = json.RawMessage(fmt.Sprintf(`{"kind":"once","at":%d}`, time.Now().Add(time.Duration(a.InSecs)*time.Second).UnixMilli()))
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
		{Name: "list_secrets", Description: "Vault secrets+modes. Use meowstro secret run; ask: task_start or 6min+ timeout.", Schema: `{"type":"object"}`, Run: func(ctx context.Context, c *Call) (any, error) {
			return map[string]any{"secrets": c.M.AgentSecrets(ctx, c.Agent), "use": core.SecretUsage}, nil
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

		// ---- orchestration (Purrvisors) ----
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
		{Name: "list_toys", PurrvisorOnly: true, Description: "Toys and presets you may give a kitten via spawn_agent.", Schema: noArgs, Run: toolListToys},
		{Name: "list_models", PurrvisorOnly: true, Description: "Models, efforts and context sizes on an account (default: yours), with the node's kitten defaults.", Schema: `{"type":"object","properties":{"account":{"type":"string"}}}`, Run: toolListModels},
		{Name: "usage_suggestions", PurrvisorOnly: true, Description: "Account moves suggested for your idle kittens (no LLM): {suggestions, skipped}.", Schema: noArgs, Run: toolUsageSuggestions},
		{Name: "switch_account", PurrvisorOnly: true, Description: "Move your idle kitten to another account, keeping its model (new session + recap).", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"account":{"type":"string"}},"required":["agent","account"]}`, Run: toolSwitchAccount},
		{Name: "compact_self", PurrvisorOnly: true, Description: "Queue /compact for yourself; runs after this turn ends.", Schema: noArgs, Run: toolSelfCommand("/compact")},
		{Name: "new_self", PurrvisorOnly: true, Description: "Queue /new for yourself; runs after this turn ends.", Schema: noArgs, Run: toolSelfCommand("/new")},
		{Name: "message_agent", PurrvisorOnly: true, Description: "Message a child you spawned. kind: prompt (default), answer (reply_to) or note. Slash commands (/new, /compact) run in the child.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"text":{"type":"string"},"kind":{"type":"string","enum":["prompt","answer","note"]},"reply_to":{"type":"string","description":"message id replied to"},"assignment":` + assignmentSchema + `},"required":["agent","text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent, Text, Kind string
				ReplyTo           string               `json:"reply_to"`
				Assignment        *core.AssignmentSpec `json:"assignment"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.Kind == "" {
				a.Kind = "prompt"
			}
			if a.Assignment != nil && a.Kind != "prompt" {
				return nil, bad("an assignment needs kind prompt")
			}
			if a.Kind != "prompt" && a.Kind != "answer" && a.Kind != "note" {
				return nil, bad("kind must be prompt, answer or note")
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			if a.Assignment != nil && isSlashCommand(t.Kind, strings.TrimSpace(a.Text)) {
				return nil, bad("a slash command cannot carry an assignment")
			}
			if text := strings.TrimSpace(a.Text); isSlashCommand(t.Kind, text) {
				if err := c.M.Send(ctx, t.ID, text, "user"); err != nil {
					return nil, err
				}
				return map[string]string{"status": "command", "text": text}, nil
			}
			cm, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: t, Kind: a.Kind, Text: a.Text, ReplyTo: a.ReplyTo, Assignment: a.Assignment})
			if err != nil {
				return nil, err
			}
			return map[string]string{"status": "sent", "message_id": cm.ID}, nil
		}},
		{Name: "ack_assignment", PurrvisorOnly: true, Description: "Ack a child's review/research assignment after reading its result (never verifies code).", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"note":{"type":"string"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Agent, Note string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			asg, err := c.M.DB.ActiveAssignment(ctx, t.ID)
			if err != nil {
				return nil, bad("%s has no active assignment", t.Name)
			}
			ack, err := c.M.AckAssignment(ctx, t.ID, asg.ID, c.Agent.Name, a.Note)
			if err != nil {
				return nil, err
			}
			return map[string]any{"assignment_id": ack.ID, "state": ack.State, "ack": ack.Ack}, nil
		}},
		{Name: "review_assignment", PurrvisorOnly: true, Description: "Approve or return (note required) a child's current submission for a supervisor_review requirement. Name assignment id and submission from list_agents; stale pairs are refused.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"assignment":{"type":"string"},"submission":{"type":"integer"},"requirement":{"type":"string"},"decision":{"type":"string","enum":["approve","return"]},"note":{"type":"string"}},"required":["agent","assignment","submission","requirement","decision"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent, Assignment, Requirement, Decision, Note string
				Submission                                     int
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			rv, err := c.M.ReviewAssignment(ctx, &c.Agent, t.ID, a.Assignment, a.Submission, a.Requirement, a.Decision, a.Note)
			if err != nil {
				return nil, err
			}
			v, err := c.M.AssignmentVerificationOf(ctx, t.ID, a.Assignment)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"review": rv, "completion": v.Completion, "verification": v.State}
			if rv.Warning != "" {
				out["warning"] = rv.Warning
			}
			if rv.Delivered != nil {
				out["delivered"] = *rv.Delivered
			}
			return out, nil
		}},
		{Name: "peer_review_assignment", Description: "Decide a peer review that names you: approve, or return with a note.", Schema: `{"type":"object","properties":{"assignment":{"type":"string"},"submission":{"type":"integer"},"requirement":{"type":"string"},"decision":{"type":"string","enum":["approve","return"]},"note":{"type":"string"}},"required":["assignment","submission","requirement","decision"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Assignment, Requirement, Decision, Note string
				Submission                              int
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			rv, err := c.M.PeerReviewAssignment(ctx, c.Agent, a.Assignment, a.Submission, a.Requirement, a.Decision, a.Note)
			if err != nil {
				return nil, err
			}
			asg, err := c.M.DB.GetAssignment(ctx, rv.AssignmentID)
			if err != nil {
				return nil, err
			}
			v, err := c.M.AssignmentVerificationOf(ctx, asg.AgentID, asg.ID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"review": rv, "completion": v.Completion, "verification": v.State}, nil
		}},
		{Name: "read_agent_transcript", PurrvisorOnly: true, Description: "A child's chat, oldest first; last 30 by default. Page with before (seq). Tool results cut to 500 chars unless full.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"before":{"type":"integer","description":"older than this seq"},"since_seq":{"type":"integer","description":"after this seq"},"limit":{"type":"integer","description":"default 30"},"full":{"type":"boolean","description":"untruncated tool results"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent    string
				Before   *int
				SinceSeq *int `json:"since_seq"`
				Limit    int
				Tail     int
				Full     bool
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			limit := a.Limit
			if limit <= 0 {
				limit = a.Tail
			}
			if limit <= 0 {
				limit = 30
			}
			msgs, _, err := c.M.DB.MessagePage(ctx, t.ID, a.SinceSeq, a.Before, limit)
			if err != nil {
				return nil, err
			}
			rows := make([]transcriptRow, 0, len(msgs))
			for _, m := range msgs {
				rows = append(rows, transcriptRow{ID: m.ID, Seq: m.Seq, Role: m.Role, Content: compactContent(m.Role, m.Content, a.Full), CreatedAt: m.CreatedAt, From: m.From})
			}
			return rows, nil
		}},
		{Name: "stop_agent", PurrvisorOnly: true, Description: "Cancel a child agent's current work (archive=true ends it).", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"archive":{"type":"boolean"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent   string
				Archive bool
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			if a.Archive {
				return "archived", c.M.ArchiveAgent(ctx, t.ID)
			}
			c.M.Cancel(t.ID)
			return "stopped", nil
		}},
		{Name: "merge_agent_work", PurrvisorOnly: true, Description: "Merge a child's (or your own) branch into the default branch (asks the user unless you have can_merge).", Schema: `{"type":"object","properties":{"agent":{"type":"string"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Agent string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if c.Agent.WorktreePath != "" && (a.Agent == c.Agent.ID || strings.EqualFold(a.Agent, c.Agent.Name)) {
				t, err = c.Agent, nil // a Purrvisor merges its own branch the same way
			}
			if err != nil {
				return nil, err
			}
			if files, err := c.M.AgentChanges(ctx, t.ID); err == nil && len(files) == 0 {
				return nothingUnmerged(ctx, c, t), nil
			}
			var ps struct {
				CanMerge bool `json:"can_merge"`
			}
			json.Unmarshal(c.Agent.Settings, &ps)
			if !ps.CanMerge {
				f, err := c.M.RequestMergeApproval(ctx, t.ID, c.Agent)
				if err != nil {
					return nil, err
				}
				return map[string]string{"status": "needs_user_approval", "feed_id": f.ID, "note": "No need to call again: when the user answers, the merge runs (if approved) and you are poked with the result."}, nil
			}
			merged, err := c.M.MergeAgent(ctx, t.ID)
			if err == nil && !merged {
				return nothingUnmerged(ctx, c, t), nil
			}
			return "merged", err
		}},
		{Name: "add_project", PurrvisorOnly: true, Description: "Propose adding a project (always asks the user first).", Schema: `{"type":"object","properties":{"name":{"type":"string"},"upstream_url":{"type":"string"}},"required":["upstream_url"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Name        string
				UpstreamURL string `json:"upstream_url"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "question", Title: "Add project " + ifEmpty(a.Name, a.UpstreamURL, "?") + "?", Body: a.UpstreamURL, Options: []string{"Add it", "No"}})
			return map[string]string{"status": "needs_user_approval", "feed_id": f.ID}, err
		}},
	}, append(append(catTools(), workTools()...), backlogTools()...)...)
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

func toolWhoami(ctx context.Context, c *Call) (any, error) {
	var in struct {
		Include []string `json:"include"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, x := range in.Include {
		want[x] = true
	}
	a := c.M.AgentView(ctx, c.Agent)
	model := c.M.AgentModel(ctx, c.Agent)
	if want["all"] {
		mc, md := c.M.Limits(a)
		if a.Kind != "purrvisor" {
			mc, md = 0, 0
		}
		return map[string]any{"agent": a, "model": model, "node": c.M.Cfg.NodeName, "capabilities": c.M.Caps, "max_children": mc, "max_depth": md,
			"relations": catRelations(ctx, c)}, nil
	}
	rel := catRelations(ctx, c)
	purr := a.Kind == "purrvisor"
	var set struct {
		CanMerge bool  `json:"can_merge"`
		CanSpawn *bool `json:"can_spawn"`
	}
	json.Unmarshal(a.Settings, &set)
	caps := map[string]any{"git": c.M.Caps.Git, "gh": c.M.Caps.GH, "browser": c.M.Caps.Browser, "in_container": c.M.Caps.InContainer}
	if c.M.Caps.InContainer {
		caps["docker"] = c.M.Caps.Docker
	}
	m := map[string]any{"id": a.ID, "name": a.Name, "kind": a.Kind, "context_tokens": a.ContextTokens, "capabilities": caps,
		"permissions": map[string]bool{"can_merge": purr && set.CanMerge, "can_spawn": purr && (set.CanSpawn == nil || *set.CanSpawn), "can_message": true, "can_add_projects": purr},
		"projects":    rel["projects"], "model": map[string]string{"provider": model.Provider, "model": model.Model, "effort": model.Effort}}
	window := a.ContextWindow
	if window == 0 && (strings.EqualFold(model.ContextSize, "1m") || strings.Contains(strings.ToLower(model.Model), "1m")) {
		window = 1_000_000
	}
	if window > 0 {
		m["context_window"] = window
	}
	if purr {
		mc, md := c.M.Limits(a)
		m["limits"] = map[string]int{"max_children": mc, "max_depth": md}
	} else {
		m["branch"], m["worktree_path"] = a.Branch, a.WorktreePath
		if a.Changes.Files > 0 {
			m["changes"] = a.Changes
		}
	}
	if a.ParentID != "" {
		m["parent"] = rel["parent"]
	}
	for _, k := range []string{"children", "siblings"} {
		if l, _ := rel[k].([]catBrief); len(l) > 0 {
			m[k] = l
		}
	}
	if want["context"] {
		m["context"] = a.Context
	}
	return m, nil
}

func toolReportDone(ctx context.Context, c *Call) (any, error) {
	var a struct {
		Summary     string
		NeedsReview *bool `json:"needs_review"`
		Evidence    []store.AssignmentEvidence
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	claims, err := core.NormalizeEvidence(a.Evidence)
	if err != nil {
		return nil, err
	}
	changes := c.M.AgentViewFresh(ctx, c.Agent).Changes
	ev := c.M.ReportEvidence(ctx, c.Agent, changes)
	reported := map[string]any{"summary": a.Summary, "needs_review": a.NeedsReview}
	if len(claims) > 0 {
		reported["evidence"] = claims
	}
	asgID, err := c.M.RecordReport(ctx, c.Agent, a.Summary, claims...)
	if err != nil {
		return nil, err
	}
	// the verification is that of the assignment the report landed on, even if a newer one is active now
	ver, err := c.M.ReportVerification(ctx, c.Agent.ID, asgID)
	if err != nil {
		return nil, err
	}
	evidence := evidenceText(ev, ver)
	if cl := claimedText(claims); cl != "" {
		evidence += "\n" + cl
	}
	if sup, ok := supervisor(ctx, c); ok {
		c.M.DB.SetAgentStatus(ctx, c.Agent.ID, "done", firstLine(a.Summary))
		c.M.Bus.Publish("agent.updated", c.Agent.ID, c.Agent.ProjectID, map[string]any{"status": "done"})
		text := fmt.Sprintf("%s finished: %s\n%s", c.Agent.Name, a.Summary, evidence)
		summary := strings.TrimSpace(a.Summary)
		if summary == "" {
			summary = "(no summary)"
		}
		if _, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: sup, Kind: "report", Text: summary, Deliver: text, RecordOnly: !core.WouldNotifyParent(c.Agent, "done")}); err != nil {
			return nil, err
		}
		return map[string]any{"note": "Reported to your Purrvisor " + sup.Name + ".", "reported": reported, "observed": ev, "verification": ver}, nil
	}
	f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "purr", Title: c.Agent.Name + " finished", Body: a.Summary + "\n\n" + evidence})
	if err != nil {
		return nil, err
	}
	if changes.Files > 0 && (a.NeedsReview == nil || *a.NeedsReview) {
		if _, err := c.M.RequestReview(ctx, c.Agent.ID, a.Summary); err != nil {
			return nil, err
		}
	}
	c.M.DB.SetAgentStatus(ctx, c.Agent.ID, "done", firstLine(a.Summary))
	c.M.Bus.Publish("agent.updated", c.Agent.ID, c.Agent.ProjectID, map[string]any{"status": "done"})
	c.M.NotifyParent(ctx, c.Agent, "done", fmt.Sprintf("%s finished: %s", c.Agent.Name, a.Summary))
	return map[string]any{"feed_id": f.ID, "reported": reported, "observed": ev, "verification": ver}, nil
}

// claimedText lists the references a report claims. They are labelled as claims: nothing fetched or checked them.
func claimedText(claims []store.AssignmentEvidence) string {
	if len(claims) == 0 {
		return ""
	}
	parts := make([]string, 0, len(claims))
	for _, c := range claims {
		p := c.Kind + " " + c.Ref
		if c.Note != "" {
			p += " (" + c.Note + ")"
		}
		parts = append(parts, p)
	}
	return "Claimed by the cat, not verified: " + strings.Join(parts, "; ") + "."
}

// evidenceText is the observed part of a report, labelled apart from the agent's own claims. It states what
// was seen (branch, HEAD, dirty files, changes against the base, task exit codes) and the verification state.
func evidenceText(ev core.ReportEvidence, ver core.Verification) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Observed: %s changed vs base (+%d -%d)", plural(ev.ChangesVsBase.Files, "file"), ev.ChangesVsBase.Added, ev.ChangesVsBase.Removed)
	if ev.GitUnavailable != "" {
		fmt.Fprintf(&b, "; git state unavailable (%s)", ev.GitUnavailable)
	} else {
		head := ev.Head
		if len(head) > 7 {
			head = head[:7]
		}
		fmt.Fprintf(&b, "; branch %s at %s, %s uncommitted", ev.Branch, head, plural(ev.DirtyFiles, "file"))
	}
	b.WriteString(".\n")
	reasons := ""
	if len(ver.Reasons) > 0 {
		reasons = " (" + strings.Join(ver.Reasons, "; ") + ")"
	}
	if ver.Superseded {
		fmt.Fprintf(&b, "Assignment #%d superseded; its verification: %s%s.\n", ver.AssignmentSeq, ver.State, reasons)
	} else {
		fmt.Fprintf(&b, "Verification: %s%s.\n", ver.State, reasons)
	}
	if ver.Completion.State != "" {
		fmt.Fprintf(&b, "Completion: %s (submission #%d).", ver.Completion.State, ver.Completion.Submission)
		for _, r := range ver.Completion.Requirements {
			if r.State != "satisfied" {
				fmt.Fprintf(&b, " Pending: %s [%s id=%s] %s", r.Label, r.Type, r.ID, r.State)
				if r.Reason != "" {
					fmt.Fprintf(&b, " (%s)", r.Reason)
				}
				b.WriteString(";")
			}
		}
		if len(ver.Completion.Reasons) > 0 && len(ver.Completion.Requirements) == 0 {
			fmt.Fprintf(&b, " %s.", strings.Join(ver.Completion.Reasons, "; "))
		}
		b.WriteString("\n")
	}
	if ev.ChecksUnavailable != "" {
		fmt.Fprintf(&b, "Checks: unavailable (%s).", ev.ChecksUnavailable)
		return b.String()
	}
	if len(ev.Checks) == 0 {
		b.WriteString("Checks: none observed.")
		return b.String()
	}
	var bound, other []core.CheckRun
	for _, ck := range ev.Checks {
		if ck.AssignmentID != "" && ck.AssignmentID == ver.AssignmentID {
			bound = append(bound, ck)
		} else {
			other = append(other, ck)
		}
	}
	list := func(title string, cks []core.CheckRun) {
		if len(cks) == 0 {
			return
		}
		b.WriteString(title + "\n")
		for _, ck := range cks {
			state := ck.State
			if ck.ExitCode != nil {
				state = fmt.Sprintf("exit %d", *ck.ExitCode)
			}
			fmt.Fprintf(&b, "- task %s: %s, started %s\n", ck.TaskID, state, time.UnixMilli(ck.StartedAt).UTC().Format(time.RFC3339))
		}
	}
	list("Tasks bound to this assignment (commands omitted; only the verification above counts):", bound)
	list("Other tasks, not bound to this assignment (informational; commands omitted):", other)
	return strings.TrimRight(b.String(), "\n")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

type agentRow struct {
	ID         string `json:"ID"`
	Name       string `json:"Name"`
	Kind       string `json:"Kind"`
	Status     string `json:"Status"`
	StatusText string `json:"StatusText,omitempty"`
	Project    string `json:"Project,omitempty"`
	Branch     string `json:"Branch,omitempty"`
	Files      int    `json:"Files,omitempty"`
	// 0 = unknown and omitted. Stored values only: whoami's model-name fallback for the window is not applied here.
	ContextTokens int64 `json:"context_tokens,omitempty"`
	ContextWindow int64 `json:"context_window,omitempty"`
	// Active assignment only: state plus its first reason. Omitted without an assignment.
	Verification       string `json:"verification,omitempty"`
	VerificationReason string `json:"verification_reason,omitempty"`
	// Completion of the active assignment's requirements (incomplete | satisfied | returned), with the assignment id
	// and its current submission number: what review_assignment names. Omitted without an assignment.
	Completion          string       `json:"completion,omitempty"`
	AssignmentID        string       `json:"assignment_id,omitempty"`
	Submission          int          `json:"submission,omitempty"`
	PendingRequirements []pendingReq `json:"pending_requirements,omitempty"`
	// Reuse guidance (fresh | reuse | compact | new | busy) and why. Omitted when unknown.
	Reuse       string `json:"reuse,omitempty"`
	ReuseReason string `json:"reuse_reason,omitempty"`
}

type pendingReq struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	State string `json:"state"`
}

func toolListAgents(ctx context.Context, c *Call) (any, error) {
	all, err := c.M.DB.ListAgents(ctx, "", "", false)
	if err != nil {
		return nil, err
	}
	out := []agentRow{}
	for _, x := range all {
		share := false
		for _, id := range append([]string{x.ProjectID}, x.ProjectIDs...) {
			if id != "" && canAccess(c.Agent, id) {
				share = true
			}
		}
		if !share || x.ID == c.Agent.ID {
			continue
		}
		v := c.M.AgentView(ctx, x)
		ver, hasAsg, err := c.M.ActiveVerification(ctx, x)
		if err != nil {
			return nil, err
		}
		state, reason := ver.State, ""
		if len(ver.Reasons) > 0 {
			reason = ver.Reasons[0]
		}
		row := agentRow{ID: x.ID, Name: x.Name, Kind: x.Kind, Status: x.Status, StatusText: clip(x.StatusText, 120), Project: x.ProjectID,
			Branch: v.Branch, Files: v.Changes.Files, ContextTokens: x.ContextTokens, ContextWindow: x.ContextWindow,
			Verification: state, VerificationReason: reason}
		if hasAsg {
			row.Completion, row.AssignmentID, row.Submission = ver.Completion.State, ver.AssignmentID, ver.Completion.Submission
			for _, r := range ver.Completion.Requirements {
				if r.State != "satisfied" {
					row.PendingRequirements = append(row.PendingRequirements, pendingReq{r.ID, r.Type, r.State})
				}
			}
		}
		if adv := c.M.ReuseAdvice(ctx, x); adv.Advice != "unknown" && x.EndedAt == 0 {
			row.Reuse = adv.Advice
			if adv.Advice != "fresh" && adv.Advice != "reuse" {
				row.ReuseReason = adv.Reason
			}
		}
		out = append(out, row)
	}
	return out, nil
}

func toolAttach(ctx context.Context, c *Call) (any, error) {
	var a struct{ Path, Mime string }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	root := c.Agent.WorktreePath
	if root == "" {
		return nil, bad("no worktree")
	}
	p := filepath.Join(root, a.Path)
	if r, err := filepath.Rel(root, p); err != nil || strings.HasPrefix(r, "..") {
		return nil, bad("path escapes the worktree")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, bad("cannot read file: %v", err)
	}
	if len(b) > 10<<20 {
		return nil, bad("file larger than 10 MiB")
	}
	mime := a.Mime
	if mime == "" {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png":
			mime = "image/png"
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".gif":
			mime = "image/gif"
		case ".svg":
			mime = "image/svg+xml"
		default:
			mime = "application/octet-stream"
		}
	}
	id, err := c.M.DB.PutAttachment(ctx, mime, b)
	return map[string]string{"attachment_id": id}, err
}

func toolScreenshot(ctx context.Context, c *Call) (any, error) {
	var a struct {
		URL           string `json:"url"`
		Width, Height int
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	browser := ""
	for _, b := range []string{"chromium", "chromium-browser", "google-chrome", "chrome", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if strings.HasPrefix(b, "/") {
			if _, err := os.Stat(b); err == nil {
				browser = b
				break
			}
		} else if p, err := exec.LookPath(b); err == nil {
			browser = p
			break
		}
	}
	if browser == "" {
		return nil, bad("no headless browser available on this node (capability browser=false)")
	}
	if a.Width == 0 {
		a.Width = 1280
	}
	if a.Height == 0 {
		a.Height = 800
	}
	dir, err := os.MkdirTemp("", "meowstro-shot-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "s.png")
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, browser, "--headless=new", "--disable-gpu", "--no-sandbox", "--hide-scrollbars",
		fmt.Sprintf("--window-size=%d,%d", a.Width, a.Height), "--screenshot="+out, "--user-data-dir="+filepath.Join(dir, "profile"), a.URL)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("screenshot failed: %v: %s", err, truncate(stderr.String(), 300))
	}
	b, err := os.ReadFile(out)
	if err != nil {
		return nil, fmt.Errorf("screenshot produced no file")
	}
	id, err := c.M.DB.PutAttachment(ctx, "image/png", b)
	return map[string]string{"attachment_id": id}, err
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func toolTaskStatus(ctx context.Context, c *Call) (any, error) {
	var a struct {
		TaskID string `json:"task_id"`
		Lines  int
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	t, err := ownTask(ctx, c, a.TaskID)
	if err != nil {
		return nil, err
	}
	if a.Lines == 0 {
		a.Lines = 20
	}
	out, _, _ := c.M.DB.TaskOutput(ctx, t.ID, 0)
	t = c.M.DecorateTasks([]store.Task{t})[0]
	return map[string]any{"task": t, "last_output": tailLines(core.StripANSI(string(out)), a.Lines)}, nil
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func toolTaskOutput(ctx context.Context, c *Call) (any, error) {
	var a struct {
		TaskID string `json:"task_id"`
		Since  int
		Tail   int
		Grep   string
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	t, err := ownTask(ctx, c, a.TaskID)
	if err != nil {
		return nil, err
	}
	raw, cur, err := c.M.DB.TaskOutput(ctx, t.ID, a.Since)
	if err != nil {
		return nil, err
	}
	text := core.StripANSI(string(raw))
	if a.Grep != "" {
		re, err := regexp.Compile(a.Grep)
		if err != nil {
			return nil, bad("invalid grep regex: %v", err)
		}
		var keep []string
		for _, l := range strings.Split(text, "\n") {
			if re.MatchString(l) {
				keep = append(keep, l)
			}
		}
		text = strings.Join(keep, "\n")
	}
	if a.Tail > 0 {
		text = tailLines(text, a.Tail)
	}
	if len(text) > 30000 {
		text = "…(truncated)\n" + text[len(text)-30000:]
	}
	return map[string]any{"output": text, "cursor": cur, "state": t.State, "exit_code": t.ExitCode}, nil
}

type statRow struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// diffSmall is the size under which get_diff returns the whole patch unasked; diffPatchCap bounds an explicit
// `patch: true`, diffPathCap a `path` request.
const (
	diffSmall    = 3 * 1024
	diffPatchCap = 20 * 1024
	diffPathCap  = 60 * 1024
)

func excluded(p string, globs []string) bool {
	for _, g := range globs {
		if pathMatch(p, g) {
			return true
		}
		if ok, _ := pathpkg.Match(g, p); ok {
			return true
		}
		if ok, _ := pathpkg.Match(g, pathpkg.Base(p)); ok {
			return true
		}
	}
	return false
}

// capDiff cuts a patch at max bytes on a line boundary and says how many lines are left.
func capDiff(d string, max int) string {
	if len(d) <= max {
		return d
	}
	cut := strings.LastIndex(d[:max], "\n")
	if cut < 0 {
		cut = max
	}
	left := strings.Count(d[cut:], "\n") - 1 // d[cut] ends the last kept line
	return d[:cut] + fmt.Sprintf("\n…(cut, %d more lines; use path for one file's patch)", left)
}

func toolGetDiff(ctx context.Context, c *Call) (any, error) {
	var a struct {
		AgentID string `json:"agent_id"`
		Path    string
		Stat    bool
		Patch   bool
		Exclude []string
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	target := c.Agent
	if a.AgentID != "" && a.AgentID != c.Agent.ID {
		t, err := child(ctx, c, a.AgentID)
		if err != nil {
			return nil, err
		}
		target = t
	}
	all, err := c.M.AgentChanges(ctx, target.ID)
	if err != nil {
		return nil, err
	}
	files := []gitx.File{}
	var paths []string
	rows := []statRow{}
	lines := 0
	for _, f := range all {
		if pathMatch(f.Path, a.Path) && !excluded(f.Path, a.Exclude) {
			files = append(files, f)
			paths = append(paths, f.Path)
			rows = append(rows, statRow{f.Path, f.Added, f.Removed})
			lines += f.Added + f.Removed
		}
	}
	if a.Stat {
		return map[string]any{"files": rows}, nil
	}
	if len(files) == 0 {
		return "no changes" + map[bool]string{true: " matching the filter", false: ""}[a.Path != "" || len(a.Exclude) > 0], nil
	}
	d, err := c.M.AgentDiff(ctx, target.ID, "")
	if err != nil {
		return nil, err
	}
	if len(files) != len(all) {
		d = keepDiffFiles(d, paths)
	}
	switch {
	case a.Patch:
		return capDiff(d, diffPatchCap), nil
	case a.Path != "":
		return capDiff(d, diffPathCap), nil
	case len(d) <= diffSmall:
		return d, nil
	}
	return map[string]any{"files": rows, "hint": fmt.Sprintf("%d lines changed in %d files; pass `path` for one file's patch or `patch: true` for the whole patch", lines, len(files))}, nil
}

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

// toolSelfCommand queues a slash command for the calling Purrvisor to run after its turn.
func toolSelfCommand(cmd string) func(ctx context.Context, c *Call) (any, error) {
	return func(ctx context.Context, c *Call) (any, error) {
		if err := c.M.QueueSelfCommand(ctx, c.Agent.ID, cmd); err != nil {
			return nil, err
		}
		return map[string]string{"status": "queued", "note": cmd + " runs after this turn ends, not now: finish with a short note; what you must remember belongs in docs, the canvas or memory."}, nil
	}
}
