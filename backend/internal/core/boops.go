package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Boops activate a cat on a trigger. Sources: "schedule" (config is a BoopSchedule), "node_start" (config {}; fires
// once per node start, see FireStartBoops) and "cat_context" / "cat_idle" (see boops_watch.go), "project_idle" / "queue_drained" (boops_queue.go). Times are in the node's local time zone.

// BoopSchedule is the config of a schedule boop.
type BoopSchedule struct {
	Kind      string `json:"kind"`                 // once | daily | weekly | interval
	Time      string `json:"time,omitempty"`       // "HH:MM" for daily / weekly
	Days      []int  `json:"days,omitempty"`       // 0=Sunday..6=Saturday (weekly; daily with days = those days only)
	At        int64  `json:"at,omitempty"`         // unix ms for once
	EveryMins int    `json:"every_mins,omitempty"` // interval
}

func parseSchedule(raw json.RawMessage) (BoopSchedule, error) {
	var s BoopSchedule
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, badf("invalid schedule: %v", err)
	}
	switch s.Kind {
	case "once":
		if s.At <= 0 {
			return s, badf("pick a date and time")
		}
	case "interval":
		if s.EveryMins < 1 {
			return s, badf("interval must be at least 1 minute")
		}
	case "daily", "weekly":
		if _, _, err := parseHHMM(s.Time); err != nil {
			return s, err
		}
		for _, d := range s.Days {
			if d < 0 || d > 6 {
				return s, badf("days are 0 (Sunday) to 6 (Saturday)")
			}
		}
		if s.Kind == "weekly" && len(s.Days) == 0 {
			return s, badf("pick at least one day")
		}
	default:
		return s, badf("schedule kind must be once, daily, weekly or interval")
	}
	return s, nil
}

func parseHHMM(t string) (int, int, error) {
	var h, m int
	if _, err := fmt.Sscanf(strings.TrimSpace(t), "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, badf("time must be HH:MM")
	}
	return h, m, nil
}

// NextBoop returns the first fire time (unix ms) after `after`; ok=false when there is none (a finished one-off).
func NextBoop(s BoopSchedule, after time.Time) (int64, bool) {
	switch s.Kind {
	case "once":
		if s.At > after.UnixMilli() {
			return s.At, true
		}
		return 0, false
	case "interval":
		return after.Add(time.Duration(s.EveryMins) * time.Minute).UnixMilli(), true
	case "daily", "weekly":
		h, m, err := parseHHMM(s.Time)
		if err != nil {
			return 0, false
		}
		allowed := map[int]bool{}
		for _, d := range s.Days {
			allowed[d] = true
		}
		for add := 0; add <= 8; add++ {
			day := after.AddDate(0, 0, add)
			c := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, after.Location())
			if c.After(after) && (len(allowed) == 0 || allowed[int(c.Weekday())]) {
				return c.UnixMilli(), true
			}
		}
	}
	return 0, false
}

// BoopSpec creates or edits a boop.
type BoopSpec struct {
	Name    string          `json:"name"`
	AgentID string          `json:"agent_id"`
	Source  string          `json:"source"`
	Config  json.RawMessage `json:"config"`
	Prompt  *string         `json:"prompt"`
	Enabled *bool           `json:"enabled"`
}

func (m *Manager) validateBoop(ctx context.Context, b *store.Boop) error {
	if strings.TrimSpace(b.Name) == "" {
		return badf("give the boop a name")
	}
	if b.Source == "" {
		b.Source = "schedule"
	}
	if b.Source != "schedule" && b.Source != "node_start" && !isWatchSource(b.Source) && !isQueueSource(b.Source) {
		return badf("unknown boop source %q (use schedule, node_start, cat_context, cat_idle, project_idle or queue_drained)", b.Source)
	}
	a, err := m.DB.GetAgent(ctx, b.AgentID)
	if err != nil {
		return badf("pick a cat to boop")
	}
	if a.EndedAt != 0 {
		return badf("%s is archived", a.Name)
	}
	if isQueueSource(b.Source) {
		cfg, err := m.resolveQueueBoop(ctx, b.Source, b.Config)
		if err != nil {
			return err
		}
		b.Config = cfg
		return nil
	}
	if isWatchSource(b.Source) {
		w, _, err := m.ResolveWatch(ctx, b.Source, b.Config)
		if err != nil {
			return err
		}
		b.Config, _ = json.Marshal(w)
		return nil
	}
	if b.Source == "node_start" {
		var cfg map[string]any
		if len(b.Config) > 0 && string(b.Config) != "null" && (json.Unmarshal(b.Config, &cfg) != nil) {
			return badf("config for node_start must be an object (use {})")
		}
		b.Config = json.RawMessage("{}")
		return nil
	}
	if _, err := parseSchedule(b.Config); err != nil {
		return err
	}
	return nil
}

func (m *Manager) CreateBoop(ctx context.Context, in BoopSpec) (store.Boop, error) {
	b := store.Boop{Name: strings.TrimSpace(in.Name), AgentID: in.AgentID, Source: in.Source, Config: in.Config, Prompt: deref(in.Prompt), Enabled: in.Enabled == nil || *in.Enabled}
	if err := m.RequireOwner(ctx, "agent", in.AgentID); err != nil {
		return b, err
	}
	if err := m.validateBoop(ctx, &b); err != nil {
		return b, err
	}
	m.scheduleBoop(&b)
	level := (isWatchSource(b.Source) || isQueueSource(b.Source)) && b.Enabled
	// insert and arm under watch.mu: an evaluation in between (the watched cat's own updates) would fire the new
	// boop, and the arming would then forget that fire, so the next evaluation fires it again
	m.watch.mu.Lock()
	b, err := m.DB.CreateBoop(ctx, b)
	if err == nil && level {
		m.armTripLocked(b.ID)
	}
	m.watch.mu.Unlock()
	if err == nil {
		m.Bus.Publish("boop.updated", b.AgentID, "", b)
		if level && b.Source != "queue_drained" {
			go m.evalWatchBoops("") // fires right away when the condition already holds
			go m.evalProjectIdleBoops()
		}
	}
	return b, err
}

// DeleteBoop removes a boop and publishes boop.deleted so every client refreshes its list.
func (m *Manager) DeleteBoop(ctx context.Context, id string) error {
	b, _ := m.DB.GetBoop(ctx, id)
	if err := m.DB.DeleteBoop(ctx, id); err != nil {
		return err
	}
	m.watch.mu.Lock()
	delete(m.watch.trip, id)
	m.watch.mu.Unlock()
	m.Bus.Publish("boop.deleted", b.AgentID, "", events.Ref{ID: id})
	return nil
}

func (m *Manager) UpdateBoop(ctx context.Context, id string, in BoopSpec) (store.Boop, error) {
	b, err := m.DB.GetBoop(ctx, id)
	if err != nil {
		return b, err
	}
	wasEnabled, oldCfg, oldSource := b.Enabled, string(b.Config), b.Source
	if in.Name != "" {
		b.Name = strings.TrimSpace(in.Name)
	}
	if in.AgentID != "" {
		b.AgentID = in.AgentID
	}
	if len(in.Config) > 0 {
		b.Config = in.Config
	}
	if in.Source != "" {
		b.Source = in.Source
	}
	if in.Prompt != nil {
		b.Prompt = *in.Prompt
	}
	if in.Enabled != nil {
		b.Enabled = *in.Enabled
	}
	if err := m.validateBoop(ctx, &b); err != nil {
		return b, err
	}
	if b.Enabled && (!wasEnabled || string(b.Config) != oldCfg || b.Source != oldSource) {
		m.scheduleBoop(&b)
	}
	if !b.Enabled {
		b.NextFireAt = 0
	}
	rearm := (isWatchSource(b.Source) || isQueueSource(b.Source)) && b.Enabled && (!wasEnabled || string(b.Config) != oldCfg || b.Source != oldSource)
	m.watch.mu.Lock() // save and re-arm in one step, as in CreateBoop
	err = m.DB.SaveBoop(ctx, b)
	if err == nil && rearm {
		m.armTripLocked(b.ID)
	}
	m.watch.mu.Unlock()
	if err != nil {
		return b, err
	}
	b, _ = m.DB.GetBoop(ctx, id)
	m.Bus.Publish("boop.updated", b.AgentID, "", b)
	if rearm {
		if b.Source != "queue_drained" {
			go m.evalWatchBoops("")
			go m.evalProjectIdleBoops()
		}
	}
	return b, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// scheduleBoop sets NextFireAt from now; a finished one-off is switched off.
func (m *Manager) scheduleBoop(b *store.Boop) {
	if b.Source == "node_start" || isWatchSource(b.Source) || isQueueSource(b.Source) { // fires at node start, never by time
		b.NextFireAt = 0
		return
	}
	s, err := parseSchedule(b.Config)
	if err != nil || !b.Enabled {
		b.NextFireAt = 0
		return
	}
	next, ok := NextBoop(s, m.clk.Now())
	if !ok {
		b.Enabled, b.NextFireAt = false, 0
		return
	}
	b.NextFireAt = next
}

// FireBoop activates the cat now (the schedule is untouched, except that a due run moves on to the next time).
func (m *Manager) FireBoop(ctx context.Context, id string) (store.Boop, error) {
	b, err := m.DB.GetBoop(ctx, id)
	if err != nil {
		return b, err
	}
	m.fire(ctx, &b)
	return b, m.DB.SaveBoop(ctx, b)
}

func (m *Manager) fire(ctx context.Context, b *store.Boop) {
	a, err := m.DB.GetAgent(ctx, b.AgentID)
	switch {
	case err != nil:
		b.LastError = "the cat no longer exists"
	case a.EndedAt != 0:
		b.LastError = a.Name + " is archived"
	default:
		text := fmt.Sprintf("Boop! %q was scheduled for you.", b.Name)
		if b.Source == "node_start" {
			text = fmt.Sprintf("Boop! %q: the node just started.", b.Name)
		} else if isWatchSource(b.Source) {
			text = fmt.Sprintf("Boop! %q: %s", b.Name, m.watchHeadline(ctx, *b))
		} else if isQueueSource(b.Source) {
			text = fmt.Sprintf("Boop! %q: %s", b.Name, m.queueHeadline(ctx, *b))
		}
		if strings.TrimSpace(b.Prompt) != "" {
			text += "\n\n" + b.Prompt
		}
		m.Poke(a.ID, text)
		b.LastError = ""
		b.FireCount++
	}
	b.LastFiredAt = store.Now()
}

// runDueBoops fires every boop whose time has come and moves it to its next time.
func (m *Manager) runDueBoops() {
	ctx := context.Background()
	due, err := m.DB.DueBoops(ctx, m.clk.Now().UnixMilli())
	if err != nil {
		return
	}
	m.evalWatchBoops("")
	m.evalProjectIdleBoops()
	for _, b := range due {
		if !m.isLocalAgent(ctx, b.AgentID) {
			continue // a replicated boop of a cat that runs on another node: its owner fires it
		}
		m.fire(ctx, &b)
		if b.LastError == "" && isOnce(b) { // a one-time boop is removed after its single firing
			if m.DB.DeleteBoop(ctx, b.ID) == nil {
				m.Bus.Publish("boop.deleted", b.AgentID, "", events.Ref{ID: b.ID})
			}
			continue
		}
		m.scheduleBoop(&b)
		if err := m.DB.SaveBoop(ctx, b); err == nil {
			m.Bus.Publish("boop.updated", b.AgentID, "", b)
		}
	}
}

// FireStartBoops fires every enabled node_start boop (about 5 s after the node started; tests call it themselves).
// Boops of archived cats are skipped and record why. Returns how many were fired.
func (m *Manager) FireStartBoops() int {
	ctx := context.Background()
	bs, err := m.DB.ListBoops(ctx)
	if err != nil {
		return 0
	}
	n := 0
	for _, b := range bs {
		if b.Source != "node_start" || !b.Enabled || !m.isLocalAgent(ctx, b.AgentID) {
			continue
		}
		before := b.FireCount
		m.fire(ctx, &b)
		if b.FireCount > before {
			n++
		}
		if err := m.DB.SaveBoop(ctx, b); err == nil {
			m.Bus.Publish("boop.updated", b.AgentID, "", b)
		}
	}
	return n
}

// isOnce reports whether a boop is a one-time schedule boop (deleted after it fired; a failed one stays with last_error).
func isOnce(b store.Boop) bool {
	if b.Source != "schedule" {
		return false
	}
	s, err := parseSchedule(b.Config)
	return err == nil && s.Kind == "once"
}
