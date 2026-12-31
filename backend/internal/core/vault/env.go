package vault

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Env vars the `meowstro secret` helper reads (docs/api.md "On-demand secrets").
const (
	envNodeURL  = "MEOWSTRO_NODE_URL"
	envCatToken = "MEOWSTRO_CAT_TOKEN"
)

// Env adds the helper env (node URL and the cat's secrets token) and the cat's `auto` secrets to env. Auto
// secrets go only to cats with a project (Purrvisors fetch on demand), and never to a kitten when kittens=false.
// A secret never overrides a key env already has (account env, git credential, attribution): it is skipped and only
// its name is logged.
func (s *Service) Env(ctx context.Context, a store.Agent, env []string) []string {
	have := make(map[string]bool, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		have[k] = true
	}
	cfg := s.d.Env()
	if cfg.NodeURL != "" && a.NodeID == s.d.NodeID {
		s.ensureHelper(cfg)
		env = append(env, envNodeURL+"="+strings.TrimRight(cfg.NodeURL, "/"), envCatToken+"="+s.Token(a.ID))
	}
	if a.ProjectID == "" {
		return env
	}
	rows, cts, err := s.d.DB.VaultSecretsFor(ctx, a.ProjectID, s.d.NodeID)
	if err != nil {
		return env
	}
	by := map[string]store.VaultSecret{} // global first, a project secret overwrites (whatever its mode)
	for _, r := range rows {
		by[r.Name] = r
	}
	names := make([]string, 0, len(by))
	for n := range by {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		r := by[n]
		if !r.Expose || r.Mode != Auto || (!r.Kittens && isKitten(a)) || nameOK(n) != nil {
			continue
		}
		if have[n] {
			slog.Warn("vault secret skipped: the name is already in the cat's env", "name", n, "agent", a.ID)
			continue
		}
		plain, err := s.d.Open(cts[r.ID])
		if err != nil || len(plain) == 0 {
			continue
		}
		env = append(env, n+"="+string(plain))
	}
	return env
}

// Token returns (creating if needed) the cat's token for the on-demand secrets endpoint. It is separate from
// the MCP token: it sits in the env of every process the cat starts, so it can fetch secrets (logged, scoped, maybe
// asked) and nothing else. In memory only: a node restart issues new ones, the next turn/task/terminal gets it.
func (s *Service) Token(agentID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.byAgent[agentID]; ok {
		return t
	}
	b := make([]byte, 24)
	rand.Read(b)
	t := hex.EncodeToString(b)
	s.byAgent[agentID] = t
	s.tokens[t] = agentID
	return t
}

// AgentForToken resolves a secrets token. Every known token is compared in constant time (no early exit, no
// map lookup keyed by the guess), so the timing says nothing about how close a guess was.
func (s *Service) AgentForToken(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := ""
	for t, id := range s.tokens {
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 {
			found = id
		}
	}
	return found, found != ""
}

// helperScript is the `meowstro` command on a cat's PATH: it only runs `meowstro secret ...` (never a second node).
const helperScript = `#!/bin/sh
# Installed by Meowstro: on-demand vault secrets. Usage: meowstro secret run NAME [NAME..] -- cmd args | meowstro secret get NAME
if [ "$1" != secret ]; then
  echo "usage: meowstro secret run NAME [NAME..] [--reason TEXT] -- cmd [args] | meowstro secret get NAME [--reason TEXT]" >&2
  exit 2
fi
exec %s "$@"
`

// ensureHelper (re)writes <data>/hooks-bin/meowstro, which is already first on the cat's PATH (git wrapper).
// Without a helper binary nothing is written.
func (s *Service) ensureHelper(cfg EnvConfig) {
	if cfg.Helper == "" {
		return
	}
	dir := gitx.WrapperDir(cfg.HooksDir)
	p := filepath.Join(dir, "meowstro")
	want := fmt.Sprintf(helperScript, shellQuote(cfg.Helper))
	if old, err := os.ReadFile(p); err == nil && string(old) == want {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Warn("secret helper", "err", err)
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(want), 0o755); err != nil {
		slog.Warn("secret helper", "err", err)
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		slog.Warn("secret helper", "err", err)
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
