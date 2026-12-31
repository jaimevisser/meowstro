package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Two boop sources about work finishing, distinct from cat_idle:
//
//   - "project_idle" {project, once?}: fires when a project goes quiet, i.e. its last working cat stops. Level
//     triggered like the watch boops (in-memory trip flag, evaluated on agent/task events and every scheduler tick).
//   - "queue_drained" {agent, once?}: fires when the watched Purrvisor completes a work item and nothing is left
//     (see CompleteWork). Edge triggered by the completion itself, never by idleness, a cancel, a blocked-only
//     queue or a node start with an empty queue.
//
// Neither wakes itself: project_idle ignores the owner's activity only while it runs this boop's own wake, and queue_drained has no event of its
// own to re-trigger on (a woken Purrvisor that finds no work completes nothing).

func isQueueSource(s string) bool { return s == "project_idle" || s == "queue_drained" }

// ProjectIdleConfig is the config of a project_idle boop.
type ProjectIdleConfig struct {
	Project string `json:"project"`
	Once    *bool  `json:"once,omitempty"`
}

func (c ProjectIdleConfig) once() bool { return c.Once == nil || *c.Once }

func parseProjectIdle(raw json.RawMessage) (ProjectIdleConfig, error) {
	var c ProjectIdleConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, badf("config must be an object like {\"project\": \"<project>\"}")
	}
	if c.Project = strings.TrimSpace(c.Project); c.Project == "" {
		return c, badf("pick the project to watch (config.project)")
	}
	return c, nil
}

// resolveQueueBoop validates a queue-source boop config and returns the normalized one (ids, explicit once).
func (m *Manager) resolveQueueBoop(ctx context.Context, source string, raw json.RawMessage) (json.RawMessage, error) {
	if source == "queue_drained" {
		w, a, err := m.ResolveWatch(ctx, source, raw)
		if err != nil {
			return nil, err
		}
		if a.Kind != "purrvisor" {
			return nil, badf("%s has no work queue (only a Purrvisor does)", a.Name)
		}
		return json.Marshal(w)
	}
	c, err := parseProjectIdle(raw)
	if err != nil {
		return nil, err
	}
	p, err := m.findProject(ctx, c.Project)
	if err != nil {
		return nil, badf("there is no project %q to watch", c.Project)
	}
	once := c.once()
	c.Project, c.Once = p.ID, &once
	return json.Marshal(c)
}

// projectBusy mirrors frontend/lib/state/project_activity.dart: a project is idle when none of its cats (those
// assigned to it: project_ids, or project_id when that list is empty; not archived, not "done") is waiting or
// working or has a background task. A cat in several projects counts in each. skip is a cat left out (the boop
// owner while it runs the wake of this very boop, see evalProjectIdle).
func (m *Manager) projectBusy(ctx context.Context, projectID, skip string) (bool, error) {
	as, err := m.DB.ListAgents(ctx, "", "", false)
	if err != nil {
		return false, err
	}
	for _, a := range as {
		if a.ID == skip || a.Status == "done" || a.EndedAt != 0 {
			continue
		}
		ids := a.ProjectIDs
		if len(ids) == 0 {
			ids = []string{a.ProjectID}
		}
		in := false
		for _, id := range ids {
			in = in || id == projectID
		}
		if in && (a.Status == "waiting" || a.Status == "working" || a.TasksRunning > 0 || m.loopBusy(a.ID)) {
			return true, nil
		}
	}
	return false, nil
}

// evalProjectIdleBoops checks every project_idle boop.
func (m *Manager) evalProjectIdleBoops() {
	ctx := context.Background()
	bs, err := m.DB.ListBoops(ctx)
	if err != nil {
		return
	}
	for _, b := range bs {
		if b.Source == "project_idle" && b.Enabled && m.isLocalAgent(ctx, b.AgentID) {
			m.evalProjectIdle(ctx, b)
		}
	}
}

func (m *Manager) evalProjectIdle(ctx context.Context, b store.Boop) {
	m.watch.mu.Lock()
	defer m.watch.mu.Unlock()
	if m.watch.trip == nil {
		m.watch.trip = map[string]bool{}
	}
	cur, err := m.DB.GetBoop(ctx, b.ID) // judge the boop as stored now
	if err != nil || !cur.Enabled {
		return
	}
	b = cur
	c, err := parseProjectIdle(b.Config)
	if err != nil {
		return
	}
	if _, err := m.DB.GetProject(ctx, c.Project); err != nil {
		return
	}
	// The recipient counts like any cat (as in the UI). Only the activity caused by this boop's own wake is
	// ignored, or a standing boop would re-arm itself: fired -> owner wakes (busy) -> owner idles -> fires again.
	if m.watch.wake == nil {
		m.watch.wake = map[string]int{}
	}
	skip := ""
	if m.watch.wake[b.ID] > 0 {
		skip = b.AgentID
		own, _ := m.DB.GetAgent(ctx, b.AgentID)
		ownBusy := own.Status == "working" || own.Status == "waiting" || own.TasksRunning > 0
		switch {
		case m.watch.wake[b.ID] == 1 && ownBusy:
			m.watch.wake[b.ID] = 2
		case m.watch.wake[b.ID] == 2 && !ownBusy:
			delete(m.watch.wake, b.ID) // the wake is over: the owner's activity counts again
			skip = ""
		}
	}
	busy, err := m.projectBusy(ctx, c.Project, skip)
	if err != nil {
		return
	}
	if m.armAndFire(ctx, b, !busy, c.once()) && !c.once() {
		m.watch.wake[b.ID] = 1
	}
}

// armQueueDrained re-arms the queue_drained boops of a Purrvisor whose queue has work again.
func (m *Manager) armQueueDrained(ctx context.Context, agentID string) {
	bs, err := m.DB.ListBoops(ctx)
	if err != nil {
		return
	}
	for _, b := range bs {
		if b.Source == "queue_drained" {
			if w, err := ParseWatch(b.Source, b.Config); err == nil && w.Agent == agentID {
				m.watch.mu.Lock()
				m.armTripLocked(b.ID)
				m.watch.mu.Unlock()
			}
		}
	}
}

// fireQueueDrained fires the queue_drained boops that watch this Purrvisor. The condition is rechecked under the
// watch lock (a concurrent enqueue wins), and a boop already tripped for this drain is not fired twice.
func (m *Manager) fireQueueDrained(ctx context.Context, agentID string) {
	bs, err := m.DB.ListBoops(ctx)
	if err != nil {
		return
	}
	for _, b := range bs {
		if b.Source != "queue_drained" || !b.Enabled || !m.isLocalAgent(ctx, b.AgentID) {
			continue
		}
		if w, err := ParseWatch(b.Source, b.Config); err == nil && w.Agent == agentID {
			m.fireQueueDrainedBoop(ctx, b, w)
		}
	}
}

func (m *Manager) fireQueueDrainedBoop(ctx context.Context, b store.Boop, w WatchConfig) {
	m.watch.mu.Lock()
	defer m.watch.mu.Unlock()
	if m.watch.trip == nil {
		m.watch.trip = map[string]bool{}
	}
	cur, err := m.DB.GetBoop(ctx, b.ID)
	if err != nil || !cur.Enabled || m.watch.trip[b.ID] {
		return
	}
	b = cur
	if out, err := m.DB.WorkOutstanding(ctx, w.Agent); err != nil || out {
		return
	}
	m.watch.trip[b.ID] = true
	m.fire(ctx, &b)
	if b.LastError == "" && w.once() {
		m.removeBoop(ctx, b)
		return
	}
	if err := m.DB.SaveBoop(ctx, b); err == nil {
		m.Bus.Publish("boop.updated", b.AgentID, "", b)
	}
}

// queueHeadline is the sentence of a queue-source boop's poke.
func (m *Manager) queueHeadline(ctx context.Context, b store.Boop) string {
	if b.Source == "project_idle" {
		c, err := parseProjectIdle(b.Config)
		if err != nil {
			return "watch config is invalid."
		}
		if p, err := m.DB.GetProject(ctx, c.Project); err == nil {
			return fmt.Sprintf("project %s is idle: no cat is working on it.", p.Name)
		}
		return "the watched project no longer exists."
	}
	w, err := ParseWatch(b.Source, b.Config)
	if err != nil {
		return "watch config is invalid."
	}
	if a, err := m.DB.GetAgent(ctx, w.Agent); err == nil {
		return a.Name + "'s work queue is drained: the last item was completed and nothing is waiting."
	}
	return "the watched cat no longer exists."
}
