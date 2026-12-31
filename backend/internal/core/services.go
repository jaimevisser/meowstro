package core

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/jaimevisser/meowstro/backend/internal/core/issuesync"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Wiring of the service subpackages (internal/core/vault, internal/core/issuesync): what they need from the node.
// Manager constructs them in New and holds them as fields; their own state and locks stay inside them.

func (m *Manager) newIssueSync() *issuesync.Service {
	return issuesync.New(issuesync.Deps{
		DB: m.DB, Bus: m.Bus, NodeID: m.NodeID,
		Credential: func(ctx context.Context, p store.Project) (string, string, string, bool) {
			c, tok, ok := m.projectCredential(ctx, p)
			return c.Kind, c.Host, tok, ok
		},
		RepoPath: repoPath,
		APIBase:  func(kind, host string) string { return GitAPIBase(kind, host) }, // late-bound: tests replace GitAPIBase
		Client:   gitHTTP,
		Post: func(ctx context.Context, kind, host, token, path string, body any) error {
			return gitAPI(ctx, kind, host, token, "POST", path, body, nil)
		},
		PublishBacklog: m.publishBacklog,
		Mask: func(ctx context.Context, projectID, text string) string {
			return m.Vault.Masker(ctx, projectID).String(text)
		},
	})
}

func (m *Manager) newVault() *vault.Service {
	return vault.New(vault.Deps{
		DB: m.DB, Bus: m.Bus, NodeID: m.NodeID, Seal: m.seal, Open: m.open, Approvals: vaultApprovals{m},
		Env: func() vault.EnvConfig {
			return vault.EnvConfig{NodeURL: m.Cfg.MCPBase, Helper: m.Cfg.SecretHelper, HooksDir: filepath.Join(m.Cfg.DataDir, "hooks")}
		},
	})
}

// vaultApprovals asks for `ask` secrets with an approval Hairball whose answer is delivered through m.waiters.
type vaultApprovals struct{ m *Manager }

func (v vaultApprovals) Ask(ctx context.Context, agentID, title, body string) (string, <-chan string, error) {
	f, err := v.m.PostFeed(ctx, FeedSpec{AgentID: agentID, Kind: "approval", Title: title, Body: body, Options: []string{"Allow", "Deny"}, KeepStatus: true})
	if err != nil {
		return "", nil, err
	}
	ch := make(chan string, 1)
	v.m.mu.Lock()
	v.m.waiters[f.ID] = ch
	v.m.mu.Unlock()
	return f.ID, ch, nil
}

func (v vaultApprovals) Stop(id string) bool {
	v.m.mu.Lock()
	defer v.m.mu.Unlock()
	_, still := v.m.waiters[id]
	delete(v.m.waiters, id)
	return still
}

// redactContent returns the message content with the cat's vault values replaced.
func (m *Manager) redactContent(ctx context.Context, a store.Agent, content any) any {
	k := m.Vault.CatMasker(ctx, a)
	if k.Empty() {
		return content
	}
	b, err := json.Marshal(content)
	if err != nil {
		return content
	}
	if out := k.JSON(b); !bytes.Equal(out, b) {
		return json.RawMessage(out)
	}
	return content
}

// index writes a search entry for a cat's content with the cat's vault values replaced (the one choke point for
// every search_index write that carries cat or user text of a cat's project).
func (m *Manager) index(ctx context.Context, a store.Agent, kind, refID, title, body string) {
	k := m.Vault.CatMasker(ctx, a)
	m.DB.Index(ctx, kind, refID, k.String(title), k.String(body))
}

// RedactArgs replaces the cat's vault values in the JSON arguments of one of its MCP tool calls, so nothing a cat
// echoes into a note, canvas item, purr or message is stored or synced with a value in it.
func (m *Manager) RedactArgs(ctx context.Context, a store.Agent, args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return args
	}
	return m.Vault.CatMasker(ctx, a).JSON(args)
}
