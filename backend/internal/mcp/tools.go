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
		{Name: "whoami", Description: "Your identity, the model you run on (provider, model, effort, context size), project(s), worktree, node capabilities and limits.", Schema: noArgs, Run: toolWhoami},
		{Name: "set_status", Description: "Set a short status line shown under your name in the UI.", Schema: `{"type":"object","properties":{"text":{"type":"string"},"state":{"type":"string","enum":["working","waiting","blocked"]}},"required":["text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
		{Name: "report_done", Description: "Declare your work finished. If a Purrvisor supervises you it is notified with your summary and a changes summary, and it reviews and reports to the user; otherwise the summary is posted to the user's feed (with a review item if there are changes).", Schema: `{"type":"object","properties":{"summary":{"type":"string"},"needs_review":{"type":"boolean"}},"required":["summary"]}`, Run: toolReportDone},
		{Name: "list_agents", Description: "Agents working on your project(s) (to avoid collisions).", Schema: `{"type":"object","properties":{"project":{"type":"string"}}}`, Run: toolListAgents},

		// ---- talking to the user ----
		{Name: "ask_user", Description: "Ask for a decision or information you cannot work out yourself. If a Purrvisor supervises you the question goes to it (it answers with message_agent, or escalates to the user); otherwise it becomes a Hairball in the user's Needs-you feed. Returns immediately; the answer arrives later as a notification. Don't ask for permission to run commands or edit files, just do the work.", Schema: `{"type":"object","properties":{"question":{"type":"string","description":"Plain text, no markdown."},"body":{"type":"string","description":"markdown details"},"options":{"type":"array","items":{"type":"string"}},"attachments":{"type":"array","items":{"type":"string"},"description":"attachment ids"}},"required":["question"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
				return map[string]string{"note": "Question sent to your Purrvisor " + sup.Name + ". End your turn or continue other work; the answer will arrive as a notification."}, nil
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "question", Title: a.Question, Body: a.Body, Options: a.Options, Attachments: a.Attachments})
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID, "note": "Question posted for the user. End your turn or continue other work; the answer will arrive as a notification."}, nil
		}},
		{Name: "post_to_feed", Description: "Post a progress update to the user's Purrs feed: post_purr(markdown, title?). Informational, never blocks; use ask_user for answers.", Schema: `{"type":"object","properties":{"markdown":{"type":"string","description":"The update text, in markdown. Required; the argument is named markdown, not text or message."},"title":{"type":"string","description":"Plain text, no markdown."},"attachments":{"type":"array","items":{"type":"string"},"description":"attachment_ids from attach_file or screenshot."}},"required":["markdown"],"additionalProperties":false}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
		{Name: "post_purr", Description: "Post a progress update to the user's Purrs feed: post_purr(markdown, title?). Informational, never blocks; use ask_user for answers.", Schema: `{"type":"object","properties":{"markdown":{"type":"string","description":"The update text, in markdown. Required; the argument is named markdown, not text or message."},"title":{"type":"string","description":"Plain text, no markdown."},"attachments":{"type":"array","items":{"type":"string"},"description":"attachment_ids from attach_file or screenshot."}},"required":["markdown"],"additionalProperties":false}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
		{Name: "request_review", Description: "Ask for your current worktree changes to be reviewed. If a Purrvisor supervises you it gets the message and the changed-file summary (it reviews with get_diff and forwards to the user only what needs them); otherwise a diff item is posted to the user's feed to approve, comment on or discard.", Schema: `{"type":"object","properties":{"message":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
		{Name: "attach_file", Description: "Store an image or file from your worktree as an attachment; returns an attachment_id to use in ask_user / post_to_feed.", Schema: `{"type":"object","properties":{"path":{"type":"string"},"mime":{"type":"string"}},"required":["path"]}`, Run: toolAttach},
		{Name: "screenshot", Description: "Capture a screenshot of a URL (needs a headless browser on this node). Returns an attachment_id.", Schema: `{"type":"object","properties":{"url":{"type":"string"},"width":{"type":"integer"},"height":{"type":"integer"}},"required":["url"]}`, Run: toolScreenshot},

		// ---- background tasks ----
		{Name: "task_start", Description: "Start a long-running command in a background terminal in your worktree and return immediately. You are notified when it exits (or on wake_on triggers). Do not sleep or poll.", Schema: `{"type":"object","properties":{"name":{"type":"string"},"command":{"type":"string"},"cwd":{"type":"string"},"wake_on":{"type":"object","properties":{"exit":{"type":"boolean"},"match":{"type":"string","description":"regex on output"},"idle_secs":{"type":"integer"},"timeout_secs":{"type":"integer"}}},"detached":{"type":"boolean","description":"keep running after you finish (e.g. dev server)"}},"required":["command"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var s core.TaskSpec
			if err := c.Bind(&s); err != nil {
				return nil, err
			}
			t, err := c.M.StartTask(ctx, c.Agent.ID, s)
			if err != nil {
				return nil, err
			}
			return map[string]any{"task_id": t.ID, "name": t.Name, "state": t.State}, nil
		}},
		{Name: "terminal_send", Description: "Type into your shared terminal on the project canvas (a real shell in your worktree that the user can watch and use too) and return what it printed. enter=true (default) presses Enter after text; send raw control characters such as \u0003 (Ctrl-C) with enter=false. Waits until the output goes quiet (or wait_secs, default 3, max 60). Use it for interactive or long-lived work you want to share with the user; for one-off commands your normal shell is simpler. The terminal is created on first use.", Schema: `{"type":"object","properties":{"text":{"type":"string"},"enter":{"type":"boolean"},"wait_secs":{"type":"integer"},"item_id":{"type":"string","description":"canvas terminal item (default: your own)"}},"required":["text"]}`, Run: toolTerminalSend},
		{Name: "terminal_read", Description: "Read the recent output of your shared canvas terminal (including what the user typed there).", Schema: `{"type":"object","properties":{"lines":{"type":"integer","description":"default 60"},"item_id":{"type":"string"}}}`, Run: toolTerminalRead},
		{Name: "task_list", Description: "Your background tasks.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			return c.M.DB.ListTasks(ctx, c.Agent.ID)
		}},
		{Name: "task_status", Description: "State, exit code and last output lines of a task.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"},"lines":{"type":"integer"}},"required":["task_id"]}`, Run: toolTaskStatus},
		{Name: "task_output", Description: "Read task output incrementally: pass the returned cursor as `since` to get only new output.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"},"since":{"type":"integer"},"tail":{"type":"integer","description":"only the last N lines"},"grep":{"type":"string","description":"only matching lines (regex)"}},"required":["task_id"]}`, Run: toolTaskOutput},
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
		{Name: "task_wait", Description: "Wait (max 60s) for a task to finish. Discouraged: prefer ending your turn and waiting for the notification.", Schema: `{"type":"object","properties":{"task_id":{"type":"string"},"timeout_secs":{"type":"integer"}},"required":["task_id"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
				if t.State != "running" || time.Now().After(deadline) {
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
		{Name: "get_diff", Description: "Unified diff and changed-file list of a worktree against its base.", Schema: `{"type":"object","properties":{"agent_id":{"type":"string","description":"Purrvisors: a child agent"},"path":{"type":"string"}}}`, Run: toolGetDiff},
		{Name: "sync_upstream", Description: "Fetch the project's upstream into this node's replica.", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			return "synced", c.M.SyncProject(ctx, c.Agent.ProjectID)
		}},
		{Name: "push_branch", Description: "Push your branch to the upstream (origin).", Schema: noArgs, Run: func(ctx context.Context, c *Call) (any, error) {
			wt, err := c.M.DB.AgentWorktree(ctx, c.Agent.ID)
			if err != nil {
				return nil, bad("no worktree")
			}
			_, err = gitx.Run(ctx, wt.Path, "push", "-u", "origin", wt.Branch)
			return "pushed " + wt.Branch, err
		}},
		{Name: "open_pr", Description: "Open a pull request for your branch through the project's upstream (GitHub).", Schema: `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
		{Name: "canvas_list", Description: "Canvas items and edges of a project.", Schema: `{"type":"object","properties":{"project":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			pid, err := projectArg(ctx, c)
			if err != nil {
				return nil, err
			}
			items, edges, err := c.M.DB.Canvas(ctx, pid)
			out := map[string]any{"items": items, "edges": edges}
			for _, it := range items {
				if it.Type == "terminal" {
					out["terminal_note"] = "Terminal items are live shells shared with the user: type into one with terminal_send(text, item_id) and read it with terminal_read(item_id); omit item_id to use your own terminal."
					break
				}
			}
			return out, err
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
		{Name: "search", Description: "Full-text search across agents, messages, feed and projects.", Schema: `{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Query string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			return c.M.DB.Search(ctx, a.Query, 20)
		}},
		{Name: "schedule_wakeup", Description: "Poke yourself later instead of sleeping: after in_secs seconds, with a note.", Schema: `{"type":"object","properties":{"in_secs":{"type":"integer"},"note":{"type":"string"}},"required":["in_secs","note"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				InSecs int `json:"in_secs"`
				Note   string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			w, err := c.M.ScheduleWakeup(ctx, c.Agent.ID, time.Now().Add(time.Duration(a.InSecs)*time.Second), a.Note)
			return w, err
		}},
		{Name: "create_boop", Description: "Create a boop for yourself: a standing trigger that pokes you with the prompt. source node_start (default): about 5 s after every node start (use it to check which cats need to continue); source schedule: config {kind: once|daily|weekly|interval, ...}. Returns the boop.", Schema: `{"type":"object","properties":{"name":{"type":"string"},"source":{"type":"string","enum":["node_start","schedule"]},"config":{"type":"object"},"prompt":{"type":"string"}},"required":["prompt"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Name   string
				Source string
				Config json.RawMessage
				Prompt string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.Source == "" {
				a.Source = "node_start"
			}
			if a.Name == "" {
				a.Name = c.Agent.Name + " boop"
			}
			return c.M.CreateBoop(ctx, core.BoopSpec{Name: a.Name, AgentID: c.Agent.ID, Source: a.Source, Config: a.Config, Prompt: &a.Prompt})
		}},
		{Name: "list_boops", Description: "List your boops: [{id, name, source, config, prompt, enabled, next_fire_at, last_fired_at, fire_count, last_error}].", Schema: `{"type":"object","properties":{}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			all, err := c.M.DB.ListBoops(ctx)
			mine := []store.Boop{}
			for _, b := range all {
				if b.AgentID == c.Agent.ID {
					mine = append(mine, b)
				}
			}
			return mine, err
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
			if err := c.M.DB.DeleteBoop(ctx, a.ID); err != nil {
				return nil, err
			}
			return "ok", nil
		}},
		{Name: "cancel_wakeup", Description: "Cancel a scheduled wake-up.", Schema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ ID string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			return "ok", c.M.DB.CancelWakeup(ctx, a.ID, c.Agent.ID)
		}},
		{Name: "approve", Description: "Permission prompt tool: asks the user to allow a tool call (used by the provider, not by you).", Schema: `{"type":"object","properties":{"tool_name":{"type":"string"},"input":{"type":"object"}},"required":["tool_name"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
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
		{Name: "spawn_agent", PurrvisorOnly: true, Description: "Spawn a kitten in its own worktree. enabled_toys is required: the tools the kitten gets (see list_toys; whoami, ask_user, set_status and report_done are always on, so [] means essentials only). Optional model/effort/context_size (see list_models); without them the kitten gets the node's defaults. notify_on: done (default) | question | all | none.", Schema: spawnSchema, Run: toolSpawnAgent},
		{Name: "list_toys", PurrvisorOnly: true, Description: "The tools you may give a kitten through spawn_agent's enabled_toys (the user's Toybox limits what is offered).", Schema: noArgs, Run: toolListToys},
		{Name: "list_models", PurrvisorOnly: true, Description: "Models, effort levels and context sizes a kitten can use on an account (default: your own), plus the node's defaults for kittens.", Schema: `{"type":"object","properties":{"account":{"type":"string"}}}`, Run: toolListModels},
		{Name: "message_agent", PurrvisorOnly: true, Description: "Send a message to an agent you spawned. It is recorded as a message from you (the user can browse it) and the recipient sees who sent it. kind: prompt (default; an instruction), answer (to a question it asked; pass reply_to) or note (FYI).", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"text":{"type":"string"},"kind":{"type":"string","enum":["prompt","answer","note"]},"reply_to":{"type":"string","description":"id of the cat message you are replying to"}},"required":["agent","text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent, Text, Kind string
				ReplyTo           string `json:"reply_to"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.Kind == "" {
				a.Kind = "prompt"
			}
			if a.Kind != "prompt" && a.Kind != "answer" && a.Kind != "note" {
				return nil, bad("kind must be prompt, answer or note")
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			cm, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: t, Kind: a.Kind, Text: a.Text, ReplyTo: a.ReplyTo})
			if err != nil {
				return nil, err
			}
			return map[string]string{"status": "sent", "message_id": cm.ID}, nil
		}},
		{Name: "read_agent_transcript", PurrvisorOnly: true, Description: "Read a child agent's recent chat.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"since_seq":{"type":"integer"},"tail":{"type":"integer"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent    string
				SinceSeq int `json:"since_seq"`
				Tail     int
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			msgs, err := c.M.DB.ListMessages(ctx, t.ID, a.SinceSeq, 0)
			if a.Tail > 0 && len(msgs) > a.Tail {
				msgs = msgs[len(msgs)-a.Tail:]
			}
			return msgs, err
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
		{Name: "merge_agent_work", PurrvisorOnly: true, Description: "Merge a child's branch into the project's default branch (permission 'can_merge' required, otherwise asks the user).", Schema: `{"type":"object","properties":{"agent":{"type":"string"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Agent string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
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
	}, catTools()...)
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
	a := c.M.AgentView(ctx, c.Agent)
	mc, md := 0, 0
	if a.Kind == "purrvisor" {
		mc, md = 4, 1
	}
	return map[string]any{"agent": a, "model": c.M.AgentModel(ctx, c.Agent), "node": c.M.Cfg.NodeName, "capabilities": c.M.Caps, "max_children": mc, "max_depth": md,
		"relations": catRelations(ctx, c)}, nil
}

func toolReportDone(ctx context.Context, c *Call) (any, error) {
	var a struct {
		Summary     string
		NeedsReview *bool `json:"needs_review"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	view := c.M.AgentViewFresh(ctx, c.Agent)
	changes := view.Changes
	if sup, ok := supervisor(ctx, c); ok {
		c.M.DB.SetAgentStatus(ctx, c.Agent.ID, "done", firstLine(a.Summary))
		c.M.Bus.Publish("agent.updated", c.Agent.ID, c.Agent.ProjectID, map[string]any{"status": "done"})
		text := fmt.Sprintf("%s finished: %s", c.Agent.Name, a.Summary)
		if changes.Files > 0 {
			text += fmt.Sprintf(" (changes: %s, branch %s, review with get_diff)", changeSummary(changes), view.Branch)
		} else {
			text += " (" + nothingUnmergedText(ctx, c, c.Agent) + ", no need to review)"
		}
		summary := strings.TrimSpace(a.Summary)
		if summary == "" {
			summary = "(no summary)"
		}
		if _, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: sup, Kind: "report", Text: summary, Deliver: text, RecordOnly: !core.WouldNotifyParent(c.Agent, "done")}); err != nil {
			return nil, err
		}
		return map[string]string{"note": "Reported to your Purrvisor " + sup.Name + "."}, nil
	}
	f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "purr", Title: c.Agent.Name + " finished", Body: a.Summary})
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
	return map[string]string{"feed_id": f.ID}, nil
}

func toolListAgents(ctx context.Context, c *Call) (any, error) {
	all, err := c.M.DB.ListAgents(ctx, "", "", false)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID, Name, Kind, Status, StatusText, Project, Branch string
		Files                                               int
	}
	var out []row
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
		out = append(out, row{x.ID, x.Name, x.Kind, x.Status, x.StatusText, x.ProjectID, v.Branch, v.Changes.Files})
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

func toolGetDiff(ctx context.Context, c *Call) (any, error) {
	var a struct {
		AgentID string `json:"agent_id"`
		Path    string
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
	files, err := c.M.AgentChanges(ctx, target.ID)
	if err != nil {
		return nil, err
	}
	d, err := c.M.AgentDiff(ctx, target.ID, a.Path)
	if len(d) > 60000 {
		d = d[:60000] + "\n…(truncated)"
	}
	return map[string]any{"files": files, "diff": d}, err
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
