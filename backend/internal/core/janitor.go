package core

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The janitor closes out finished kittens (a sweep every SweepEvery on the scheduler):
//
//   - a kitten (kind "agent", never a Purrvisor) that has been done/idle for RetireIdleKey minutes (default 30; 0 =
//     off) and whose work is entirely in the default branch (nothing uncommitted, nothing unlanded) is archived,
//     and its Purrvisor gets a poke;
//   - a kitten that has been done for ReadyHoursKey hours (default 6; 0 = off) with unlanded commits is flagged
//     ready_to_land and its Purrvisor poked once (the poke is remembered in a node setting, so a restart does not
//     repeat it). The flag clears when the kitten works again or lands.
//
// "Since when" is the first sweep that saw the kitten done/idle on the node clock (memory only: a restart restarts
// the countdown). A kitten that is mid-turn, has tasks or queued prompts is never touched.
const (
	RetireIdleKey = "janitor.retire_idle_minutes" // node setting, minutes
	ReadyHoursKey = "janitor.ready_to_land_hours" // node setting, hours
	sweepNotedKey = "janitor.notified."           // + agent id: the parent was poked about this kitten

	defaultRetireIdleMinutes = 30
	defaultReadyHours        = 6
)

type janitorState struct {
	mu    sync.Mutex
	since map[string]time.Time // agent id -> first sweep that saw it done/idle
	ready map[string]bool      // agent id -> flagged ready to land
}

// ReadyToLand is whether the janitor flagged the kitten (done with unlanded commits for long enough).
func (m *Manager) ReadyToLand(agentID string) bool {
	m.jan.mu.Lock()
	defer m.jan.mu.Unlock()
	return m.jan.ready[agentID]
}

func (m *Manager) intSetting(ctx context.Context, key string, def int) int {
	v, err := m.DB.GetSetting(ctx, key)
	if err != nil || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return def
	}
	return n
}

func (m *Manager) setReady(a store.Agent, on bool) {
	m.jan.mu.Lock()
	if m.jan.ready == nil {
		m.jan.ready = map[string]bool{}
	}
	was := m.jan.ready[a.ID]
	if on {
		m.jan.ready[a.ID] = true
	} else {
		delete(m.jan.ready, a.ID)
	}
	m.jan.mu.Unlock()
	if was != on {
		m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{ReadyToLand: events.Ptr(on)})
	}
}

// busy: the kitten is mid-turn or has work queued.
func (m *Manager) busy(a store.Agent) bool {
	if a.TasksRunning > 0 || a.TasksQueued > 0 {
		return true
	}
	m.mu.Lock()
	r := m.runners[a.ID]
	m.mu.Unlock()
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queue) > 0
}

// SweepFinished runs one janitor pass.
func (m *Manager) SweepFinished(ctx context.Context) {
	retireAfter := time.Duration(m.intSetting(ctx, RetireIdleKey, defaultRetireIdleMinutes)) * time.Minute
	readyAfter := time.Duration(m.intSetting(ctx, ReadyHoursKey, defaultReadyHours)) * time.Hour
	agents, err := m.DB.ListAgents(ctx, "agent", "", false)
	if err != nil {
		return
	}
	now := m.clk.Now()
	live := map[string]bool{}
	for _, a := range agents {
		live[a.ID] = true
		if a.Kind != "agent" || a.NodeID != m.NodeID || a.WorktreePath == "" || agentSetting(a, "cwd") == "scratch" ||
			(a.Status != "done" && a.Status != "idle") || m.busy(a) {
			m.forget(a, a.Status != "done")
			continue
		}
		m.jan.mu.Lock()
		if m.jan.since == nil {
			m.jan.since = map[string]time.Time{}
		}
		t0, ok := m.jan.since[a.ID]
		if !ok {
			t0 = now
			m.jan.since[a.ID] = t0
		}
		m.jan.mu.Unlock()
		waited := now.Sub(t0)
		if a.Status != "done" {
			m.setReady(a, false)
		}
		retire := retireAfter > 0 && waited >= retireAfter
		flag := a.Status == "done" && readyAfter > 0 && waited >= readyAfter
		if !retire && !flag {
			continue
		}
		wt, err := m.worktreeOf(ctx, a.ID)
		if err != nil {
			continue
		}
		tip := m.reviewTip(ctx, wt)
		dirty, err1 := gitx.UncommittedChanges(ctx, wt.Path)
		unlanded, err2 := gitx.CommittedChanges(ctx, wt.Path, tip, wt.BaseRef)
		if err1 != nil || err2 != nil || len(dirty) > 0 {
			continue
		}
		if len(unlanded) == 0 {
			m.setReady(a, false)
			if retire {
				m.retireFinished(ctx, a)
			}
			continue
		}
		if flag {
			m.flagReady(ctx, a, len(unlanded))
		}
	}
	m.jan.mu.Lock()
	for id := range m.jan.since {
		if !live[id] {
			delete(m.jan.since, id)
			delete(m.jan.ready, id)
		}
	}
	m.jan.mu.Unlock()
}

// forget resets a kitten's countdown (it is working again); clearFlag also drops its ready flag.
func (m *Manager) forget(a store.Agent, clearFlag bool) {
	m.jan.mu.Lock()
	delete(m.jan.since, a.ID)
	m.jan.mu.Unlock()
	if clearFlag {
		m.setReady(a, false)
	}
}

func (m *Manager) retireFinished(ctx context.Context, a store.Agent) {
	if err := m.ArchiveAgent(ctx, a.ID); err != nil {
		slog.Warn("janitor: retire", "agent", a.ID, "err", err)
		return
	}
	if a.ParentID != "" {
		m.Poke(a.ParentID, fmt.Sprintf("%s finished and everything it did is in the default branch; it was retired automatically.", a.Name))
	}
}

func (m *Manager) flagReady(ctx context.Context, a store.Agent, files int) {
	m.setReady(a, true)
	key := sweepNotedKey + a.ID
	if v, err := m.DB.GetSetting(ctx, key); err == nil && v != "" {
		return // the parent was told already
	}
	if err := m.DB.SetSetting(ctx, key, "1"); err != nil {
		return
	}
	if a.ParentID != "" {
		m.Poke(a.ParentID, fmt.Sprintf("%s has been done for a while with unlanded commits (%d file(s) differ from the default branch): ready to land.", a.Name, files))
	}
}
