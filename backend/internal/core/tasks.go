package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// WakeOn selects when a background task pokes its agent.
type WakeOn struct {
	Exit        *bool  `json:"exit,omitempty"`
	Match       string `json:"match,omitempty"`
	IdleSecs    int    `json:"idle_secs,omitempty"`
	TimeoutSecs int    `json:"timeout_secs,omitempty"`
}

// TaskSpec starts a background task.
type TaskSpec struct {
	Name     string `json:"name"`
	Command  string `json:"command"`
	Cwd      string `json:"cwd"`
	WakeOn   WakeOn `json:"wake_on"`
	Detached bool   `json:"detached"`
	Heavy    bool   `json:"heavy"`
	Node     string `json:"node"` // worker node (name or id) to run on; ""/"local" = here

	retryOf string   // set by RetryTask: this placed task replaces that one (see startPlaced)
	land    *landRun // set by StartLand: runs in the land worktree, binds to no assignment, finishLand acts on its end
}

const maxTasksPerAgent = 8

// StartTask runs a command in a PTY in the agent's worktree without blocking the agent.
func (m *Manager) StartTask(ctx context.Context, agentID string, spec TaskSpec) (store.Task, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return store.Task{}, err
	}
	if spec.Command == "" {
		return store.Task{}, badf("command is required")
	}
	if a.TasksRunning >= maxTasksPerAgent {
		return store.Task{}, badf("too many running tasks (max %d)", maxTasksPerAgent)
	}
	cwd := m.agentCwd(a)
	if spec.Cwd != "" {
		cwd = resolveInside(cwd, spec.Cwd)
	}
	if spec.land != nil {
		cwd, spec.Node = spec.land.wt, ""
	}
	if spec.Name == "" {
		spec.Name = truncate(strings.Fields(spec.Command)[0], 24)
	}
	if spec.WakeOn.Exit == nil && spec.WakeOn.Match == "" && spec.WakeOn.IdleSecs == 0 && spec.WakeOn.TimeoutSecs == 0 {
		t := true
		spec.WakeOn.Exit = &t
	}
	var re *regexp.Regexp
	if spec.WakeOn.Match != "" {
		if re, err = regexp.Compile(spec.WakeOn.Match); err != nil {
			return store.Task{}, badf("invalid match regex: %v", err)
		}
	}
	env, err := m.AccountEnv(ctx, a.AccountID, false)
	if err != nil {
		return store.Task{}, err
	}
	wake, _ := json.Marshal(spec.WakeOn)
	var asgID *string
	if id, err := m.turnAssignmentID(ctx, agentID); err == nil && id != "" && spec.land == nil {
		asgID = &id
	}
	startHead, startDirty := m.revisionNow(ctx, a)
	if wn, local, err := m.placementNode(ctx, spec.Node); err != nil {
		return store.Task{}, err
	} else if !local {
		return m.startPlaced(ctx, a, spec, wn, cwd, asgID, startHead, startDirty)
	}
	heavy := m.isHeavy(ctx, agentID, asgID, spec)
	nt := store.Task{AgentID: agentID, Name: spec.Name, Command: spec.Command, Cwd: cwd, WakeOn: wake, Detached: spec.Detached,
		AssignmentID: asgID, HeadStart: startHead, DirtyStart: startDirty, Heavy: heavy}
	if heavy {
		nt.State = "queued"
	}
	t, err := m.DB.CreateTask(ctx, nt)
	if err != nil {
		return t, err
	}
	if spec.land != nil {
		m.registerLand(t.ID, spec.land)
	}
	if !heavy {
		return t, m.launchTask(ctx, a, t, spec, re, env)
	}
	m.hq.add(&queuedTask{taskID: t.ID, agentID: agentID, start: func() error {
		if spec.land != nil {
			if err := m.prepareLand(context.Background(), t.ID, spec.land); err != nil {
				return err
			}
			if c := spec.land.check; c != spec.Command { // re-chosen from the re-merged diff
				if err := m.DB.SetTaskCommand(context.Background(), t.ID, c); err != nil {
					code := -1
					m.DB.FinishTask(context.Background(), t.ID, "failed", &code)
					m.publishFailedStart(context.Background(), t.ID, code)
					return fmt.Errorf("record re-chosen check: %w", err)
				}
				spec.Command = c
			}
		}
		h, d := m.revisionNow(context.Background(), a) // the run starts now, not when it was queued
		if err := m.DB.SetTaskStartRevision(context.Background(), t.ID, h, d); err != nil {
			// never launch with the revision of the enqueue time
			code := -1
			m.DB.FinishTask(context.Background(), t.ID, "failed", &code)
			m.publishFailedStart(context.Background(), t.ID, code)
			return fmt.Errorf("record start revision: %w", err)
		}
		return m.launchTask(context.Background(), a, t, spec, re, env)
	}})
	m.Bus.Publish("task.updated", agentID, a.ProjectID, events.TaskUpdate{TaskID: t.ID, State: "queued"})
	m.pumpHeavy()
	cur, err := m.DB.GetTask(ctx, t.ID)
	if err != nil {
		return t, err
	}
	return m.DecorateTasks([]store.Task{cur})[0], nil
}

// launchTask starts the process of a task whose row is already running; its timers start here. A heavy task
// frees its slot when it ends.
func (m *Manager) launchTask(ctx context.Context, a store.Agent, t store.Task, spec TaskSpec, re *regexp.Regexp, env []string) error {
	agentID := a.ID

	cmd := exec.Command("sh", "-c", spec.Command)
	cmd.Dir = t.Cwd
	cmd.Env = append(m.withProjectCredential(ctx, a, m.withAttribution(ctx, a, env)), "TERM=xterm-256color", "MEOWSTRO_TASK_ID="+t.ID)

	tw := m.taskOutput(ctx, a, t.ID) // output is stored through the sink (vault values masked, held-back tail until it can be decided)
	var (
		pmu      sync.Mutex
		pending  []byte
		window   string // rolling text for regex matching
		matched  bool
		idleT    clock.Timer
		started  = time.Now()
		finished bool
	)
	flush := func() {
		tw.flush(func() []byte { // lock order: taskOut.mu, then pmu
			pmu.Lock()
			defer pmu.Unlock()
			data := pending
			pending = nil
			return data
		})
	}
	poke := func(reason string) {
		out, _, _ := m.DB.TaskOutput(context.Background(), t.ID, 0)
		cur, _ := m.DB.GetTask(context.Background(), t.ID)
		text := fmt.Sprintf("Background task %q (%s) %s.\nLast output:\n%s\n(Use task_output with task_id=%s for more.)",
			spec.Name, t.ID, reason, lastLines(StripANSI(string(out)), 40), t.ID)
		_ = cur
		m.Poke(agentID, text)
	}
	resetIdle := func() {
		if spec.WakeOn.IdleSecs <= 0 {
			return
		}
		pmu.Lock()
		defer pmu.Unlock()
		if idleT != nil {
			idleT.Stop()
		}
		idleT = m.clk.AfterFunc(time.Duration(spec.WakeOn.IdleSecs)*time.Second, func() {
			pmu.Lock()
			f := finished
			pmu.Unlock()
			if !f {
				flush()
				poke(fmt.Sprintf("has been idle for %ds", spec.WakeOn.IdleSecs))
			}
		})
	}

	p, err := StartPTY(cmd, func(b []byte) {
		pmu.Lock()
		pending = append(pending, b...)
		if re != nil && !matched {
			window += string(b)
			if len(window) > 16384 {
				window = window[len(window)-16384:]
			}
			if re.MatchString(StripANSI(window)) {
				matched = true
				go func() {
					time.Sleep(200 * time.Millisecond)
					flush()
					poke(fmt.Sprintf("output matched /%s/", spec.WakeOn.Match))
				}()
			}
		}
		pmu.Unlock()
		resetIdle()
	}, func(code int, killed bool) {
		// A heavy task frees its slot as soon as the process is gone, a land check only after finishLand moved (or
		// left) the default branch: the next queued landing must see the outcome when it re-merges at start.
		land := m.isLandTask(t.ID)
		if t.Heavy && !land {
			m.hq.release(t.ID)
		}
		pmu.Lock()
		finished = true
		if idleT != nil {
			idleT.Stop()
		}
		pmu.Unlock()
		tw.final()
		flush()
		state := "exited"
		switch {
		case killed:
			state = "killed"
		case code != 0:
			state = "failed"
		}
		endHead, endDirty := m.revisionNow(context.Background(), a)
		m.DB.SetTaskEndRevision(context.Background(), t.ID, endHead, endDirty)
		// From FinishTask (TasksRunning drops) until the exit notification is queued the cat looks idle with no
		// tasks, and any watch evaluation in between (an agent.updated, a scheduler tick, the loop going idle)
		// would fire cat_idle / project_idle before the wake turn. finishing keeps loopBusy true over the window.
		r := m.runnerFor(agentID)
		r.mu.Lock()
		r.finishing++
		r.mu.Unlock()
		m.DB.FinishTask(context.Background(), t.ID, state, &code)
		if m.taskHook != nil {
			m.taskHook("finished", t.ID)
		}
		// The exit notification is queued before task.updated goes out: an idle boop judged on that event must
		// see the cat's pending turn (loopBusy), not a cat that looks idle for the few ms in between.
		m.finishLand(t.ID, state, code) // a land task tells its outcome (and cleans up) here
		if t.Heavy && land {
			m.hq.release(t.ID)
		}
		if spec.WakeOn.Exit != nil && *spec.WakeOn.Exit && !killed {
			poke(fmt.Sprintf("finished with exit code %d after %s", code, time.Since(started).Round(time.Second)))
		}
		r.mu.Lock()
		r.finishing--
		r.mu.Unlock()
		m.Bus.Publish("task.updated", agentID, a.ProjectID, events.TaskUpdate{TaskID: t.ID, State: state, ExitCode: events.Ptr(code)})
		m.publishAssignment(context.Background(), agentID, a.ProjectID, t.AssignmentID)
		if t.AssignmentID != nil && state != "exited" {
			m.maybeEscalate(context.Background(), a, *t.AssignmentID)
		}
		m.mu.Lock()
		delete(m.ptys, t.ID)
		delete(m.ptyMask, t.ID)
		m.mu.Unlock()
		if t.Heavy {
			m.pumpHeavy()
		}
	})
	if err != nil {
		code := 127
		if t.Heavy {
			m.hq.release(t.ID) // slots reflect the release before the final notification
		}
		m.DB.FinishTask(ctx, t.ID, "failed", &code)
		m.finishLand(t.ID, "failed", code)
		m.publishAssignment(ctx, agentID, a.ProjectID, t.AssignmentID)
		m.Bus.Publish("task.updated", agentID, a.ProjectID, events.TaskUpdate{TaskID: t.ID, State: "failed", ExitCode: events.Ptr(code)})
		return fmt.Errorf("start task: %w", err)
	}
	m.mu.Lock()
	m.ptys[t.ID] = p
	m.ptyMask[t.ID] = ShellMask{Project: vault.Project(a)}
	m.mu.Unlock()
	// periodic flush of output to the DB
	go func() {
		tk := time.NewTicker(250 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-tk.C:
				flush()
			case <-p.Done():
				return
			}
		}
	}()
	if spec.WakeOn.TimeoutSecs > 0 {
		go func() {
			select {
			case <-m.clk.After(time.Duration(spec.WakeOn.TimeoutSecs) * time.Second):
				flush()
				poke(fmt.Sprintf("is still running after %ds", spec.WakeOn.TimeoutSecs))
			case <-p.Done():
			}
		}()
	}
	m.Bus.Publish("task.updated", agentID, a.ProjectID, events.TaskUpdate{TaskID: t.ID, State: "running"})
	return nil
}

// StopTask terminates a running task.
func (m *Manager) StopTask(taskID string) error {
	m.mu.Lock()
	p := m.ptys[taskID]
	m.mu.Unlock()
	if p == nil {
		if t, err := m.DB.GetTask(context.Background(), taskID); err == nil && t.NodeID != "" && t.State == "running" {
			return m.stopPlaced(t)
		}
		// Serialized with promotion: afterwards the task is either cancelled, or its process is registered.
		m.hq.launch.Lock()
		if t, err := m.DB.GetTask(context.Background(), taskID); err == nil && t.State == "queued" {
			if m.cancelQueued(context.Background(), t, true) {
				m.hq.launch.Unlock()
				return nil
			}
		}
		m.mu.Lock()
		p = m.ptys[taskID]
		m.mu.Unlock()
		m.hq.launch.Unlock() // not while killing: the exit callback pumps the queue
		if p == nil {
			return badf("task is not running")
		}
	}
	p.Kill()
	return nil
}

// TaskInput writes to a running task's terminal.
func (m *Manager) TaskInput(taskID, text string) error {
	m.mu.Lock()
	p := m.ptys[taskID]
	m.mu.Unlock()
	if p == nil {
		return badf("task is not running")
	}
	_, err := p.Write([]byte(text))
	return err
}

// PTY returns a live pty (task, login or shell) by id.
func (m *Manager) PTY(id string) *PTY {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ptys[id]
}

// killAgentTasks stops non-detached running tasks of an agent.
func (m *Manager) killAgentTasks(ctx context.Context, agentID string) {
	ts, _ := m.DB.ListTasks(ctx, agentID)
	for _, t := range ts {
		if t.State == "queued" {
			m.cancelQueued(ctx, t, false)
		} else if t.State == "running" && !t.Detached {
			m.StopTask(t.ID)
		}
	}
}

// StartShell starts an interactive shell pty (login terminals, worktree terminals) and returns its id.
func (m *Manager) StartShell(mask ShellMask, env []string, cwd string, argv ...string) (string, error) {
	if len(argv) == 0 {
		argv = []string{"sh"}
	}
	id := store.NewID()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = append(env, "TERM=xterm-256color")
	p, err := StartPTY(cmd, nil, func(code int, killed bool) {
		m.mu.Lock()
		delete(m.ptys, id)
		delete(m.ptyMask, id)
		m.mu.Unlock()
		slog.Info("shell exited", "pty", id, "code", code, "killed", killed)
	})
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.ptys[id] = p
	m.ptyMask[id] = mask
	m.mu.Unlock()
	return id, nil
}
