package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"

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
	Value       *string `json:"value"`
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
	s := store.VaultSecret{Name: name, Expose: true}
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
	desc, exp := cur.Description, cur.Expose
	if in.Name != nil && strings.TrimSpace(*in.Name) != cur.Name {
		return cur, badf("a secret's name cannot be changed (delete it and create a new one)")
	}
	if in.Value != nil {
		if err := vaultValueOK(*in.Value); err != nil {
			return cur, err
		}
	}
	if in.Description != nil {
		desc = strings.TrimSpace(*in.Description)
	}
	if in.Expose != nil {
		exp = *in.Expose
	}
	if err := m.DB.UpdateVaultSecret(ctx, id, desc, exp); err != nil {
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

// vaultFor returns what a cat of the project gets: exposed secrets of the project over the global ones, with a value
// on this node. A cat without a project gets none.
func (m *Manager) vaultFor(ctx context.Context, projectID string) []vaultSecret {
	if projectID == "" {
		return nil
	}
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

// withVault adds the cat's vault secrets to env. A secret never overrides a key env already has (account env, git
// credential, attribution): it is skipped and only its name is logged.
func (m *Manager) withVault(ctx context.Context, a store.Agent, env []string) []string {
	have := make(map[string]bool, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		have[k] = true
	}
	for _, v := range m.vaultFor(ctx, a.ProjectID) {
		if have[v.Name] {
			slog.Warn("vault secret skipped: the name is already in the cat's env", "name", v.Name, "agent", a.ID)
			continue
		}
		env = append(env, v.Name+"="+v.Value)
	}
	return env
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
	vs := m.vaultFor(ctx, a.ProjectID)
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

// SecretInfo is what a cat may know about a vault secret it is given: never the value.
type SecretInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope"` // project | global
	HasValue    bool   `json:"has_value"`
}

// AgentSecrets lists the env vars the vault delivers to the cat (project over global).
func (m *Manager) AgentSecrets(ctx context.Context, a store.Agent) []SecretInfo {
	out := []SecretInfo{}
	if a.ProjectID == "" {
		return out
	}
	rows, err := m.DB.ListVaultSecretsFor(ctx, a.ProjectID, m.NodeID)
	if err != nil {
		return out
	}
	by := map[string]SecretInfo{}
	for _, r := range rows { // global first, a project secret overwrites
		if !r.Expose {
			continue
		}
		sc := "global"
		if r.ProjectID != nil {
			sc = "project"
		}
		by[r.Name] = SecretInfo{r.Name, r.Description, sc, r.HasValue}
	}
	for _, v := range by {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// index writes a search entry for a cat's content with the cat's vault values replaced (the one choke point for
// every search_index write that carries cat or user text of a cat's project).
func (m *Manager) index(ctx context.Context, a store.Agent, kind, refID, title, body string) {
	rd := newRedactor(m.vaultFor(ctx, a.ProjectID))
	m.DB.Index(ctx, kind, refID, string(rd.replaceAll([]byte(title))), string(rd.replaceAll([]byte(body))))
}

// RedactArgs replaces the cat's vault values in the JSON arguments of one of its MCP tool calls, so nothing a cat
// echoes into a note, canvas item, purr or message is stored or synced with a value in it.
func (m *Manager) RedactArgs(ctx context.Context, a store.Agent, args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return args
	}
	return redactJSON(m.vaultFor(ctx, a.ProjectID), args)
}
