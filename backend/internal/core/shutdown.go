package core

import (
	"context"
	"log/slog"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// AppControl is the desktop side of a full shutdown. The real macOS implementation lives in cmd/meowstro;
// tests fake it so nothing is ever killed.
type AppControl interface {
	// QuitUI asks the Meowstro UI app to quit and force-kills it if it has not gone after a few seconds.
	QuitUI()
	// Relaunch starts the app again from a detached helper that survives this process (clean environment).
	// It is called right before the node exits.
	Relaunch()
}

// BusyCats lists the live cats (other than except) whose turn is running or that wait for an answer.
func (m *Manager) BusyCats(ctx context.Context, except string) []store.Agent {
	var out []store.Agent
	as, _ := m.DB.ListAgents(ctx, "", "", false)
	for _, a := range as {
		if a.ID != except && !a.Replica && (a.Status == "working" || a.Status == "waiting") {
			out = append(out, a)
		}
	}
	return out
}

// ScheduleShutdown ends the node (and the UI) shortly after the caller got its reply: quit the UI, stop turns and
// tasks, close the DB, optionally start the relaunch helper, exit. The delay lets the HTTP/MCP response go out.
func (m *Manager) ScheduleShutdown(restart bool) {
	go func() {
		time.Sleep(600 * time.Millisecond)
		slog.Info("full shutdown requested", "restart", restart)
		if m.Cfg.App != nil {
			m.Cfg.App.QuitUI() // first: the UI must not show a dead node or race a relaunch
		}
		m.Close() // cancels turns, kills tasks and terminals, stops the local model
		_ = m.DB.Close()
		if restart && m.Cfg.App != nil {
			m.Cfg.App.Relaunch()
		}
		if m.Cfg.Exit != nil {
			m.Cfg.Exit(0)
		}
	}()
}
