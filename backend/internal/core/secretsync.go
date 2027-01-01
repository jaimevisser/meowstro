package core

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/jaimevisser/meowstro/backend/internal/dirname"
	"github.com/jaimevisser/meowstro/backend/internal/seal"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Secrets never travel in the clear (docs/sync.md, stage 4b). A node that holds a secret seals it to the key of every
// paired, pinned node and serves those envelopes at GET /mesh/secrets to that node only; the receiver opens them
// and stores the value the way it stores its own secrets (AES-GCM with its node.key).

const (
	kindAccountSecret = "account_secret"
	kindGitSecret     = "git_credential_secret"
	kindMcp           = "mcp_server"
	kindAccountEnv    = "account_env"
	kindVault         = "vault_secret"
)

type secretItem struct {
	store.SecretVersionRow
	plain []byte
}

// secretItems is every secret this node holds in plaintext, with its version.
func (m *Manager) secretItems(ctx context.Context) []secretItem {
	vs, err := m.DB.ListSecretVersions(ctx)
	if err != nil {
		return nil
	}
	mcps := map[string]store.McpServer{}
	if all, err := m.DB.ListMcpServers(ctx); err == nil {
		for _, s := range all {
			mcps[s.Name] = s
		}
	}
	envs, _ := m.DB.AccountEnvs(ctx)
	var out []secretItem
	for _, v := range vs {
		var plain []byte
		switch v.Kind {
		case kindAccountSecret:
			secs, err := m.DB.Secrets(ctx, v.OwnerID, m.NodeID)
			if ct, ok := secs[v.EnvName]; err == nil && ok {
				plain, _ = m.open(ct)
			}
		case kindGitSecret:
			if ct, err := m.DB.GitCredentialSecret(ctx, v.OwnerID, m.NodeID); err == nil {
				plain, _ = m.open(ct)
			}
		case kindVault:
			if ct, err := m.DB.VaultValue(ctx, v.OwnerID, m.NodeID); err == nil {
				plain, _ = m.open(ct)
			}
		case kindMcp:
			if s, ok := mcps[v.OwnerID]; ok {
				if v.EnvName == "env" {
					plain, _ = json.Marshal(s.Env)
				} else if v.EnvName == "headers" {
					plain, _ = json.Marshal(s.Headers)
				}
			}
		case kindAccountEnv:
			if e, ok := envs[v.OwnerID]; ok {
				plain = []byte(e)
			}
		}
		if plain != nil {
			out = append(out, secretItem{v, plain})
		}
	}
	return out
}

// peerRecipient returns the pinned key of a paired node that may receive secrets.
func (m *Manager) peerRecipient(ctx context.Context, nodeID string) (store.NodeKey, error) {
	n, err := m.DB.GetNode(ctx, nodeID)
	if err != nil || n.IsSelf || n.URL == "" || m.KeyChanged(nodeID) {
		return store.NodeKey{}, ErrForbidden
	}
	k, err := m.DB.GetNodeKey(ctx, nodeID)
	if err != nil {
		return store.NodeKey{}, ErrForbidden
	}
	return k, nil
}

// EnvelopesFor seals everything this node holds that the peer lacks and returns the envelopes addressed to that peer
// (GET /mesh/secrets). A peer that is not paired and pinned gets ErrForbidden.
func (m *Manager) EnvelopesFor(ctx context.Context, peerID string) ([]store.Envelope, error) {
	k, err := m.peerRecipient(ctx, peerID)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for _, it := range m.secretItems(ctx) {
		keep[it.Kind+"|"+it.OwnerID+"|"+it.EnvName] = true
		if m.DB.EnvelopeVersion(ctx, it.Kind, it.OwnerID, it.EnvName, peerID) >= it.Version {
			continue
		}
		ad := seal.AD(it.Kind, it.OwnerID, it.EnvName, peerID, it.Version)
		ct, err := seal.Seal(k.X25519, ad, it.plain)
		if err != nil {
			return nil, err
		}
		e := store.Envelope{Kind: it.Kind, OwnerID: it.OwnerID, EnvName: it.EnvName, RecipientNode: peerID, SenderNode: m.NodeID,
			Version: it.Version, Ciphertext: ct, Sig: m.ident.Sign(seal.EnvelopeMsg(m.NodeID, ad, ct))}
		if err := m.DB.PutEnvelope(ctx, e); err != nil {
			return nil, err
		}
	}
	if err := m.DB.PruneEnvelopes(ctx, peerID, keep); err != nil {
		return nil, err
	}
	return m.DB.EnvelopesFor(ctx, peerID)
}

// RevokeNodeSecrets forgets everything sealed for a node that was unpaired. Secrets it already opened stay with it:
// the user has to rotate them (docs/sync.md).
func (m *Manager) RevokeNodeSecrets(ctx context.Context, nodeID string) error {
	m.setKeyBad(nodeID, false)
	return m.DB.DeleteEnvelopesFor(ctx, nodeID)
}

// SecretsStatus is what the last secrets pull from one peer did.
type SecretsStatus struct {
	OKAt     int64  `json:"ok_at"`
	Applied  int    `json:"applied"`
	Deferred int    `json:"deferred"` // envelopes whose account/credential/server is not here yet
	Error    string `json:"error"`
}

// pullSecrets fetches the envelopes the peer sealed for this node and applies the newer ones.
func (m *Manager) pullSecrets(ctx context.Context, n store.Node) {
	st := SecretsStatus{}
	err := m.fetchSecrets(ctx, n, &st)
	if err != nil {
		st.Error = err.Error()
		slog.Warn("secrets sync", "peer", n.Name, "err", err)
	} else {
		st.OKAt = store.Now()
	}
	m.sy.mu.Lock()
	if m.sy.secrets == nil {
		m.sy.secrets = map[string]SecretsStatus{}
	}
	m.sy.secrets[n.ID] = st
	m.sy.mu.Unlock()
}

func (m *Manager) fetchSecrets(ctx context.Context, n store.Node, st *SecretsStatus) error {
	k, err := m.DB.GetNodeKey(ctx, n.ID)
	if err != nil || !k.RegSent {
		return errors.New("peer not registered yet")
	}
	resp, err := m.peerReq(ctx, n.ID, "GET", "/mesh/secrets", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return errors.New("the peer does not know this node yet")
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("peer answered %s", resp.Status)
	}
	var out struct {
		Envelopes []store.Envelope `json:"envelopes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	for _, e := range out.Envelopes {
		ok, err := m.applyEnvelope(ctx, n, k.Ed25519, e)
		if err != nil {
			slog.Warn("secrets sync: envelope refused", "peer", n.Name, "kind", e.Kind, "err", err)
			continue
		}
		if ok {
			st.Applied++
		} else if m.DB.SecretVersion(ctx, e.Kind, e.OwnerID, e.EnvName) < e.Version {
			st.Deferred++
		}
	}
	return nil
}

// applyEnvelope verifies, opens and stores one envelope. false = nothing to do (already current) or deferred.
func (m *Manager) applyEnvelope(ctx context.Context, from store.Node, senderKey ed25519.PublicKey, e store.Envelope) (bool, error) {
	if e.RecipientNode != m.NodeID || e.SenderNode != from.ID {
		return false, errors.New("envelope not addressed to this node by this peer")
	}
	if e.Version <= m.DB.SecretVersion(ctx, e.Kind, e.OwnerID, e.EnvName) {
		return false, nil
	}
	ad := seal.AD(e.Kind, e.OwnerID, e.EnvName, m.NodeID, e.Version)
	if !ed25519.Verify(senderKey, seal.EnvelopeMsg(e.SenderNode, ad, e.Ciphertext), e.Sig) {
		return false, errors.New("bad sender signature")
	}
	plain, err := m.ident.Open(ad, e.Ciphertext)
	if err != nil {
		return false, errors.New("cannot open envelope")
	}
	var done bool
	switch e.Kind {
	case kindAccountSecret:
		if done = m.DB.HasRow(ctx, "provider_account", e.OwnerID); !done {
			return false, nil
		}
		ct, err := m.seal(plain)
		if err != nil {
			return false, err
		}
		if err := m.DB.PutSecret(ctx, e.OwnerID, m.NodeID, e.EnvName, ct); err != nil {
			return false, err
		}
		m.ensureAccountHome(ctx, e.OwnerID)
	case kindGitSecret:
		if done = m.DB.HasRow(ctx, "git_credential", e.OwnerID); !done {
			return false, nil
		}
		ct, err := m.seal(plain)
		if err != nil {
			return false, err
		}
		if err := m.DB.PutGitCredentialSecret(ctx, e.OwnerID, m.NodeID, ct); err != nil {
			return false, err
		}
	case kindVault:
		if done = m.DB.HasRow(ctx, "vault_secret", e.OwnerID); !done {
			return false, nil
		}
		ct, err := m.seal(plain)
		if err != nil {
			return false, err
		}
		if err := m.DB.PutVaultValue(ctx, e.OwnerID, m.NodeID, ct); err != nil {
			return false, err
		}
		m.Bus.Publish("secrets.changed", "", "", events.Ref{ID: e.OwnerID})
	case kindMcp:
		if done, err = m.DB.SetMcpSecret(ctx, e.OwnerID, e.EnvName, string(plain)); err != nil || !done {
			return false, err
		}
	case kindAccountEnv:
		if done, err = m.DB.SetAccountEnv(ctx, e.OwnerID, string(plain)); err != nil || !done {
			return false, err
		}
	default:
		return false, errors.New("unknown secret kind")
	}
	if err := m.DB.SetSecretVersion(ctx, e.Kind, e.OwnerID, e.EnvName, e.Version); err != nil {
		return false, err
	}
	return true, nil
}

// ensureAccountHome gives an account that arrived by sync a home on this node once its token is here.
func (m *Manager) ensureAccountHome(ctx context.Context, accountID string) {
	if m.DB.HasAccountNode(ctx, accountID, m.NodeID) {
		return
	}
	a, err := m.DB.GetAccount(ctx, accountID)
	if err != nil {
		return
	}
	dir, err := dirname.Claim(m.Cfg.AccountsRoot(), dirname.Safe(a.Provider+"-"+a.Label, "account"), "")
	if err != nil {
		return
	}
	home := filepath.Join(dir, "home")
	if os.MkdirAll(home, 0o700) != nil {
		return
	}
	_ = m.DB.SetAccountNode(ctx, accountID, m.NodeID, home, "ready")
}
