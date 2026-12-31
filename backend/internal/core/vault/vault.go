// Package vault is the credential vault service (docs/api.md "Vault"): named secrets, sealed at rest, delivered to
// cats on demand (or as env vars in mode auto), the per-cat secrets tokens, the access log and the values the
// node's outbound sink masks. It owns its state and lock; core.Manager only constructs and wires it.
package vault

import (
	"context"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/coreerr"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

var nameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

const maxValue = 64 << 10

var reserved = map[string]bool{"PATH": true, "HOME": true, "USER": true, "SHELL": true, "TERM": true, "PWD": true, "TMPDIR": true,
	"GH_TOKEN": true, "GH_HOST": true, "GITLAB_TOKEN": true, "GITLAB_HOST": true, "GITHUB_TOKEN": true, "COPILOT_GITHUB_TOKEN": true}

var badf = coreerr.Badf

func nameOK(n string) error {
	if !nameRe.MatchString(n) {
		return badf("name must match ^[A-Z][A-Z0-9_]*$ (max 64)")
	}
	if reserved[n] || strings.HasPrefix(n, "MEOWSTRO_") || strings.HasPrefix(n, "GIT_") || strings.HasPrefix(n, "LD_") || strings.HasPrefix(n, "DYLD_") ||
		strings.HasPrefix(n, "CLAUDE_") || strings.HasPrefix(n, "ANTHROPIC_") || strings.HasPrefix(n, "COPILOT_") {
		return badf("%s is reserved", n)
	}
	return nil
}

func valueOK(v string) error {
	if v == "" {
		return badf("value is empty")
	}
	if len(v) > maxValue || strings.ContainsRune(v, 0) {
		return badf("value is too long (max 64 KiB) or contains NUL")
	}
	return nil
}

// Approvals asks the user (never a Purrvisor) to allow one fetch of an `ask` secret. core implements it with an
// approval Hairball and its waiter.
type Approvals interface {
	// Ask posts the Allow/Deny Hairball for the cat and returns its feed id and the channel its answer arrives on.
	Ask(ctx context.Context, agentID, title, body string) (id string, answer <-chan string, err error)
	// Stop stops waiting for id. It returns false when the answer was already taken (it is then in the channel).
	Stop(id string) bool
}

// EnvConfig is the node configuration the helper env needs. It is read on every use (tests change it after start).
type EnvConfig struct {
	NodeURL  string // base URL cats reach this node on (core.Config.MCPBase); "" = no helper env
	Helper   string // binary with the `secret` subcommand; "" = no `meowstro` wrapper
	HooksDir string // the node's hooks dir; the wrapper goes in its hooks-bin next to the git wrapper
}

// Deps are what the service needs from the node.
type Deps struct {
	DB        *store.DB
	Bus       *events.Bus
	NodeID    string
	Seal      func([]byte) ([]byte, error)
	Open      func([]byte) ([]byte, error)
	Approvals Approvals
	Env       func() EnvConfig
	Clock     clock.Clock // times the ask timeout; nil = the wall clock
}

// Service is the vault. Its lock (mu) is a leaf: nothing else is locked while it is held.
type Service struct {
	d   Deps
	clk clock.Clock

	mu         sync.Mutex
	tokens     map[string]string // secrets token -> agent id (POST /cat/secrets)
	byAgent    map[string]string // agent id -> secrets token
	askTimeout time.Duration     // 0 = AskTimeout
}

// New builds the service.
func New(d Deps) *Service {
	return &Service{d: d, clk: clock.Or(d.Clock), tokens: map[string]string{}, byAgent: map[string]string{}}
}

func (s *Service) publish(v store.VaultSecret) {
	pid := ""
	if v.ProjectID != nil {
		pid = *v.ProjectID
	}
	s.d.Bus.Publish("secrets.changed", "", pid, events.SecretsChanged{ID: v.ID, ProjectID: v.ProjectID})
}

// List lists one scope ("" = global).
func (s *Service) List(ctx context.Context, projectID string) ([]store.VaultSecret, error) {
	if projectID != "" {
		if _, err := s.d.DB.GetProject(ctx, projectID); err != nil {
			return nil, err
		}
	}
	return s.d.DB.ListVaultSecrets(ctx, projectID, s.d.NodeID)
}

// Input creates or edits a secret (nil = unchanged).
type Input struct {
	Name        *string `json:"name"` // create only: a name never changes (PUT: 400 if it differs)
	Description *string `json:"description"`
	Expose      *bool   `json:"expose"`
	Mode        *string `json:"mode"`    // auto | on_demand | ask (create default: on_demand)
	Kittens     *bool   `json:"kittens"` // false denies agent-kind cats (default true)
	Value       *string `json:"value"`
}

// Vault modes: how a secret reaches a cat.
const (
	Auto     = "auto"      // injected into the env at spawn (opt-in)
	OnDemand = "on_demand" // fetched with `meowstro secret`
	Ask      = "ask"       // fetched only after the user allows it
)

func modeOK(m string) error {
	switch m {
	case Auto, OnDemand, Ask:
		return nil
	}
	return badf("mode must be auto, on_demand or ask")
}

// Create adds a secret to a scope ("" = global).
func (s *Service) Create(ctx context.Context, projectID string, in Input) (store.VaultSecret, error) {
	if projectID != "" {
		if _, err := s.d.DB.GetProject(ctx, projectID); err != nil {
			return store.VaultSecret{}, err
		}
	}
	if in.Name == nil {
		return store.VaultSecret{}, badf("name is required")
	}
	name := strings.TrimSpace(*in.Name)
	if err := nameOK(name); err != nil {
		return store.VaultSecret{}, err
	}
	if in.Value != nil {
		if err := valueOK(*in.Value); err != nil {
			return store.VaultSecret{}, err
		}
	}
	v := store.VaultSecret{Name: name, Expose: true, Mode: OnDemand, Kittens: true}
	if in.Mode != nil {
		if err := modeOK(*in.Mode); err != nil {
			return v, err
		}
		v.Mode = *in.Mode
	}
	if in.Kittens != nil {
		v.Kittens = *in.Kittens
	}
	if projectID != "" {
		v.ProjectID = &projectID
	}
	if in.Description != nil {
		v.Description = strings.TrimSpace(*in.Description)
	}
	if in.Expose != nil {
		v.Expose = *in.Expose
	}
	v, err := s.d.DB.CreateVaultSecret(ctx, v)
	if store.IsUnique(err) {
		return v, fmt.Errorf("%w: a secret named %s already exists in this scope", coreerr.ErrConflict, name)
	}
	if err != nil {
		return v, err
	}
	return s.finish(ctx, v.ID, in.Value)
}

// Update edits a secret; its name never changes.
func (s *Service) Update(ctx context.Context, id string, in Input) (store.VaultSecret, error) {
	cur, err := s.d.DB.GetVaultSecret(ctx, id, s.d.NodeID)
	if err != nil {
		return cur, err
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != cur.Name {
		return cur, badf("a secret's name cannot be changed (delete it and create a new one)")
	}
	if in.Value != nil {
		if err := valueOK(*in.Value); err != nil {
			return cur, err
		}
	}
	if in.Mode != nil {
		if err := modeOK(*in.Mode); err != nil {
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
	if err := s.d.DB.UpdateVaultSecret(ctx, next); err != nil {
		return cur, err
	}
	return s.finish(ctx, id, in.Value)
}

func (s *Service) finish(ctx context.Context, id string, value *string) (store.VaultSecret, error) {
	if value != nil {
		ct, err := s.d.Seal([]byte(*value))
		if err != nil {
			return store.VaultSecret{}, err
		}
		if err := s.d.DB.PutVaultValue(ctx, id, s.d.NodeID, ct); err != nil {
			return store.VaultSecret{}, err
		}
	}
	v, err := s.d.DB.GetVaultSecret(ctx, id, s.d.NodeID)
	if err == nil {
		s.publish(v)
	}
	return v, err
}

// Delete removes a secret.
func (s *Service) Delete(ctx context.Context, id string) error {
	v, err := s.d.DB.GetVaultSecret(ctx, id, s.d.NodeID)
	if err != nil {
		return err
	}
	if err := s.d.DB.DeleteVaultSecret(ctx, id); err != nil {
		return err
	}
	s.publish(v)
	return nil
}

// valuesFor returns the values a cat of the project can see (to mask them): exposed secrets of the project over the
// global ones, any mode, with a value on this node. projectID "" = the global ones only.
func (s *Service) valuesFor(ctx context.Context, projectID string) []secret {
	rows, cts, err := s.d.DB.VaultSecretsFor(ctx, projectID, s.d.NodeID)
	if err != nil {
		return nil
	}
	by := map[string]secret{} // rows are ordered global first, so a project secret overwrites
	for _, r := range rows {
		if !r.Expose || nameOK(r.Name) != nil {
			continue
		}
		plain, err := s.d.Open(cts[r.ID])
		if err != nil || len(plain) == 0 {
			continue
		}
		by[r.Name] = secret{r.Name, string(plain)}
	}
	out := make([]secret, 0, len(by))
	for _, v := range by {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Masker masks every value a cat of the project could see ("" = the global ones). nil = nothing to mask.
func (s *Service) Masker(ctx context.Context, projectID string) *Masker {
	return newMasker(s.valuesFor(ctx, projectID))
}

// CatMasker is Masker for the cat's vault project: every value it could fetch or was given.
func (s *Service) CatMasker(ctx context.Context, a store.Agent) *Masker {
	return s.Masker(ctx, Project(a))
}

// Project is the project whose vault a cat uses: its own, or a Purrvisor's primary project ("" = none: the cat can
// fetch the global secrets only).
func Project(a store.Agent) string {
	if a.ProjectID != "" {
		return a.ProjectID
	}
	if a.Kind == "purrvisor" && len(a.ProjectIDs) > 0 {
		return a.ProjectIDs[0]
	}
	return ""
}

// isKitten: an agent-kind cat (a Purrvisor's worker), which a secret with kittens=false denies.
func isKitten(a store.Agent) bool { return a.Kind != "purrvisor" }

// Usage tells a cat how to use its secrets (list_secrets result).
const Usage = "Never values here. on_demand/ask: `meowstro secret run NAME [NAME..] --reason \"why\" -- cmd args` runs cmd with them in its env only " +
	"(exit code passed through; 125 = denied), or `$(meowstro secret get NAME)` inline. ask waits up to 5 min for the user: run it with task_start, " +
	"or give your shell tool a timeout of 6+ min (the default 2 min kills it first). auto: already in your env as $NAME. " +
	"Output containing a value is masked as ‹secret:NAME›."

// Info is what a cat may know about a vault secret it can use: never the value.
type Info struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"` // auto (already in your env as $NAME) | on_demand | ask
	Scope       string `json:"scope"`
	Description string `json:"description,omitempty"`
}

// CatSecrets lists the secrets the cat can use (project over global), with the mode as it applies to this cat:
// an auto secret it was not given at spawn (a Purrvisor's) is on_demand for it. Secrets it would be denied
// (not exposed, kittens=false for a kitten) are left out.
func (s *Service) CatSecrets(ctx context.Context, a store.Agent) []Info {
	out := []Info{}
	rows, err := s.d.DB.ListVaultSecretsFor(ctx, Project(a), s.d.NodeID) // "" = global only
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
		if mode == Auto && a.ProjectID == "" {
			mode = OnDemand
		}
		out = append(out, Info{r.Name, mode, sc, r.Description})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// AccessLog returns the newest access-log entries of a secret (404 for an unknown id).
func (s *Service) AccessLog(ctx context.Context, id string, limit int) ([]store.VaultAccess, error) {
	if _, err := s.d.DB.GetVaultSecret(ctx, id, s.d.NodeID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	return s.d.DB.ListVaultAccess(ctx, id, limit)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
