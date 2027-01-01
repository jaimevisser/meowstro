package core

import (
	"time"
)

// startBoopDelay is how long after start the node_start boops fire (the MCP server and the
// manager are up by then).
const startBoopDelay = 5 * time.Second

// scheduler fires due boops and keeps this node's last_seen fresh.
func (m *Manager) scheduler() {
	t := m.clk.NewTicker(2 * time.Second)
	defer t.Stop()
	n := 0
	begun := m.clk.Now()
	started := !m.Cfg.StartBoops
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C():
			if !started && m.clk.Since(begun) >= startBoopDelay {
				started = true
				m.FireStartBoops()
			}
			m.runDueBoops()
			go m.Deploy.TryTick(m.ctx) // a deploy's backup can take seconds: off the scheduler loop
			m.nudgeOnLocalOps()
			if n++; n%1800 == 0 {
				m.compactOps()
			}
			if n%15 == 0 {
				go m.SweepFinished(m.ctx)
				go m.Issues.RunDue(m.ctx)
				m.upsertSelf()
				go m.pollPeers()
			}
		}
	}
}
