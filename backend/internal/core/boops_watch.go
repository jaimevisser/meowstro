package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"strconv"
	"strings"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Watch boops poke a cat when another cat (or itself) reaches a state: "cat_context" (context tokens reach N) and
// "cat_idle" (turn ended, no background tasks). They are evaluated on every agent.updated / task.updated event of the
// watched cat, on every scheduler tick (backup for dropped events) and when the boop is created or enabled.

// WatchConfig is the config of a cat_context / cat_idle boop.
type WatchConfig struct {
	Agent  string `json:"agent"`
	Tokens int64  `json:"tokens,omitempty"`
	Once   *bool  `json:"once,omitempty"`
}

func isWatchSource(s string) bool { return s == "cat_context" || s == "cat_idle" }

func (w WatchConfig) once() bool { return w.Once == nil || *w.Once }

// watchState holds the "tripped" flag of the watch boops (true = condition currently met and already handled, so
// the boop is not armed). It is in memory only: after a restart a boop that already fired stays quiet until its
// condition has been false once.
type watchState struct {
	mu   sync.Mutex
	trip map[string]bool
	wake map[string]int // project_idle: 1 = fired, owner's wake not started yet; 2 = owner is running its wake
}

// ParseWatch parses and checks the config of a watch boop (the watched cat is not looked up).
func ParseWatch(source string, raw json.RawMessage) (WatchConfig, error) {
	var w WatchConfig
	if err := json.Unmarshal(raw, &w); err != nil {
		return w, badf("config must be an object like {\"agent\": \"<cat>\"}")
	}
	w.Agent = strings.TrimSpace(w.Agent)
	if w.Agent == "" {
		return w, badf("pick the cat to watch (config.agent)")
	}
	if source == "cat_context" && w.Tokens <= 0 {
		return w, badf("config.tokens must be a positive number of context tokens")
	}
	if source == "cat_idle" {
		w.Tokens = 0
	}
	return w, nil
}

// ResolveWatch parses a watch config and resolves the watched cat (id or name, must exist and not be archived).
// The returned config holds the cat id and an explicit once.
func (m *Manager) ResolveWatch(ctx context.Context, source string, raw json.RawMessage) (WatchConfig, store.Agent, error) {
	w, err := ParseWatch(source, raw)
	if err != nil {
		return w, store.Agent{}, err
	}
	a, err := m.findAgent(ctx, w.Agent)
	if err != nil {
		return w, a, badf("there is no cat %q to watch", w.Agent)
	}
	once := w.once()
	w.Agent, w.Once = a.ID, &once
	return w, a, nil
}

// armTripLocked marks a level-triggered boop as not fired, so it fires the next time its condition holds; the caller
// holds m.watch.mu, together with the write that created or changed the boop.
func (m *Manager) armTripLocked(id string) {
	if m.watch.trip == nil {
		m.watch.trip = map[string]bool{}
	}
	m.watch.trip[id] = false
}

func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// watchMet reports whether the condition of a watch boop holds for the watched cat now. busy (see loopBusy) is the
// turn loop: a cat whose status reads idle between two turns, or that has a prompt queued (say, the exit
// notification of the task that just ended), has not finished.
func watchMet(source string, w WatchConfig, a store.Agent, busy bool) bool {
	if source == "cat_context" {
		return a.ContextTokens >= w.Tokens
	}
	return (a.Status == "idle" || a.Status == "done") && a.TasksRunning == 0 && !busy
}

// loopBusy reports whether the cat's turn loop is running a turn, has prompts queued or a task exit about to queue
// one (runner.finishing; always false for a cat that does not run on this node). Callers read the agent row first
// and loopBusy after it: finishing is raised before TasksRunning drops and lowered only after the wake is queued,
// so a row that already shows the task gone is always paired with a busy loop until that wake has run.
func (m *Manager) loopBusy(agentID string) bool {
	m.mu.Lock()
	r := m.runners[agentID]
	m.mu.Unlock()
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running || len(r.queue) > 0 || r.finishing > 0
}

// LoopBusyForTest exposes loopBusy: a cat's status can still read idle while a dispatched turn waits to start.
func (m *Manager) LoopBusyForTest(agentID string) bool { return m.loopBusy(agentID) }

// watchHeadline is the sentence that names the watched cat and the numbers.
func (m *Manager) watchHeadline(ctx context.Context, b store.Boop) string {
	w, err := ParseWatch(b.Source, b.Config)
	if err != nil {
		return "watch config is invalid."
	}
	a, err := m.DB.GetAgent(ctx, w.Agent)
	if err != nil {
		return "the watched cat no longer exists."
	}
	switch {
	case a.EndedAt != 0:
		return a.Name + " is archived."
	case b.Source == "cat_context":
		return fmt.Sprintf("%s reached %s context tokens (limit you set: %s).", a.Name, commas(a.ContextTokens), commas(w.Tokens))
	case watchMet(b.Source, w, a, m.loopBusy(a.ID)):
		return a.Name + " finished its turn, no tasks running."
	case a.Status == "idle" && a.TasksRunning == 0:
		return a.Name + " is between turns (a prompt is queued)."
	}
	return fmt.Sprintf("%s is %s (%d tasks running).", a.Name, a.Status, a.TasksRunning)
}

// evalWatchBoops checks the watch boops of one watched cat ("" = all of them).
func (m *Manager) evalWatchBoops(watched string) {
	ctx := context.Background()
	bs, err := m.DB.ListBoops(ctx)
	if err != nil {
		return
	}
	for _, b := range bs {
		if !isWatchSource(b.Source) || !b.Enabled || !m.isLocalAgent(ctx, b.AgentID) {
			continue
		}
		if w, err := ParseWatch(b.Source, b.Config); err == nil && (watched == "" || w.Agent == watched) {
			m.evalWatchBoop(ctx, b, w)
		}
	}
}

func (m *Manager) evalWatchBoop(ctx context.Context, b store.Boop, w WatchConfig) {
	m.watch.mu.Lock()
	defer m.watch.mu.Unlock()
	if m.watch.trip == nil {
		m.watch.trip = map[string]bool{}
	}
	// the caller's snapshot may predate a fire or a delete by another evaluation: judge the boop as stored now
	cur, err := m.DB.GetBoop(ctx, b.ID)
	if err != nil || !cur.Enabled {
		return
	}
	b = cur
	if w, err = ParseWatch(b.Source, b.Config); err != nil {
		return
	}
	a, err := m.DB.GetAgent(ctx, w.Agent)
	if err != nil || a.EndedAt != 0 {
		// Watched cat archived: a cat_idle boop gets one last word, then the boop goes (cat_context is just removed).
		if err == nil && b.Source == "cat_idle" {
			m.fire(ctx, &b)
		}
		m.removeBoop(ctx, b)
		return
	}
	m.armAndFire(ctx, b, watchMet(b.Source, w, a, m.loopBusy(a.ID)), w.once())
}

// armAndFire is the edge logic shared by the level-triggered boops (cat_context, cat_idle, project_idle); the caller
// holds m.watch.mu. met is the condition now: a boop fires when it turns true, not while it stays true.
func (m *Manager) armAndFire(ctx context.Context, b store.Boop, met, once bool) (fired bool) {
	tripped, known := m.watch.trip[b.ID]
	if !known && met && b.FireCount > 0 {
		m.watch.trip[b.ID] = true // fired before a restart: stay quiet until the condition was false once
		return false
	}
	m.watch.trip[b.ID] = met
	if !met || tripped {
		return false
	}
	m.fire(ctx, &b)
	if b.LastError == "" && once {
		m.removeBoop(ctx, b)
		return true
	}
	if err := m.DB.SaveBoop(ctx, b); err == nil {
		m.Bus.Publish("boop.updated", b.AgentID, "", b)
	}
	return true
}

func (m *Manager) removeBoop(ctx context.Context, b store.Boop) {
	delete(m.watch.trip, b.ID)
	if m.DB.DeleteBoop(ctx, b.ID) == nil {
		m.Bus.Publish("boop.deleted", b.AgentID, "", events.Ref{ID: b.ID})
	}
}

// watchLoop evaluates watch boops when the watched cat changes.
func (m *Manager) watchLoop() {
	ch, cancel := m.Bus.Subscribe()
	defer cancel()
	for {
		select {
		case <-m.ctx.Done():
			return
		case e := <-ch:
			if (e.Type == "agent.updated" || e.Type == "task.updated") && e.AgentID != "" {
				m.evalWatchBoops(e.AgentID)
				m.evalProjectIdleBoops()
			}
		}
	}
}
