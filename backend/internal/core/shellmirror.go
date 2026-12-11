package core

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// An agent's built-in shell tool (Claude's Bash) runs inside the provider process, outside our PTYs.
// To keep that activity visible we mirror every command and its output into one read-only "Shell" task
// per agent and pin it to the project canvas as a terminal card.

const ShellTaskCommand = "(agent shell)"

type shellMirror struct {
	mu       sync.Mutex
	taskID   string
	onCanvas bool
}

var shellMirrors sync.Map // agentID → *shellMirror

func (m *Manager) shellTask(ctx context.Context, a store.Agent) (string, error) {
	v, _ := shellMirrors.LoadOrStore(a.ID, &shellMirror{})
	sm := v.(*shellMirror)
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if sm.taskID == "" {
		ts, _ := m.DB.ListTasks(ctx, a.ID)
		for _, t := range ts {
			if t.Command == ShellTaskCommand {
				sm.taskID, sm.onCanvas = t.ID, true // an earlier run already pinned it
				break
			}
		}
	}
	if sm.taskID == "" {
		t, err := m.DB.CreateTask(ctx, store.Task{AgentID: a.ID, Name: "Shell", Command: ShellTaskCommand, Cwd: m.agentCwd(a), Detached: true})
		if err != nil {
			return "", err
		}
		zero := 0
		m.DB.FinishTask(ctx, t.ID, "exited", &zero)
		sm.taskID = t.ID
		m.Bus.Publish("task.updated", a.ID, a.ProjectID, map[string]any{"task_id": t.ID, "state": "exited"})
	}
	if !sm.onCanvas && a.ProjectID != "" {
		items, _, _ := m.DB.Canvas(ctx, a.ProjectID)
		n := len(items)
		data, _ := json.Marshal(map[string]string{"agent_id": a.ID, "task_id": sm.taskID, "title": a.Name + " · shell"})
		_, err := m.DB.CreateCanvasItem(ctx, store.CanvasItem{ProjectID: a.ProjectID, Type: "terminal", X: float64(40 + (n%3)*460), Y: float64(40 + (n/3)*280), W: 420, H: 240, Data: data})
		if err == nil {
			sm.onCanvas = true
			m.Bus.Publish("canvas.changed", a.ID, a.ProjectID, map[string]string{"task_id": sm.taskID})
		}
	}
	return sm.taskID, nil
}

// mirrorShell appends text to the agent's mirrored shell terminal.
func (m *Manager) mirrorShell(ctx context.Context, a store.Agent, text string) {
	id, err := m.shellTask(ctx, a)
	if err != nil {
		return
	}
	if seq, err := m.DB.AppendTaskOutput(ctx, id, []byte(text)); err == nil {
		m.Bus.Publish("task.output", a.ID, a.ProjectID, map[string]any{"task_id": id, "seq": seq})
	}
}
