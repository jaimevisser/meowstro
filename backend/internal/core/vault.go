package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Credential vault (docs/api.md "Vault"): named secrets, sealed at rest, delivered to cats as env vars.

var vaultNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

const (
	maxVaultValue    = 64 << 10
	minRedactLen     = 8 // shorter values are not redacted (too many false hits)
	vaultSecretToken = "‹secret:%s›"
)

var vaultReserved = map[string]bool{"PATH": true, "HOME": true, "USER": true, "SHELL": true, "TERM": true, "PWD": true, "TMPDIR": true,
	"GH_TOKEN": true, "GH_HOST": true, "GITLAB_TOKEN": true, "GITLAB_HOST": true, "GITHUB_TOKEN": true, "COPILOT_GITHUB_TOKEN": true}

func vaultNameOK(n string) error {
	if !vaultNameRe.MatchString(n) {
		return badf("name must match ^[A-Z][A-Z0-9_]*$ (max 64)")
	}
	if vaultReserved[n] || strings.HasPrefix(n, "MEOWSTRO_") || strings.HasPrefix(n, "GIT_") || strings.HasPrefix(n, "LD_") || strings.HasPrefix(n, "DYLD_") ||
		strings.HasPrefix(n, "CLAUDE_") || strings.HasPrefix(n, "ANTHROPIC_") || strings.HasPrefix(n, "COPILOT_") {
		return badf("%s is reserved", n)
	}
	return nil
}

func vaultValueOK(v string) error {
	if v == "" {
		return badf("value is empty")
	}
	if len(v) > maxVaultValue || strings.ContainsRune(v, 0) {
		return badf("value is too long (max 64 KiB) or contains NUL")
	}
	return nil
}

func (m *Manager) vaultPublish(s store.VaultSecret) {
	pid := ""
	if s.ProjectID != nil {
		pid = *s.ProjectID
	}
	m.Bus.Publish("secrets.changed", "", pid, map[string]any{"id": s.ID, "project_id": s.ProjectID})
}

// ListSecrets lists one scope ("" = global).
func (m *Manager) ListSecrets(ctx context.Context, projectID string) ([]store.VaultSecret, error) {
	if projectID != "" {
		if _, err := m.DB.GetProject(ctx, projectID); err != nil {
			return nil, err
		}
	}
	return m.DB.ListVaultSecrets(ctx, projectID, m.NodeID)
}

type SecretInput struct {
	Name        *string `json:"name"` // create only: a name never changes (PUT: 400 if it differs)
	Description *string `json:"description"`
	Expose      *bool   `json:"expose"`
	Mode        *string `json:"mode"`    // auto | on_demand | ask (create default: on_demand)
	Kittens     *bool   `json:"kittens"` // false denies agent-kind cats (default true)
	Value       *string `json:"value"`
}

// Vault modes: how a secret reaches a cat.
const (
	VaultAuto     = "auto"      // injected into the env at spawn (opt-in)
	VaultOnDemand = "on_demand" // fetched with `meowstro secret`
	VaultAsk      = "ask"       // fetched only after the user allows it
)

func vaultModeOK(m string) error {
	switch m {
	case VaultAuto, VaultOnDemand, VaultAsk:
		return nil
	}
	return badf("mode must be auto, on_demand or ask")
}

func (m *Manager) CreateSecret(ctx context.Context, projectID string, in SecretInput) (store.VaultSecret, error) {
	if projectID != "" {
		if _, err := m.DB.GetProject(ctx, projectID); err != nil {
			return store.VaultSecret{}, err
		}
	}
	if in.Name == nil {
		return store.VaultSecret{}, badf("name is required")
	}
	name := strings.TrimSpace(*in.Name)
	if err := vaultNameOK(name); err != nil {
		return store.VaultSecret{}, err
	}
	if in.Value != nil {
		if err := vaultValueOK(*in.Value); err != nil {
			return store.VaultSecret{}, err
		}
	}
	s := store.VaultSecret{Name: name, Expose: true, Mode: VaultOnDemand, Kittens: true}
	if in.Mode != nil {
		if err := vaultModeOK(*in.Mode); err != nil {
			return s, err
		}
		s.Mode = *in.Mode
	}
	if in.Kittens != nil {
		s.Kittens = *in.Kittens
	}
	if projectID != "" {
		s.ProjectID = &projectID
	}
	if in.Description != nil {
		s.Description = strings.TrimSpace(*in.Description)
	}
	if in.Expose != nil {
		s.Expose = *in.Expose
	}
	s, err := m.DB.CreateVaultSecret(ctx, s)
	if store.IsUnique(err) {
		return s, fmt.Errorf("%w: a secret named %s already exists in this scope", ErrConflict, name)
	}
	if err != nil {
		return s, err
	}
	return m.finishSecret(ctx, s.ID, in.Value)
}

func (m *Manager) UpdateSecret(ctx context.Context, id string, in SecretInput) (store.VaultSecret, error) {
	cur, err := m.DB.GetVaultSecret(ctx, id, m.NodeID)
	if err != nil {
		return cur, err
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != cur.Name {
		return cur, badf("a secret's name cannot be changed (delete it and create a new one)")
	}
	if in.Value != nil {
		if err := vaultValueOK(*in.Value); err != nil {
			return cur, err
		}
	}
	if in.Mode != nil {
		if err := vaultModeOK(*in.Mode); err != nil {
			return cur, err
		}
	}
	next := cur
	if in.Description != nil {
		next.Description = strings.TrimSpace(*in.Description)
	}
	if in.Expose != nil {
		next.Expose = *in.Expose
	}
	if in.Mode != nil {
		next.Mode = *in.Mode
	}
	if in.Kittens != nil {
		next.Kittens = *in.Kittens
	}
	if err := m.DB.UpdateVaultSecret(ctx, next); err != nil {
		return cur, err
	}
	return m.finishSecret(ctx, id, in.Value)
}

func (m *Manager) finishSecret(ctx context.Context, id string, value *string) (store.VaultSecret, error) {
	if value != nil {
		ct, err := m.seal([]byte(*value))
		if err != nil {
			return store.VaultSecret{}, err
		}
		if err := m.DB.PutVaultValue(ctx, id, m.NodeID, ct); err != nil {
			return store.VaultSecret{}, err
		}
	}
	s, err := m.DB.GetVaultSecret(ctx, id, m.NodeID)
	if err == nil {
		m.vaultPublish(s)
	}
	return s, err
}

func (m *Manager) DeleteSecret(ctx context.Context, id string) error {
	s, err := m.DB.GetVaultSecret(ctx, id, m.NodeID)
	if err != nil {
		return err
	}
	if err := m.DB.DeleteVaultSecret(ctx, id); err != nil {
		return err
	}
	m.vaultPublish(s)
	return nil
}

// vaultSecret is one delivered secret (value in memory only).
type vaultSecret struct{ Name, Value string }

// vaultFor returns the values a cat of the project can see (to mask them): exposed secrets of the project over the
// global ones, any mode, with a value on this node. projectID "" = the global ones only.
func (m *Manager) vaultFor(ctx context.Context, projectID string) []vaultSecret {
	rows, cts, err := m.DB.VaultSecretsFor(ctx, projectID, m.NodeID)
	if err != nil {
		return nil
	}
	by := map[string]vaultSecret{} // rows are ordered global first, so a project secret overwrites
	for _, r := range rows {
		if !r.Expose || vaultNameOK(r.Name) != nil {
			continue
		}
		plain, err := m.open(cts[r.ID])
		if err != nil || len(plain) == 0 {
			continue
		}
		by[r.Name] = vaultSecret{r.Name, string(plain)}
	}
	out := make([]vaultSecret, 0, len(by))
	for _, v := range by {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// vaultProject is the project whose vault a cat uses: its own, or a Purrvisor's primary project ("" = none: the
// cat can fetch the global secrets only).
func vaultProject(a store.Agent) string {
	if a.ProjectID != "" {
		return a.ProjectID
	}
	return primaryProject(a)
}

// catVault is vaultFor the cat's vault project: every value it could fetch or was given, for masking.
func (m *Manager) catVault(ctx context.Context, a store.Agent) []vaultSecret {
	return m.vaultFor(ctx, vaultProject(a))
}

// isKitten: an agent-kind cat (a Purrvisor's worker), which a secret with kittens=false denies.
func isKitten(a store.Agent) bool { return a.Kind != "purrvisor" }

// Env vars the `meowstro secret` helper reads (docs/api.md "On-demand secrets").
const (
	envNodeURL  = "MEOWSTRO_NODE_URL"
	envCatToken = "MEOWSTRO_CAT_TOKEN"
)

// withVault adds the helper env (node URL and the cat's secrets token) and the cat's `auto` secrets to env. Auto
// secrets go only to cats with a project (Purrvisors fetch on demand), and never to a kitten when kittens=false.
// A secret never overrides a key env already has (account env, git credential, attribution): it is skipped and only
// its name is logged.
func (m *Manager) withVault(ctx context.Context, a store.Agent, env []string) []string {
	have := make(map[string]bool, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		have[k] = true
	}
	if m.Cfg.MCPBase != "" && a.NodeID == m.NodeID {
		m.ensureSecretHelper()
		env = append(env, envNodeURL+"="+strings.TrimRight(m.Cfg.MCPBase, "/"), envCatToken+"="+m.SecretToken(a.ID))
	}
	if a.ProjectID == "" {
		return env
	}
	rows, cts, err := m.DB.VaultSecretsFor(ctx, a.ProjectID, m.NodeID)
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
		if !r.Expose || r.Mode != VaultAuto || (!r.Kittens && isKitten(a)) || vaultNameOK(n) != nil {
			continue
		}
		if have[n] {
			slog.Warn("vault secret skipped: the name is already in the cat's env", "name", n, "agent", a.ID)
			continue
		}
		plain, err := m.open(cts[r.ID])
		if err != nil || len(plain) == 0 {
			continue
		}
		env = append(env, n+"="+string(plain))
	}
	return env
}

// SecretToken returns (creating if needed) the cat's token for the on-demand secrets endpoint. It is separate from
// the MCP token: it sits in the env of every process the cat starts, so it can fetch secrets (logged, scoped, maybe
// asked) and nothing else. In memory only: a node restart issues new ones, the next turn/task/terminal gets it.
func (m *Manager) SecretToken(agentID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.secTok[agentID]; ok {
		return t
	}
	b := make([]byte, 24)
	rand.Read(b)
	t := hex.EncodeToString(b)
	m.secTok[agentID] = t
	m.secTokens[t] = agentID
	return t
}

// AgentForSecretToken resolves a secrets token. Every known token is compared in constant time (no early exit, no
// map lookup keyed by the guess), so the timing says nothing about how close a guess was.
func (m *Manager) AgentForSecretToken(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	found := ""
	for t, id := range m.secTokens {
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 {
			found = id
		}
	}
	return found, found != ""
}

// secretHelper is the `meowstro` command on a cat's PATH: it only runs `meowstro secret ...` (never a second node).
const secretHelperScript = `#!/bin/sh
# Installed by Meowstro: on-demand vault secrets. Usage: meowstro secret run NAME [NAME..] -- cmd args | meowstro secret get NAME
if [ "$1" != secret ]; then
  echo "usage: meowstro secret run NAME [NAME..] [--reason TEXT] -- cmd [args] | meowstro secret get NAME [--reason TEXT]" >&2
  exit 2
fi
exec %s "$@"
`

// ensureSecretHelper (re)writes <data>/hooks-bin/meowstro, which is already first on the cat's PATH (git wrapper).
// Without Cfg.SecretHelper (a binary with the `secret` subcommand) nothing is written.
func (m *Manager) ensureSecretHelper() {
	if m.Cfg.SecretHelper == "" {
		return
	}
	dir := gitx.WrapperDir(filepath.Join(m.Cfg.DataDir, "hooks"))
	p := filepath.Join(dir, "meowstro")
	want := fmt.Sprintf(secretHelperScript, shellQuote(m.Cfg.SecretHelper))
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

// SecretFetch is one on-demand request of a cat (docs/api.md "On-demand secrets").
type SecretFetch struct {
	Names   []string `json:"names"`
	Reason  string   `json:"reason"`
	Command string   `json:"command"` // what `secret run` will start, shown in an ask (redacted, capped)
	Probe   bool     `json:"probe"`   // only say which of the names will ask the user (no values, nothing logged)
}

// SecretAskNames returns the names (of those given) that resolve, for this cat, to a secret in mode ask, so the
// helper can say it is waiting before it blocks. It tells nothing list_secrets does not: unknown or refused names
// are simply left out. No value, no log entry.
func (m *Manager) SecretAskNames(ctx context.Context, agentID string, names []string) ([]string, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil || a.EndedAt != 0 || a.NodeID != m.NodeID {
		return nil, fmt.Errorf("%w: this cat cannot fetch secrets here", ErrForbidden)
	}
	if len(names) == 0 || len(names) > maxFetchNames {
		return nil, badf("give 1 to %d secret names", maxFetchNames)
	}
	out := []string{}
	for _, n := range names {
		if s, why := m.resolveSecret(ctx, a, vaultProject(a), strings.TrimSpace(n)); why == "" && s.Mode == VaultAsk {
			out = append(out, s.Name)
		}
	}
	return out, nil
}

// FetchedSecret is a granted value; it only ever goes into the 200 body of POST /cat/secrets.
type FetchedSecret struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// SecretDenied is a refused fetch: which name and why (a code, never a value).
type SecretDenied struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

func (e SecretDenied) Error() string { return "secret " + e.Name + " denied: " + e.Why }

const maxFetchNames = 32

// FetchSecrets checks and returns the named secrets for the cat, all or nothing: names are handled in order and the
// first denial stops (no later ask is posted). Every name is checked against the database at call time (deleted,
// mode, expose, kittens), so a revoked secret is refused at once. Every decision is written to the access log.
func (m *Manager) FetchSecrets(ctx context.Context, agentID string, in SecretFetch) ([]FetchedSecret, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil || a.EndedAt != 0 || a.NodeID != m.NodeID {
		return nil, fmt.Errorf("%w: this cat cannot fetch secrets here", ErrForbidden)
	}
	if len(in.Names) == 0 || len(in.Names) > maxFetchNames {
		return nil, badf("give 1 to %d secret names", maxFetchNames)
	}
	proj := vaultProject(a)
	rd := newRedactor(m.vaultFor(ctx, proj))
	reason := truncate(strings.TrimSpace(string(rd.replaceAll([]byte(in.Reason)))), 300)
	command := truncate(strings.TrimSpace(string(rd.replaceAll([]byte(in.Command)))), 300)
	out := make([]FetchedSecret, 0, len(in.Names))
	for _, name := range in.Names {
		name = strings.TrimSpace(name)
		if vaultNameOK(name) != nil {
			return nil, badf("%q is not a secret name", truncate(name, 70))
		}
		v, sec, why, asked := m.fetchOne(ctx, a, proj, name, reason, command)
		entry := store.VaultAccess{Name: name, AgentID: a.ID, AgentName: a.Name, Reason: reason, Asked: asked, Why: why, Outcome: "granted"}
		if proj != "" {
			entry.ProjectID = &proj
		}
		if why != "" {
			entry.Outcome = "denied"
		}
		var logged []store.VaultSecret
		if sec.ID != "" {
			logged = []store.VaultSecret{sec}
		} else if why == "unknown" {
			// not in the cat's scope: log against a same-named secret elsewhere (another project's), so the user
			// sees the attempt on that secret; the cat only learns "unknown"
			if others, err := m.DB.VaultSecretsNamed(ctx, name, m.NodeID); err == nil && len(others) > 0 {
				logged, entry.Why = others, "scope"
			}
		}
		m.logAccess(ctx, entry, logged)
		if why != "" {
			if entry.Why == "scope" {
				why = "unknown" // never tell the cat that another project has it
			}
			return nil, SecretDenied{Name: name, Why: why}
		}
		out = append(out, FetchedSecret{Name: name, Value: v})
	}
	return out, nil
}

func (m *Manager) logAccess(ctx context.Context, e store.VaultAccess, secrets []store.VaultSecret) {
	ctx = context.WithoutCancel(ctx) // an abandoned ask is logged after the helper's request context was cancelled
	if len(secrets) == 0 {
		if _, err := m.DB.AddVaultAccess(ctx, e); err != nil {
			slog.Warn("vault access log", "err", err)
		}
		return
	}
	for _, s := range secrets {
		id := s.ID
		e.SecretID = &id
		if _, err := m.DB.AddVaultAccess(ctx, e); err != nil {
			slog.Warn("vault access log", "err", err)
		}
		pid := ""
		if s.ProjectID != nil {
			pid = *s.ProjectID
		}
		m.Bus.Publish("secrets.accessed", "", pid, map[string]any{"id": s.ID, "project_id": s.ProjectID, "outcome": e.Outcome})
	}
}

// fetchOne decides one name: the value, the secret it resolved to (zero when none), a denial code ("" = granted)
// and whether the user was asked.
func (m *Manager) fetchOne(ctx context.Context, a store.Agent, proj, name, reason, command string) (string, store.VaultSecret, string, bool) {
	s, why := m.resolveSecret(ctx, a, proj, name)
	if why != "" {
		return "", s, why, false
	}
	if s.Mode != VaultAsk {
		v, why := m.secretValue(ctx, s)
		return v, s, why, false
	}
	if ok, why := m.askSecret(ctx, a, s, reason, command); !ok {
		return "", s, why, true
	}
	// the user allowed it: check again, the secret may have been deleted or changed while the ask was open
	s2, why := m.resolveSecret(ctx, a, proj, name)
	if why != "" || s2.ID != s.ID {
		if why == "" {
			why = "changed"
		}
		return "", s, why, true
	}
	v, why := m.secretValue(ctx, s2)
	return v, s2, why, true
}

// resolveSecret finds the name in the cat's scope (a project secret over a global one) and applies the static
// checks. The returned secret is set whenever the name resolved, also on a denial.
func (m *Manager) resolveSecret(ctx context.Context, a store.Agent, proj, name string) (store.VaultSecret, string) {
	rows, err := m.DB.ListVaultSecretsFor(ctx, proj, m.NodeID)
	if err != nil {
		return store.VaultSecret{}, "unavailable"
	}
	var s store.VaultSecret
	for _, r := range rows { // global first, the project's own overwrites
		if r.Name == name {
			s = r
		}
	}
	switch {
	case s.ID == "":
		return s, "unknown"
	case !s.Expose:
		return s, "not_exposed"
	case !s.Kittens && isKitten(a):
		return s, "kittens"
	case !s.HasValue:
		return s, "no_value"
	}
	return s, ""
}

func (m *Manager) secretValue(ctx context.Context, s store.VaultSecret) (string, string) {
	ct, err := m.DB.VaultValue(ctx, s.ID, m.NodeID)
	if err != nil {
		return "", "no_value"
	}
	plain, err := m.open(ct)
	if err != nil || len(plain) == 0 {
		return "", "no_value"
	}
	return string(plain), ""
}

func isAllow(ans string) bool {
	return strings.EqualFold(ans, "allow") || strings.EqualFold(ans, "approve") || strings.EqualFold(ans, "yes")
}

// SetVaultAskTimeout shortens the ask timeout (tests).
func (m *Manager) SetVaultAskTimeout(d time.Duration) { m.vaultAskTimeout = d }

// VaultAskTimeout is how long an `ask` secret waits for the user before it is denied.
const VaultAskTimeout = 5 * time.Minute

// askSecret posts an approval Hairball to the user (never to a Purrvisor: a supervisor does not approve secrets for
// its own kittens) and waits for Allow / Deny until the timeout, which denies. One approval is one fetch.
func (m *Manager) askSecret(ctx context.Context, a store.Agent, s store.VaultSecret, reason, command string) (bool, string) {
	scope := "global"
	if s.ProjectID != nil {
		scope = "project"
	}
	body := fmt.Sprintf("**%s** wants the %s secret `%s` (one fetch).", a.Name, scope, s.Name)
	if reason != "" {
		body += "\n\nReason: " + reason
	} else {
		body += "\n\nNo reason given."
	}
	if command != "" {
		body += "\n\nFor: `" + strings.ReplaceAll(command, "`", "'") + "`"
	}
	timeout := m.vaultAskTimeout
	if timeout <= 0 {
		timeout = VaultAskTimeout
	}
	body += fmt.Sprintf("\n\nNo answer within %s denies it.", timeout.Round(time.Second))
	f, err := m.PostFeed(ctx, FeedSpec{AgentID: a.ID, Kind: "approval", Title: "Allow " + a.Name + " to read secret " + s.Name + "?", Body: body,
		Options: []string{"Allow", "Deny"}, KeepStatus: true})
	if err != nil {
		return false, "unavailable"
	}
	ch := make(chan string, 1)
	m.mu.Lock()
	m.waiters[f.ID] = ch
	m.mu.Unlock()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case ans := <-ch:
		if isAllow(ans) {
			return true, ""
		}
		return false, "refused"
	case <-t.C:
	case <-ctx.Done(): // the helper went away (killed, Ctrl-C, a tool timeout): nobody waits for the answer any more
	}
	m.mu.Lock()
	_, still := m.waiters[f.ID]
	delete(m.waiters, f.ID)
	m.mu.Unlock()
	if !still { // answered at the same moment: take the answer
		select {
		case ans := <-ch:
			if isAllow(ans) {
				return true, ""
			}
			return false, "refused"
		default:
		}
	}
	bg := context.Background()
	if err := m.DB.ResolveFeed(bg, f.ID, "dismissed", "timed out"); err == nil {
		if f2, err := m.DB.GetFeedItem(bg, f.ID); err == nil {
			m.Bus.Publish("feed.updated", a.ID, a.ProjectID, f2)
		}
	}
	if ctx.Err() != nil {
		return false, "abandoned"
	}
	return false, "timeout"
}

// redactor replaces vault values (>= minRedactLen) in text with ‹secret:NAME›.
type redactor struct {
	vals  []vaultSecret // longest first
	carry []byte
	final bool
}

func newRedactor(vs []vaultSecret) *redactor {
	var vals []vaultSecret
	for _, v := range vs {
		if len(v.Value) >= minRedactLen {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil
	}
	sort.Slice(vals, func(i, j int) bool { return len(vals[i].Value) > len(vals[j].Value) })
	return &redactor{vals: vals}
}

func (r *redactor) replace(s []byte) []byte {
	for _, v := range r.vals {
		s = bytes.ReplaceAll(s, []byte(v.Value), []byte(strings.Replace(vaultSecretToken, "%s", v.Name, 1)))
	}
	return s
}

// Push redacts a streamed chunk. A tail that could be the start of a value is held back until more arrives (or
// final is set), so a value split across chunks is still recognised once it forms in the assembled stream.
func (r *redactor) Push(b []byte) []byte {
	if r == nil {
		return b
	}
	buf := append(r.carry, b...)
	r.carry = nil
	buf = r.replace(append([]byte(nil), buf...))
	if r.final {
		return buf
	}
	hold := 0
	for _, v := range r.vals {
		val := []byte(v.Value)
		for n := min(len(val)-1, len(buf)); n > hold; n-- {
			if bytes.HasSuffix(buf, val[:n]) {
				hold = n
				break
			}
		}
	}
	if hold > 0 {
		r.carry = append([]byte(nil), buf[len(buf)-hold:]...)
		buf = buf[:len(buf)-hold]
	}
	return buf
}

// reset drops a held-back tail (nil-safe).
func (r *redactor) reset() {
	if r != nil {
		r.carry = nil
	}
}

// redactJSON redacts the JSON form of a message (raw and JSON-escaped values).
func redactJSON(vs []vaultSecret, raw []byte) []byte {
	r := newRedactor(vs)
	if r == nil {
		return raw
	}
	out := raw
	for _, v := range r.vals {
		tok := []byte(strings.Replace(vaultSecretToken, "%s", v.Name, 1))
		esc, _ := json.Marshal(v.Value)
		esc = bytes.Trim(esc, `"`)
		out = bytes.ReplaceAll(out, esc, tok)
		out = bytes.ReplaceAll(out, []byte(v.Value), tok)
	}
	return out
}

// redactContent returns the message content with the cat's vault values replaced.
func (m *Manager) redactContent(ctx context.Context, a store.Agent, content any) any {
	vs := m.catVault(ctx, a)
	if len(vs) == 0 {
		return content
	}
	b, err := json.Marshal(content)
	if err != nil {
		return content
	}
	if out := redactJSON(vs, b); !bytes.Equal(out, b) {
		return json.RawMessage(out)
	}
	return content
}

// replaceAll redacts one self-contained chunk (no held-back tail); nil-safe.
func (r *redactor) replaceAll(b []byte) []byte {
	if r == nil {
		return b
	}
	return r.replace(append([]byte(nil), b...))
}

// SecretUsage tells a cat how to use its secrets (list_secrets result).
const SecretUsage = "Never values here. on_demand/ask: `meowstro secret run NAME [NAME..] --reason \"why\" -- cmd args` runs cmd with them in its env only " +
	"(exit code passed through; 125 = denied), or `$(meowstro secret get NAME)` inline. ask waits up to 5 min for the user: run it with task_start, " +
	"or give your shell tool a timeout of 6+ min (the default 2 min kills it first). auto: already in your env as $NAME. " +
	"Output containing a value is masked as ‹secret:NAME›."

// SecretInfo is what a cat may know about a vault secret it can use: never the value.
type SecretInfo struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"` // auto (already in your env as $NAME) | on_demand | ask
	Scope       string `json:"scope"`
	Description string `json:"description,omitempty"`
}

// AgentSecrets lists the secrets the cat can use (project over global), with the mode as it applies to this cat:
// an auto secret it was not given at spawn (a Purrvisor's) is on_demand for it. Secrets it would be denied
// (not exposed, kittens=false for a kitten) are left out.
func (m *Manager) AgentSecrets(ctx context.Context, a store.Agent) []SecretInfo {
	out := []SecretInfo{}
	rows, err := m.DB.ListVaultSecretsFor(ctx, vaultProject(a), m.NodeID) // "" = global only
	if err != nil {
		return out
	}
	by := map[string]store.VaultSecret{}
	for _, r := range rows { // global first, a project secret overwrites
		by[r.Name] = r
	}
	for _, r := range by {
		if !r.Expose || (!r.Kittens && isKitten(a)) {
			continue
		}
		sc := "global"
		if r.ProjectID != nil {
			sc = "project"
		}
		mode := r.Mode
		if mode == VaultAuto && a.ProjectID == "" {
			mode = VaultOnDemand
		}
		out = append(out, SecretInfo{r.Name, mode, sc, r.Description})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// index writes a search entry for a cat's content with the cat's vault values replaced (the one choke point for
// every search_index write that carries cat or user text of a cat's project).
func (m *Manager) index(ctx context.Context, a store.Agent, kind, refID, title, body string) {
	rd := newRedactor(m.catVault(ctx, a))
	m.DB.Index(ctx, kind, refID, string(rd.replaceAll([]byte(title))), string(rd.replaceAll([]byte(body))))
}

// RedactArgs replaces the cat's vault values in the JSON arguments of one of its MCP tool calls, so nothing a cat
// echoes into a note, canvas item, purr or message is stored or synced with a value in it.
func (m *Manager) RedactArgs(ctx context.Context, a store.Agent, args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return args
	}
	return redactJSON(m.catVault(ctx, a), args)
}

// SecretAccess returns the newest access-log entries of a secret (404 for an unknown id).
func (m *Manager) SecretAccess(ctx context.Context, id string, limit int) ([]store.VaultAccess, error) {
	if _, err := m.DB.GetVaultSecret(ctx, id, m.NodeID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	return m.DB.ListVaultAccess(ctx, id, limit)
}
