package core

import (
	"context"
	"path/filepath"

	"github.com/jaimevisser/meowstro/backend/internal/core/issuesync"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/mesh"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Wiring of the service subpackages (internal/core/vault, internal/core/issuesync): what they need from the node.
// Manager constructs them in New and holds them as fields; their own state and locks stay inside them.

func (m *Manager) newMesh() *mesh.Client {
	return mesh.New(mesh.Deps{NodeID: m.NodeID, Node: m.DB.GetNode, Sign: m.signCall, Dialer: m.Cfg.MeshDialer,
		WrapTransport: m.Cfg.MeshWrapTransport})
}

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
		Mask:           m.projectText, // outbound sink: a comment may land on a public issue
	})
}

func (m *Manager) newVault() *vault.Service {
	return vault.New(vault.Deps{
		DB: m.DB, Bus: m.Bus, NodeID: m.NodeID, Seal: m.seal, Open: m.open, Approvals: vaultApprovals{m}, Clock: m.clk,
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
