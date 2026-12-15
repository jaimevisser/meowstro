package core

import (
	"context"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// startBoopDelay is how long after start the node_start boops fire (the MCP server and the
// manager are up by then).
const startBoopDelay = 5 * time.Second

// scheduler delivers due wake-ups as pokes and keeps this node's last_seen fresh.
func (m *Manager) scheduler() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	n := 0
	begun := time.Now()
	started := !m.Cfg.StartBoops
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
			ws, err := m.DB.DueWakeups(context.Background(), store.Now())
			if err == nil {
				for _, w := range ws {
					m.Poke(w.AgentID, "Scheduled wake-up: "+w.Note)
				}
			}
			if !started && time.Since(begun) >= startBoopDelay {
				started = true
				m.FireStartBoops()
			}
			m.runDueBoops()
			if n++; n%15 == 0 {
				m.upsertSelf()
				go m.pollPeers()
			}
		}
	}
}

// ScheduleWakeup pokes the agent at the given time.
func (m *Manager) ScheduleWakeup(ctx context.Context, agentID string, at time.Time, note string) (store.Wakeup, error) {
	if !at.After(time.Now()) {
		return store.Wakeup{}, badf("wake-up time must be in the future")
	}
	return m.DB.AddWakeup(ctx, agentID, at.UnixMilli(), note)
}
