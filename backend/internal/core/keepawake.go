package core

import (
	"context"
	"os"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core/keepawake"
)

const keepAwakeKey = "keep_awake" // node-local setting "0" | "1"; absent = on; never synced

// initKeepAwake builds the keep-awake service and the goroutine that pokes it when a cat or task changes state.
func (m *Manager) initKeepAwake() {
	m.Awake = keepawake.New(keepawake.Deps{
		Clock: m.clk, PID: os.Getpid(), Start: m.Cfg.KeepAwake, Busy: m.nodeBusy,
		Enabled: func() bool { return m.KeepAwake(context.Background()) },
	})
	ch, cancel := m.Bus.Subscribe()
	go func() {
		defer cancel()
		for {
			select {
			case <-m.ctx.Done():
				return
			case e := <-ch:
				if e.Type == "agent.updated" || e.Type == "task.updated" {
					m.Awake.Poke()
				}
			}
		}
	}()
}

// nodeBusy is whether this node is working: a cat's turn loop is running or has prompts queued (the same state
// loopBusy reads), or a local background task is running (task_start, heavy tasks, land gates). A cat waiting for
// an answer is not busy: nothing runs while it waits. Both inputs end by themselves (the loop returns, a task
// leaves "running", and a node start marks leftovers failed), and the service asks again every few seconds while it
// holds the assertion, so a missed event cannot pin the Mac.
func (m *Manager) nodeBusy() bool {
	m.mu.Lock()
	rs := make([]*runner, 0, len(m.runners))
	for _, r := range m.runners {
		rs = append(rs, r)
	}
	m.mu.Unlock()
	for _, r := range rs {
		r.mu.Lock()
		busy := r.running || len(r.queue) > 0
		r.mu.Unlock()
		if busy {
			return true
		}
	}
	ts, err := m.DB.RunningTasks(context.Background())
	if err != nil {
		return false
	}
	for _, t := range ts {
		if t.State == "running" {
			return true
		}
	}
	return false
}

// KeepAwake is the keep_awake setting (default on): hold the Mac awake while cats or tasks work.
func (m *Manager) KeepAwake(ctx context.Context) bool {
	v, err := m.DB.GetSetting(ctx, keepAwakeKey)
	if err != nil {
		return true
	}
	switch strings.TrimSpace(v) {
	case "0", "false":
		return false
	}
	return true
}

// SetKeepAwake stores the setting and applies it at once (switching it off releases the assertion).
func (m *Manager) SetKeepAwake(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := m.DB.SetSetting(ctx, keepAwakeKey, v); err != nil {
		return err
	}
	m.Awake.Check()
	return nil
}

// KeepingAwake is whether the assertion is held right now.
func (m *Manager) KeepingAwake() bool { return m.Awake.Active() }
