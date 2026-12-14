package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

const (
	recapMessages = 20
	recapPerMsg   = 600
	recapTotal    = 12000
)

// SwitchAccount moves a cat to another provider account. Provider sessions belong to the old account's home, so the
// cat gets a new session (its first turn carries a recap of the transcript); a model/effort the new provider does not
// offer is dropped. The worktree, branch and tasks are untouched. It never cancels a running turn.
func (m *Manager) SwitchAccount(ctx context.Context, agentID, accountID string) error {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return err
	}
	if accountID == a.AccountID {
		return nil
	}
	acc, err := m.DB.GetAccount(ctx, accountID)
	if err != nil {
		return badf("account %q does not exist", accountID)
	}
	if err := notAHarness(acc); err != nil {
		return err
	}
	if _, err := provider.ForProtocol(acc.Protocol); err != nil {
		return badf("%s", err.Error())
	}
	onNode, ready := false, false
	for _, n := range acc.Nodes {
		if n.NodeID == m.NodeID {
			onNode, ready = true, n.Status == "ready"
		}
	}
	if !onNode {
		return badf("account not available on this node")
	}
	if !ready {
		return badf("account %q is not ready on this node", acc.Label)
	}
	if a.Status == "working" {
		return fmt.Errorf("%w: stop the cat first", ErrConflict)
	}
	old, _ := m.DB.GetAccount(ctx, a.AccountID)

	var settings json.RawMessage
	reset := false
	set := map[string]any{}
	if json.Unmarshal(a.Settings, &set) == nil {
		for _, k := range []string{"model", "effort", "context_size"} {
			v, _ := set[k].(string)
			if v == "" {
				continue
			}
			var verr error
			switch k {
			case "model":
				if acc.Provider == "claude" && strings.HasPrefix(v, "claude-") {
					continue // a full model id is valid for Claude
				}
				verr = m.ValidateModelChoice(acc.Provider, v, "", "")
			case "effort":
				verr = m.ValidateModelChoice(acc.Provider, "", v, "")
			default:
				verr = m.ValidateModelChoice(acc.Provider, "", "", v)
			}
			if verr != nil {
				delete(set, k)
				reset = reset || k == "model"
				settings, _ = json.Marshal(set)
			}
		}
	}
	if err := m.DB.SwitchAgentAccount(ctx, agentID, accountID, settings); err != nil {
		return err
	}
	note := fmt.Sprintf("Switched from %s (%s) to %s (%s).", old.Label, old.Provider, acc.Label, acc.Provider)
	if reset {
		note += " Model reset to default."
	}
	a.AccountID = accountID
	m.SystemNote(ctx, a, note)
	if cur, err := m.DB.GetAgent(ctx, agentID); err == nil {
		m.Bus.Publish("agent.updated", cur.ID, cur.ProjectID, cur)
	}
	return nil
}

// recap is the text prepended to the first prompt after an account switch: the recent conversation of the earlier
// sessions (user and assistant text only), oldest first, newest kept when it has to be cut.
func (m *Manager) recap(ctx context.Context, agentID, currentSession string) string {
	ms, err := m.DB.RecentTextMessages(ctx, agentID, currentSession, recapMessages)
	if err != nil || len(ms) == 0 {
		return ""
	}
	var lines []string
	total := 0
	for _, msg := range ms { // newest first
		var blocks []struct{ Type, Text string }
		json.Unmarshal(msg.Content, &blocks)
		var text []string
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				text = append(text, strings.TrimSpace(b.Text))
			}
		}
		if len(text) == 0 {
			continue
		}
		t := strings.Join(text, "\n")
		if r := []rune(t); len(r) > recapPerMsg {
			t = string(r[:recapPerMsg]) + "…"
		}
		line := msg.Role + ": " + t
		if total+len(line) > recapTotal {
			break
		}
		total += len(line)
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return "Context: you were continued from another session. Recent conversation (oldest first, truncated):\n\n" +
		strings.Join(lines, "\n\n") + "\n\nContinue from here; the user's new message follows:\n\n"
}
