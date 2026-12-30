package mcp

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// taskTools is the registry area for background tasks and the shared canvas terminal.
func taskTools() []Tool {
	return []Tool{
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
	}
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
