package core

import (
	"context"
	"encoding/json"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"path/filepath"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/localmodel"
	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// localAccount is the local model account this node serves: the first local-llm account with an account_node row here.
func (m *Manager) localAccount(ctx context.Context) (store.Account, bool) {
	accs, err := m.DB.ListAccounts(ctx)
	if err != nil {
		return store.Account{}, false
	}
	for _, a := range accs {
		if a.Protocol != provider.LocalLLMProtocol {
			continue
		}
		for _, n := range a.Nodes {
			if n.NodeID == m.NodeID && n.Status != "error" {
				return a, true
			}
		}
	}
	return store.Account{}, false
}

func (m *Manager) initLocalModel() {
	m.Local = localmodel.New(localmodel.Options{
		Clock:   m.clk,
		Host:    m.Cfg.LocalModelHost,
		PidFile: filepath.Join(m.Cfg.DataDir, "local-model.pid"),
		OnState: func(st localmodel.Status) { m.Bus.Publish("local_model.state", "", "", st) },
		OnPull:  func(st localmodel.PullStatus) { m.Bus.Publish("local_model.pull", "", "", st) },
		Account: func(ctx context.Context) (localmodel.Config, bool) {
			a, ok := m.localAccount(ctx)
			if !ok {
				return localmodel.Config{}, false
			}
			var s struct {
				Model        string `json:"model"`
				IdleStopSecs int    `json:"idle_stop_secs"`
			}
			json.Unmarshal(a.Settings, &s)
			return localmodel.Config{AccountID: a.ID, Command: a.Command, Model: s.Model, IdleStop: time.Duration(s.IdleStopSecs) * time.Second}, true
		},
	})
	m.Local.CleanupStale() // a server a killed node left behind
}

// HasLocalModel reports whether this node serves a local model account (the local_llm tool is offered then).
func (m *Manager) HasLocalModel(ctx context.Context) bool {
	_, ok := m.localAccount(ctx)
	return ok
}

// DeleteAccount removes an account; removing the local model account stops the server this node started.
func (m *Manager) DeleteAccount(ctx context.Context, id string) error {
	acc, err := m.DB.GetAccount(ctx, id)
	if err != nil {
		return err
	}
	if err := m.DB.DeleteAccount(ctx, id); err != nil {
		return err
	}
	if acc.Protocol == provider.LocalLLMProtocol {
		m.Local.AccountRemoved()
	}
	m.Bus.Publish("account.updated", "", "", events.AccountUpdated{AccountID: id})
	return nil
}

// notAHarness rejects accounts that cannot run agents (the local model).
func notAHarness(acc store.Account) error {
	if acc.Protocol == provider.LocalLLMProtocol {
		return badf("account %q is a local model, not an agent harness: cats cannot run on it", acc.Label)
	}
	return nil
}

// checkLocalAccount validates a new local model account: the protocol and a chosen model.
func checkLocalAccount(a store.Account) error {
	if a.Provider != "ollama" && a.Protocol != provider.LocalLLMProtocol {
		return nil
	}
	if a.Provider != "ollama" || (a.Protocol != "" && a.Protocol != provider.LocalLLMProtocol) {
		return badf("a local model account is provider \"ollama\" with protocol %q", provider.LocalLLMProtocol)
	}
	var s struct {
		Model string `json:"model"`
	}
	if len(a.Settings) > 0 {
		if err := json.Unmarshal(a.Settings, &s); err != nil {
			return badf("settings must be a JSON object")
		}
	}
	if strings.TrimSpace(s.Model) == "" {
		return badf("settings.model is required for a local model account (e.g. \"qwen3:4b-instruct\")")
	}
	return nil
}
