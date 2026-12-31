package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"strings"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const taskLimitsKey = "task_limits" // node-local setting {"heavy_slots": n}; never synced

// queuedTask is a heavy task waiting for a slot; start launches its process.
type queuedTask struct {
	taskID, agentID string
	start           func() error
	claim           func() (bool, error) // nil = the task table's queued->running claim; a worker job claims its job row
}

// slotQueue is the heavy-task scheduler state: slots held by running tasks and the waiting queue. Order is FIFO,
// round-robin across cats: the next task is the first queued one of the cat that started a heavy task least recently.
type slotQueue struct {
	launch  sync.Mutex // serializes promotion (claim + process start) against cancelling a queued task
	mu      sync.Mutex
	running map[string]bool
	queue   []*queuedTask
	last    map[string]int64 // agent -> tick of its last start
	tick    int64
}

// orderLocked is the order in which the queued tasks would start (simulated on a copy of the rotation state).
func (q *slotQueue) orderLocked() []*queuedTask {
	last := map[string]int64{}
	for k, v := range q.last {
		last[k] = v
	}
	rest := append([]*queuedTask(nil), q.queue...)
	var out []*queuedTask
	tick := q.tick
	for len(rest) > 0 {
		best := 0
		for i, e := range rest {
			if last[e.agentID] < last[rest[best].agentID] {
				best = i
			}
		}
		e := rest[best]
		tick++
		last[e.agentID] = tick
		out = append(out, e)
		rest = append(rest[:best], rest[best+1:]...)
	}
	return out
}

func (q *slotQueue) add(e *queuedTask) {
	q.mu.Lock()
	q.queue = append(q.queue, e)
	q.mu.Unlock()
}

// remove drops a waiting task; false when it is not waiting.
func (q *slotQueue) remove(taskID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, e := range q.queue {
		if e.taskID == taskID {
			q.queue = append(q.queue[:i], q.queue[i+1:]...)
			return true
		}
	}
	return false
}

// release frees the slot of a finished task.
func (q *slotQueue) release(taskID string) {
	q.mu.Lock()
	delete(q.running, taskID)
	q.mu.Unlock()
}

// take pops the tasks that may start now (marking them as holding a slot) given the slot limit.
func (q *slotQueue) take(slots int) []*queuedTask {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running == nil {
		q.running = map[string]bool{}
		q.last = map[string]int64{}
	}
	var out []*queuedTask
	for len(q.running) < slots && len(q.queue) > 0 {
		e := q.orderLocked()[0]
		for i, x := range q.queue {
			if x == e {
				q.queue = append(q.queue[:i], q.queue[i+1:]...)
				break
			}
		}
		q.tick++
		q.last[e.agentID] = q.tick
		q.running[e.taskID] = true
		out = append(out, e)
	}
	return out
}

// positions maps queued task id -> 1-based start order; counts are (running, queued).
func (q *slotQueue) positions() (map[string]int, int, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	pos := map[string]int{}
	for i, e := range q.orderLocked() {
		pos[e.taskID] = i + 1
	}
	return pos, len(q.running), len(q.queue)
}

// DefaultHeavySlots is the heavy slot limit when the node has no task_limits setting: one heavy run (a full gate,
// a land_work check) at a time, so concurrent gates never compete for the machine and red-gate under load.
const DefaultHeavySlots = 1

// HeavySlots is the node's limit on concurrent heavy tasks (setting task_limits, default DefaultHeavySlots).
func (m *Manager) HeavySlots() int {
	if raw, err := m.DB.GetSetting(context.Background(), taskLimitsKey); err == nil {
		var s struct {
			HeavySlots int `json:"heavy_slots"`
		}
		if json.Unmarshal([]byte(raw), &s) == nil && s.HeavySlots > 0 {
			return s.HeavySlots
		}
	}
	return DefaultHeavySlots
}

// SetHeavySlots changes the limit (1..64); queued tasks start at once when it was raised.
func (m *Manager) SetHeavySlots(ctx context.Context, n int) error {
	if n < 1 || n > 64 {
		return badf("heavy_slots must be 1..64")
	}
	b, _ := json.Marshal(map[string]int{"heavy_slots": n})
	if err := m.DB.SetSetting(ctx, taskLimitsKey, string(b)); err != nil {
		return err
	}
	m.pumpHeavy()
	return nil
}

// TaskSlots is GET /node/task-slots: the heavy slots and how many heavy tasks run and wait. Its keys are in sorted
// order (it replaced a map).
type TaskSlots struct {
	HeavySlots int `json:"heavy_slots"`
	Queued     int `json:"queued"`
	Running    int `json:"running"`
}

// TaskSlots is GET /node/task-slots.
func (m *Manager) TaskSlots() TaskSlots {
	_, running, queued := m.hq.positions()
	return TaskSlots{HeavySlots: m.HeavySlots(), Running: running, Queued: queued}
}

// pumpHeavy starts queued heavy tasks until the slots are full or the queue is empty. A task that cannot start
// frees its slot at once, so the loop goes on with the next one.
func (m *Manager) pumpHeavy() {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return
	}
	m.hq.launch.Lock()
	for {
		batch := m.hq.take(m.HeavySlots())
		if len(batch) == 0 {
			break
		}
		for _, e := range batch {
			m.promote(e)
		}
	}
	m.hq.launch.Unlock()
	m.publishQueuePositions()
}

// promote claims the task row and launches its process; a failure frees the slot and tells the cat.
func (m *Manager) promote(e *queuedTask) {
	ctx := context.Background()
	if e.claim != nil { // an inbound job of a paired node: it shares the node's heavy slots with local tasks
		if ok, err := e.claim(); err != nil || !ok {
			m.hq.release(e.taskID)
			return
		}
		if err := e.start(); err != nil {
			m.hq.release(e.taskID)
		}
		return
	}
	ok, err := m.DB.StartQueuedTask(ctx, e.taskID)
	if err != nil {
		m.hq.release(e.taskID)
		code := -1
		m.DB.FinishTask(ctx, e.taskID, "failed", &code)
		m.publishFailedStart(ctx, e.taskID, code)
		m.failedStart(ctx, e, fmt.Errorf("claim: %w", err))
		return
	}
	if !ok { // cancelled in the meantime
		m.hq.release(e.taskID)
		return
	}
	if err := e.start(); err != nil {
		m.hq.release(e.taskID)
		if !errors.Is(err, errStartHandled) {
			m.failedStart(ctx, e, err)
		}
	}
}

// errStartHandled is returned by a queued task's start when it already ended the task and told the cat (a queued
// landing that cannot go on after re-merging onto a moved default branch): promote frees the slot, no second poke.
var errStartHandled = errors.New("start handled")

// publishFailedStart is the one terminal task.updated of a task that never ran (launchTask publishes its own).
func (m *Manager) publishFailedStart(ctx context.Context, taskID string, code int) {
	m.finishLand(taskID, "failed", code)
	t, err := m.DB.GetTask(ctx, taskID)
	if err != nil {
		return
	}
	pid := m.projectOfAgent(t.AgentID)
	m.Bus.Publish("task.updated", t.AgentID, pid, events.TaskUpdate{TaskID: t.ID, State: t.State, ExitCode: events.Ptr(code)})
	m.publishAssignment(ctx, t.AgentID, pid, t.AssignmentID)
}

// failedStart pokes the cat; the task update itself was published where the task failed.
func (m *Manager) failedStart(ctx context.Context, e *queuedTask, cause error) {
	t, err := m.DB.GetTask(ctx, e.taskID)
	if err != nil {
		return
	}
	m.Poke(t.AgentID, fmt.Sprintf("Background task %q (%s) failed to start: %v.", t.Name, t.ID, cause))
}

// publishQueuePositions tells clients the new positions of the waiting tasks.
func (m *Manager) publishQueuePositions() {
	pos, _, _ := m.hq.positions()
	for id, p := range pos {
		if t, err := m.DB.GetTask(context.Background(), id); err == nil && t.State == "queued" {
			m.Bus.Publish("task.updated", t.AgentID, m.projectOfAgent(t.AgentID), events.TaskUpdate{TaskID: id, State: "queued", QueuePosition: events.Ptr(p)})
		}
	}
}

func (m *Manager) projectOfAgent(agentID string) string {
	if a, err := m.DB.GetAgent(context.Background(), agentID); err == nil {
		return a.ProjectID
	}
	return ""
}

// DecorateTasks sets queue_position on queued tasks.
func (m *Manager) DecorateTasks(ts []store.Task) []store.Task {
	pos, _, _ := m.hq.positions()
	names := map[string]string{}
	for i := range ts {
		if ts[i].State == "queued" {
			ts[i].QueuePos = pos[ts[i].ID]
		}
		if id := ts[i].NodeID; id != "" {
			if _, ok := names[id]; !ok {
				names[id] = id
				if n, err := m.DB.GetNode(context.Background(), id); err == nil {
					names[id] = n.Name
				}
			}
			ts[i].NodeName = names[id]
		}
	}
	return ts
}

// cancelQueued cancels a waiting task (no process). poke tells the cat once.
func (m *Manager) cancelQueued(ctx context.Context, t store.Task, poke bool) bool {
	m.hq.remove(t.ID)
	ok, err := m.DB.CancelQueuedTask(ctx, t.ID)
	if err != nil || !ok {
		return false
	}
	m.finishLand(t.ID, "killed", -1)
	m.Bus.Publish("task.updated", t.AgentID, m.projectOfAgent(t.AgentID), events.TaskUpdate{TaskID: t.ID, State: "killed"})
	m.publishAssignment(ctx, t.AgentID, m.projectOfAgent(t.AgentID), t.AssignmentID)
	if poke {
		m.Poke(t.AgentID, fmt.Sprintf("Background task %q (%s) cancelled while queued.", t.Name, t.ID))
	}
	m.publishQueuePositions()
	return true
}

// cancelAgentQueued cancels every queued task of a cat silently (archive, delete).
func (m *Manager) cancelAgentQueued(ctx context.Context, agentID string) {
	ts, _ := m.DB.ListTasks(ctx, agentID)
	for _, t := range ts {
		if t.State == "queued" {
			m.cancelQueued(ctx, t, false)
		}
	}
}

// isHeavy: explicitly requested, or the command is a check of the cat's active assignment.
func (m *Manager) isHeavy(ctx context.Context, agentID string, asgID *string, spec TaskSpec) bool {
	if spec.Heavy {
		return true
	}
	if asgID == nil {
		return false
	}
	asg, err := m.DB.GetAssignment(ctx, *asgID)
	if err != nil {
		return false
	}
	cmd := strings.TrimSpace(spec.Command)
	for _, c := range asg.Checks {
		if strings.TrimSpace(c.Command) == cmd {
			return true
		}
	}
	return false
}
