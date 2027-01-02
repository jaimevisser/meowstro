package core

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The meter node of a Claude subscription (login once, slice 3; docs/providers.md "Credential portability", the
// user's Hybrid decision). The account runs on a synced setup-token everywhere, but a setup-token cannot read the
// usage meter (the usage endpoint answers 403). So one node keeps a browser login for the account: it reads the meter
// and the other nodes copy its readings over the mesh (GET /mesh/usage/{account_id}). The browser login's refresh
// token never leaves that node; the meter node runs its turns on the browser login, so the CLI keeps it fresh.

// MeterReading is what a meter node hands out for one account: its live usage windows (Live false = it has no live
// reading now, Error says why).
type MeterReading struct {
	AccountID string        `json:"account_id"`
	NodeID    string        `json:"node_id"`
	Live      bool          `json:"live"`
	Error     string        `json:"error,omitempty"`
	Windows   []MeterWindow `json:"windows"`
}

// MeterWindow is one usage window of a MeterReading, as stored in account_usage.
type MeterWindow struct {
	Window   string  `json:"window" enum:"5h,week"`
	Used     float64 `json:"used"`
	Quota    float64 `json:"quota"`
	ResetsAt int64   `json:"resets_at"` // unix ms, 0 = unknown
}

// SetMeterNode makes this node the account's meter node (after a Claude browser login here). The name syncs with the
// account; a node that was the meter before simply stops being asked.
func (m *Manager) SetMeterNode(ctx context.Context, accountID string) error {
	a, err := m.DB.GetAccount(ctx, accountID)
	if err != nil {
		return err
	}
	if a.MeterNodeID == m.NodeID {
		return nil
	}
	if err := m.DB.SetAccountMeterNode(ctx, accountID, m.NodeID); err != nil {
		return err
	}
	m.Bus.Publish("account.updated", "", "", events.AccountUpdated{AccountID: accountID})
	return nil
}

// isMeterHere reports whether this node is the Claude account's meter node.
func (m *Manager) isMeterHere(a store.Account) bool {
	return a.Provider == "claude" && a.MeterNodeID != "" && a.MeterNodeID == m.NodeID
}

// claudeBrowserToken is the access token of a browser login of the account itself (its config dir's credentials file
// or keychain item), ignoring a CLAUDE_CODE_OAUTH_TOKEN in env and the default config dir's login.
func claudeBrowserToken(env []string) (string, string) {
	return claudeTokenSource(withoutEnv(env, "CLAUDE_CODE_OAUTH_TOKEN"), false)
}

// withoutEnv returns env without the entries of key.
func withoutEnv(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// MeterUsage is this node's reading for a peer that asks (GET /mesh/usage/{account_id}). Only the meter node answers:
// elsewhere it is ErrConflict, so a node that missed a meter move learns it.
func (m *Manager) MeterUsage(ctx context.Context, accountID string) (MeterReading, error) {
	a, err := m.DB.GetAccount(ctx, accountID)
	if err != nil {
		return MeterReading{}, err
	}
	if !m.isMeterHere(a) {
		return MeterReading{}, fmt.Errorf("%w: this node is not the usage meter of %s", ErrConflict, a.Label)
	}
	r := MeterReading{AccountID: a.ID, NodeID: m.NodeID, Error: m.UsageError(a.ID), Windows: []MeterWindow{}}
	if _, live := m.liveUsage.Load(a.ID); !live {
		if r.Error == "" {
			r.Error = "no reading yet"
		}
		return r, nil
	}
	r.Live = true
	for _, w := range []string{"5h", "week"} {
		if used, quota, resets, ok := m.DB.GetUsage(ctx, a.ID, w); ok {
			r.Windows = append(r.Windows, MeterWindow{Window: w, Used: used, Quota: quota, ResetsAt: resets})
		}
	}
	return r, nil
}

// pullMeterUsage copies the account's live usage from its meter node (another node) into this node's account_usage.
func (m *Manager) pullMeterUsage(ctx context.Context, a store.Account) error {
	name := a.MeterNodeID
	if n, err := m.DB.GetNode(ctx, a.MeterNodeID); err == nil && n.Name != "" {
		name = n.Name
	}
	var r MeterReading
	code, msg, err := m.peerCall(ctx, a.MeterNodeID, http.MethodGet, "/mesh/usage/"+a.ID, nil, &r)
	switch {
	case err != nil:
		return fmt.Errorf("the meter node %s is unreachable: %v", name, err)
	case code >= 300:
		return fmt.Errorf("the meter node %s answered %d: %s", name, code, msg)
	case !r.Live:
		return fmt.Errorf("the meter node %s has no reading: %s", name, r.Error)
	}
	got := false
	for _, w := range r.Windows {
		if w.Window != "5h" && w.Window != "week" {
			continue
		}
		if err := m.DB.PutUsage(ctx, a.ID, w.Window, w.Used, w.Quota, w.ResetsAt); err != nil {
			return err
		}
		got = true
	}
	if got {
		m.liveUsage.Store(a.ID, true)
		m.Bus.Publish("usage.updated", "", "", events.UsageUpdated{AccountID: a.ID})
	}
	return nil
}

// SetLiveUsageForTest marks an account as having a live meter reading (tests stand in for the provider's endpoint).
func (m *Manager) SetLiveUsageForTest(accountID string) { m.liveUsage.Store(accountID, true) }
