package core

import (
	"context"
	"os"
	"path/filepath"

	"github.com/jaimevisser/meowstro/backend/internal/dirname"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// cliPrevKeyPrefix + account id is a node-local setting: the login status an account had on this node before its
// CLI went missing, restored when the CLI is back (a login is not lost because the CLI was reinstalled).
const cliPrevKeyPrefix = "accounts.cli_prev."

// lookCLI is Config.LookCLI, or LookCLI.
func (m *Manager) lookCLI(name string) string {
	if m.Cfg.LookCLI != nil {
		return m.Cfg.LookCLI(name)
	}
	return LookCLI(name)
}

// accountCLI is the executable an account runs on this node ("" = none to check: the fake and the local model).
func accountCLI(a store.Account) string {
	if a.Protocol == "fake" || a.Protocol == provider.LocalLLMProtocol {
		return ""
	}
	if a.Command != "" {
		return a.Command
	}
	return provider.DefaultCommand(a.Provider)
}

// RefreshAccountReadiness brings this node's account_node rows in line with what the node can use now (login slice
// 1 of docs/providers.md "Credential portability"). Every account that runs a CLI gets a row here: cli_missing when
// its CLI is not found (LookCLI, so a CLI installed later counts on the next check, without a restart),
// else token_pending for a token account whose sealed token has not arrived, else its login state (a token account
// with its token is ready; an account never signed in here is logged_out). Rows that change sync to the other
// nodes (account_node is an owned table) and publish account.updated. Runs at start, on GET /accounts and
// GET /providers, when an account arrives by sync and when a token arrives.
func (m *Manager) RefreshAccountReadiness(ctx context.Context) {
	accs, err := m.DB.ListAccounts(ctx)
	if err != nil {
		return
	}
	for _, a := range accs {
		m.refreshReadiness(ctx, a)
	}
}

// refreshAccountReadiness is RefreshAccountReadiness for one account.
func (m *Manager) refreshAccountReadiness(ctx context.Context, accountID string) {
	if a, err := m.DB.GetAccount(ctx, accountID); err == nil {
		m.refreshReadiness(ctx, a)
	}
}

func (m *Manager) refreshReadiness(ctx context.Context, a store.Account) {
	cli := accountCLI(a)
	if cli == "" {
		return
	}
	m.readyMu.Lock() // it runs from requests, sync apply and secret arrival
	defer m.readyMu.Unlock()
	if fresh, err := m.DB.GetAccount(ctx, a.ID); err == nil { // the list may be stale by now
		a = fresh
	} else {
		return
	}
	var row *store.AccountNode
	for i := range a.Nodes {
		if a.Nodes[i].NodeID == m.NodeID {
			row = &a.Nodes[i]
		}
	}
	cur, login := "", ""
	if row != nil {
		cur, login = row.Status, row.Status
	}
	prevKey := cliPrevKeyPrefix + a.ID
	if cur == store.AccountCLIMissing {
		login, _ = m.DB.GetSetting(ctx, prevKey)
	}
	if login != store.AccountReady && login != store.AccountLoggedOut && login != store.AccountError {
		login = "" // not a login state (token_pending, unknown): derived again below
	}
	switch {
	case a.CredentialKind == "token" && !m.DB.HasAccountSecret(ctx, a.ID, m.NodeID):
		login = store.AccountTokenPending
	case login == "" && a.CredentialKind == "token":
		login = store.AccountReady
	case login == "":
		login = store.AccountLoggedOut
	}
	want := login
	if m.lookCLI(cli) == "" {
		want = store.AccountCLIMissing
		if cur != store.AccountCLIMissing && login != store.AccountTokenPending {
			_ = m.DB.SetSetting(ctx, prevKey, login)
		}
	} else if cur == store.AccountCLIMissing {
		_ = m.DB.DeleteSetting(ctx, prevKey)
	}
	if row != nil && want == cur {
		return
	}
	home := ""
	if row != nil {
		home = row.HomePath
	}
	if home == "" {
		dir, err := dirname.Claim(m.Cfg.AccountsRoot(), dirname.Safe(a.Provider+"-"+a.Label, "account"), "")
		if err != nil {
			return
		}
		home = filepath.Join(dir, "home")
		if os.MkdirAll(home, 0o700) != nil {
			return
		}
	}
	if m.DB.SetAccountNode(ctx, a.ID, m.NodeID, home, want) == nil {
		m.Bus.Publish("account.updated", "", "", events.AccountUpdated{AccountID: a.ID})
	}
}
