package core

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const attributionKey = "attribution_email"

// AttributionEmail is the email in the Co-Authored-By trailer cats' commits carry.
func (m *Manager) AttributionEmail(ctx context.Context) string {
	if v, err := m.DB.GetSetting(ctx, attributionKey); err == nil && strings.TrimSpace(v) != "" {
		return v
	}
	return gitx.DefaultAttributionEmail
}

// SetAttributionEmail stores the email ("" resets to the default).
func (m *Manager) SetAttributionEmail(ctx context.Context, email string) error {
	email = strings.TrimSpace(email)
	if email != "" && (strings.ContainsAny(email, "<> \t\r\n'\"`$\\") || !strings.Contains(email, "@")) {
		return badf("invalid email")
	}
	return m.DB.SetSetting(ctx, attributionKey, email)
}

// ensureAttribution installs the commit-msg hook in the agent's worktree. Best effort: it never blocks a turn.
func (m *Manager) ensureAttribution(ctx context.Context, a store.Agent) {
	if a.WorktreePath == "" || agentSetting(a, "cwd") == "scratch" {
		return
	}
	if err := gitx.InstallAttribution(ctx, a.WorktreePath, a.Name, m.AttributionEmail(ctx)); err != nil {
		slog.Warn("attribution hook", "agent", a.ID, "err", err)
	}
}

// withAttribution adds the commit attribution env (see gitx.AttributionEnv) for the cat a to env, so
// commits in any repo it touches (Purrvisor checkouts, self-made clones, new projects) carry its trailer.
// Best effort: on error env is returned unchanged.
func (m *Manager) withAttribution(ctx context.Context, a store.Agent, env []string) []string {
	out, err := gitx.AttributionEnv(filepath.Join(m.Cfg.DataDir, "hooks"), a.Name, m.AttributionEmail(ctx), env)
	if err != nil {
		slog.Warn("attribution env", "agent", a.ID, "err", err)
	}
	return out
}
