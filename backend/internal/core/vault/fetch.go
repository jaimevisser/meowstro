package vault

import (
	"context"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/coreerr"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// FetchRequest is one on-demand request of a cat (docs/api.md "On-demand secrets").
type FetchRequest struct {
	Names   []string `json:"names"`
	Reason  string   `json:"reason"`
	Command string   `json:"command"` // what `secret run` will start, shown in an ask (redacted, capped)
	Probe   bool     `json:"probe"`   // only say which of the names will ask the user (no values, nothing logged)
}

// AskNames returns the names (of those given) that resolve, for this cat, to a secret in mode ask, so the
// helper can say it is waiting before it blocks. It tells nothing list_secrets does not: unknown or refused names
// are simply left out. No value, no log entry.
func (s *Service) AskNames(ctx context.Context, agentID string, names []string) ([]string, error) {
	a, err := s.d.DB.GetAgent(ctx, agentID)
	if err != nil || a.EndedAt != 0 || a.NodeID != s.d.NodeID {
		return nil, fmt.Errorf("%w: this cat cannot fetch secrets here", coreerr.ErrForbidden)
	}
	if len(names) == 0 || len(names) > maxFetchNames {
		return nil, badf("give 1 to %d secret names", maxFetchNames)
	}
	out := []string{}
	for _, n := range names {
		if v, why := s.resolve(ctx, a, Project(a), strings.TrimSpace(n)); why == "" && v.Mode == Ask {
			out = append(out, v.Name)
		}
	}
	return out, nil
}

// Fetched is a granted value; it only ever goes into the 200 body of POST /cat/secrets.
type Fetched struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Denied is a refused fetch: which name and why (a code, never a value).
type Denied struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

func (e Denied) Error() string { return "secret " + e.Name + " denied: " + e.Why }

const maxFetchNames = 32

// Fetch checks and returns the named secrets for the cat, all or nothing: names are handled in order and the
// first denial stops (no later ask is posted). Every name is checked against the database at call time (deleted,
// mode, expose, kittens), so a revoked secret is refused at once. Every decision is written to the access log.
func (s *Service) Fetch(ctx context.Context, agentID string, in FetchRequest) ([]Fetched, error) {
	a, err := s.d.DB.GetAgent(ctx, agentID)
	if err != nil || a.EndedAt != 0 || a.NodeID != s.d.NodeID {
		return nil, fmt.Errorf("%w: this cat cannot fetch secrets here", coreerr.ErrForbidden)
	}
	if len(in.Names) == 0 || len(in.Names) > maxFetchNames {
		return nil, badf("give 1 to %d secret names", maxFetchNames)
	}
	proj := Project(a)
	rd := s.Masker(ctx, proj)
	reason := truncate(strings.TrimSpace(rd.String(in.Reason)), 300)
	command := truncate(strings.TrimSpace(rd.String(in.Command)), 300)
	out := make([]Fetched, 0, len(in.Names))
	for _, name := range in.Names {
		name = strings.TrimSpace(name)
		if nameOK(name) != nil {
			return nil, badf("%q is not a secret name", truncate(name, 70))
		}
		v, sec, why, asked := s.fetchOne(ctx, a, proj, name, reason, command)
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
			if others, err := s.d.DB.VaultSecretsNamed(ctx, name, s.d.NodeID); err == nil && len(others) > 0 {
				logged, entry.Why = others, "scope"
			}
		}
		s.logAccess(ctx, entry, logged)
		if why != "" {
			if entry.Why == "scope" {
				why = "unknown" // never tell the cat that another project has it
			}
			return nil, Denied{Name: name, Why: why}
		}
		out = append(out, Fetched{Name: name, Value: v})
	}
	return out, nil
}

func (s *Service) logAccess(ctx context.Context, e store.VaultAccess, secrets []store.VaultSecret) {
	ctx = context.WithoutCancel(ctx) // an abandoned ask is logged after the helper's request context was cancelled
	if len(secrets) == 0 {
		if _, err := s.d.DB.AddVaultAccess(ctx, e); err != nil {
			slog.Warn("vault access log", "err", err)
		}
		return
	}
	for _, v := range secrets {
		id := v.ID
		e.SecretID = &id
		if _, err := s.d.DB.AddVaultAccess(ctx, e); err != nil {
			slog.Warn("vault access log", "err", err)
		}
		pid := ""
		if v.ProjectID != nil {
			pid = *v.ProjectID
		}
		s.d.Bus.Publish("secrets.accessed", "", pid, events.SecretsAccessed{ID: v.ID, ProjectID: v.ProjectID, Outcome: e.Outcome})
	}
}

// fetchOne decides one name: the value, the secret it resolved to (zero when none), a denial code ("" = granted)
// and whether the user was asked.
func (s *Service) fetchOne(ctx context.Context, a store.Agent, proj, name, reason, command string) (string, store.VaultSecret, string, bool) {
	v, why := s.resolve(ctx, a, proj, name)
	if why != "" {
		return "", v, why, false
	}
	if v.Mode != Ask {
		val, why := s.value(ctx, v)
		return val, v, why, false
	}
	if ok, why := s.ask(ctx, a, v, reason, command); !ok {
		return "", v, why, true
	}
	// the user allowed it: check again, the secret may have been deleted or changed while the ask was open
	v2, why := s.resolve(ctx, a, proj, name)
	if why != "" || v2.ID != v.ID {
		if why == "" {
			why = "changed"
		}
		return "", v, why, true
	}
	val, why := s.value(ctx, v2)
	return val, v2, why, true
}

// resolve finds the name in the cat's scope (a project secret over a global one) and applies the static checks.
// The returned secret is set whenever the name resolved, also on a denial.
func (s *Service) resolve(ctx context.Context, a store.Agent, proj, name string) (store.VaultSecret, string) {
	rows, err := s.d.DB.ListVaultSecretsFor(ctx, proj, s.d.NodeID)
	if err != nil {
		return store.VaultSecret{}, "unavailable"
	}
	var v store.VaultSecret
	for _, r := range rows { // global first, the project's own overwrites
		if r.Name == name {
			v = r
		}
	}
	switch {
	case v.ID == "":
		return v, "unknown"
	case !v.Expose:
		return v, "not_exposed"
	case !v.Kittens && isKitten(a):
		return v, "kittens"
	case !v.HasValue:
		return v, "no_value"
	}
	return v, ""
}

func (s *Service) value(ctx context.Context, v store.VaultSecret) (string, string) {
	ct, err := s.d.DB.VaultValue(ctx, v.ID, s.d.NodeID)
	if err != nil {
		return "", "no_value"
	}
	plain, err := s.d.Open(ct)
	if err != nil || len(plain) == 0 {
		return "", "no_value"
	}
	return string(plain), ""
}

func isAllow(ans string) bool {
	return strings.EqualFold(ans, "allow") || strings.EqualFold(ans, "approve") || strings.EqualFold(ans, "yes")
}

// SetAskTimeout shortens the ask timeout (tests).
func (s *Service) SetAskTimeout(d time.Duration) {
	s.mu.Lock()
	s.askTimeout = d
	s.mu.Unlock()
}

// AskTimeout is how long an `ask` secret waits for the user before it is denied.
const AskTimeout = 5 * time.Minute

// ask posts an approval Hairball to the user (never to a Purrvisor: a supervisor does not approve secrets for
// its own kittens) and waits for Allow / Deny until the timeout, which denies. One approval is one fetch.
func (s *Service) ask(ctx context.Context, a store.Agent, v store.VaultSecret, reason, command string) (bool, string) {
	scope := "global"
	if v.ProjectID != nil {
		scope = "project"
	}
	body := fmt.Sprintf("**%s** wants the %s secret `%s` (one fetch).", a.Name, scope, v.Name)
	if reason != "" {
		body += "\n\nReason: " + reason
	} else {
		body += "\n\nNo reason given."
	}
	if command != "" {
		body += "\n\nFor: `" + strings.ReplaceAll(command, "`", "'") + "`"
	}
	s.mu.Lock()
	timeout := s.askTimeout
	s.mu.Unlock()
	if timeout <= 0 {
		timeout = AskTimeout
	}
	body += fmt.Sprintf("\n\nNo answer within %s denies it.", timeout.Round(time.Second))
	id, ch, err := s.d.Approvals.Ask(ctx, a.ID, "Allow "+a.Name+" to read secret "+v.Name+"?", body)
	if err != nil {
		return false, "unavailable"
	}
	t := s.clk.NewTimer(timeout)
	defer t.Stop()
	select {
	case ans := <-ch:
		if isAllow(ans) {
			return true, ""
		}
		return false, "refused"
	case <-t.C():
	case <-ctx.Done(): // the helper went away (killed, Ctrl-C, a tool timeout): nobody waits for the answer any more
	}
	if !s.d.Approvals.Stop(id) { // answered at the same moment: take the answer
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
	if err := s.d.DB.ResolveFeed(bg, id, "dismissed", "timed out"); err == nil {
		if f2, err := s.d.DB.GetFeedItem(bg, id); err == nil {
			s.d.Bus.Publish("feed.updated", a.ID, a.ProjectID, f2)
		}
	}
	if ctx.Err() != nil {
		return false, "abandoned"
	}
	return false, "timeout"
}
