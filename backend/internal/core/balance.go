package core

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Account-balancing suggestions. Everything in this file is a pure function over a snapshot: no clock reads, no
// database, no model call.

// BalanceConfig are the node-local thresholds (settings/balance).
type BalanceConfig struct {
	ExhaustedPct   float64 `json:"exhausted_pct"`    // any window at or above this = exhausted (default 95)
	NearPct        float64 `json:"near_pct"`         // any window at or above this = near exhausted (default 90)
	HorizonHours   float64 `json:"horizon_hours"`    // a short window resetting within this counts as use-it-or-lose-it (default 6)
	MinHeadroomPct float64 `json:"min_headroom_pct"` // ... when it has more headroom than this (default 50)
	// SpawnMinFreePct is the free share of the shortest window an account needs to be picked automatically for a new
	// cat (default 25); below it an account is only a fallback.
	SpawnMinFreePct float64 `json:"spawn_min_free_pct"`
	// AutoSwitch moves a cat whose turn failed on an account usage limit to another account and runs the turn again
	// (default on; see autoswitch.go).
	AutoSwitch bool `json:"auto_switch"`
}

func DefaultBalanceConfig() BalanceConfig {
	return BalanceConfig{ExhaustedPct: 95, NearPct: 90, HorizonHours: 6, MinHeadroomPct: 50, SpawnMinFreePct: 25, AutoSwitch: true}
}

// Validate checks the thresholds.
func (c BalanceConfig) Validate() error {
	switch {
	case c.NearPct < 1 || c.NearPct > c.ExhaustedPct || c.ExhaustedPct > 100:
		return badf("need 1 <= near_pct <= exhausted_pct <= 100")
	case c.HorizonHours <= 0 || c.HorizonHours > 168:
		return badf("horizon_hours must be between 0 and 168")
	case c.MinHeadroomPct < 0 || c.MinHeadroomPct >= 100:
		return badf("min_headroom_pct must be between 0 and 100")
	case c.SpawnMinFreePct < 0 || c.SpawnMinFreePct >= 100:
		return badf("spawn_min_free_pct must be between 0 and 100")
	}
	return nil
}

// BalAccount is an account as the ranking sees it.
type BalAccount struct {
	ID, Label, Provider string
	Ready               bool     // logged in on this node and an agent harness
	Models              []string // ids the provider offers (for equivalence)
}

// BalCat is a cat as the ranking sees it.
type BalCat struct {
	ID, Name, AccountID string
	Status              string // "idle" and "done" (a finished cat that can take a message) are suggested; never working or waiting
	Replica             bool
	Model               string // effective model setting ("" = provider default)
}

// Suggestion is one proposed move of an idle cat (the JSON of GET /usage/suggestions).
type Suggestion struct {
	AgentID       string  `json:"agent_id"`
	AgentName     string  `json:"agent_name"`
	FromAccountID string  `json:"from_account_id"`
	ToAccountID   string  `json:"to_account_id"`
	ToProvider    string  `json:"to_provider"`
	ToModel       string  `json:"to_model,omitempty"`
	Reason        string  `json:"reason"`
	FromPercent   float64 `json:"from_percent"`
	ToPercent     float64 `json:"to_percent"`
	ResetsAt      int64   `json:"resets_at,omitempty"`
}

// Skipped is an account left out of the ranking and why.
type Skipped struct {
	AccountID string `json:"account_id"`
	Label     string `json:"label"`
	Reason    string `json:"reason"`
}

// windowLen is the length of a named usage window in hours.
func windowLen(name string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "day", "daily":
		return 24, true
	case "week", "weekly":
		return 7 * 24, true
	case "month", "monthly":
		return 30 * 24, true
	}
	n := strings.ToLower(strings.TrimSpace(name))
	if len(n) < 2 {
		return 0, false
	}
	v, err := strconv.ParseFloat(n[:len(n)-1], 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	switch n[len(n)-1] {
	case 'h':
		return v, true
	case 'd':
		return v * 24, true
	}
	return 0, false
}

// balState is the digested usage of one account.
type balState struct {
	acc       BalAccount
	known     bool
	wins      []store.UsageWindow // shortest first
	lens      []float64           // parallel to wins; hours (ordinal when the names were not understood)
	maxPct    float64
	exhausted bool
	near      bool
	// expires is when the account's unused credits expire (unix ms); expWin is the window that says so. fresh means
	// no such reset is known, so expires is one full length of the longest window from now.
	expires int64
	expWin  string
	fresh   bool
}

// digest reads an account's meters at now. A window whose reset has passed counts as unused.
func digest(now int64, acc BalAccount, u store.Usage, cfg BalanceConfig) (balState, string) {
	st := balState{acc: acc}
	if u.Error != "" {
		return st, "meter unavailable: " + u.Error
	}
	var ws []store.UsageWindow
	for _, w := range u.Windows {
		if w.Quota > 0 {
			if w.ResetsAt != 0 && w.ResetsAt <= now {
				w.Used, w.Percent, w.ResetsAt = 0, 0, 0
			}
			ws = append(ws, w)
		}
	}
	if len(ws) == 0 {
		return st, "no usage data"
	}
	all := true
	lens := make([]float64, len(ws))
	for i, w := range ws {
		l, ok := windowLen(w.Window)
		lens[i], all = l, all && ok
	}
	idx := make([]int, len(ws))
	for i := range idx {
		idx[i] = i
	}
	if all {
		sort.SliceStable(idx, func(a, b int) bool { return lens[idx[a]] < lens[idx[b]] })
	} else { // fallback: the order of resets_at (earliest = shortest); unknown resets last
		less := func(x int) int64 {
			if ws[x].ResetsAt == 0 {
				return 1 << 62
			}
			return ws[x].ResetsAt
		}
		sort.SliceStable(idx, func(a, b int) bool { return less(idx[a]) < less(idx[b]) })
	}
	for rank, i := range idx {
		st.wins = append(st.wins, ws[i])
		if all {
			st.lens = append(st.lens, lens[i])
		} else {
			st.lens = append(st.lens, float64(rank+1)) // ordinal only; cross-account length comparison is not meaningful
		}
		if ws[i].Percent > st.maxPct {
			st.maxPct = ws[i].Percent
		}
	}
	st.known = true
	st.exhausted = st.maxPct >= cfg.ExhaustedPct
	st.near = st.maxPct >= cfg.NearPct
	st.setExpiry(now)
	if !all {
		st.lens = nil // length unknown: rule 2 is not applied for this account
	}
	return st, ""
}

// setExpiry takes the reset of the longest window with a known one. The shortest window only counts when it is the
// only one: a 5h reset says nothing about when a week's credits expire.
func (s *balState) setExpiry(now int64) {
	long := s.wins
	if len(long) > 1 {
		long = long[1:]
	}
	for i := len(long) - 1; i >= 0; i-- {
		if long[i].ResetsAt > now {
			s.expires, s.expWin = long[i].ResetsAt, long[i].Window
			return
		}
	}
	s.expWin, s.fresh = long[len(long)-1].Window, true
	hours, ok := windowLen(s.expWin)
	if !ok {
		hours = 7 * 24
	}
	s.expires = now + int64(hours*3600000)
}

func (s balState) short() store.UsageWindow { return s.wins[0] }

// headroom is the smallest free percentage over the longer windows (100 when there are none).
func (s balState) headroom() float64 {
	h := 100.0
	for _, w := range s.wins[1:] {
		if f := 100 - w.Percent; f < h {
			h = f
		}
	}
	return h
}

// better orders two available accounts for the same cat: the one whose unused credits expire first (the reset of its
// longest window, see setExpiry; the 5h rate window does not count), then least spent on the shortest window, then
// most headroom on the longer ones; a same-provider account wins a tie, then the lower id.
func better(a, b balState, home string) bool {
	if a.expires != b.expires {
		return a.expires < b.expires
	}
	if a.short().Percent != b.short().Percent {
		return a.short().Percent < b.short().Percent
	}
	if a.headroom() != b.headroom() {
		return a.headroom() > b.headroom()
	}
	if (a.acc.Provider == home) != (b.acc.Provider == home) {
		return a.acc.Provider == home
	}
	return a.acc.ID < b.acc.ID
}

func pct(p float64) string { return strconv.FormatFloat(float64(int(p+0.5)), 'f', 0, 64) + "%" }

func inHours(ms, now int64) string {
	d := float64(ms-now) / 3600000
	if d < 1 {
		return fmt.Sprintf("%dm", int(d*60+0.5))
	}
	return fmt.Sprintf("%.0fh", d+0.0)
}

// expiry says when the account's unused credits expire ("week credits expire in 3d").
func (s balState) expiry(now int64) string {
	if s.fresh {
		return s.expWin + " credits not started yet"
	}
	in := inHours(s.expires, now)
	if d := float64(s.expires-now) / 86400000; d >= 2 {
		in = fmt.Sprintf("%.0fd", d)
	}
	return s.expWin + " credits expire in " + in
}

// Suggest ranks the accounts and proposes moves for idle cats. now is unix ms. The result is sorted by agent name.
func Suggest(now int64, cfg BalanceConfig, accounts []BalAccount, usage []store.Usage, cats []BalCat) ([]Suggestion, []Skipped) {
	byUsage := map[string]store.Usage{}
	for _, u := range usage {
		byUsage[u.AccountID] = u
	}
	states := map[string]balState{}
	var skipped []Skipped
	for _, a := range accounts {
		if !a.Ready {
			skipped = append(skipped, Skipped{a.ID, a.Label, "not ready on this node"})
			continue
		}
		st, why := digest(now, a, byUsage[a.ID], cfg)
		if why != "" {
			skipped = append(skipped, Skipped{a.ID, a.Label, why})
			continue
		}
		states[a.ID] = st
	}
	sort.Slice(skipped, func(i, j int) bool { return skipped[i].Label < skipped[j].Label })
	horizon := int64(cfg.HorizonHours * 3600000)
	var out []Suggestion
	for _, cat := range cats {
		if (cat.Status != "idle" && cat.Status != "done") || cat.Replica {
			continue
		}
		from, ok := states[cat.AccountID]
		if !ok {
			continue
		}
		var best *balState
		var bestModel, bestRule string
		for _, id := range sortedKeys(states) {
			to := states[id]
			if id == from.acc.ID || to.exhausted {
				continue
			}
			model, ok := EquivalentModel(from.acc.Provider, cat.Model, to.acc.Provider, to.acc.Models)
			if !ok {
				continue
			}
			rule := ""
			switch {
			case from.near && !to.near:
				rule = "spent"
			case from.lens != nil && to.lens != nil && to.lens[0] < from.lens[0] &&
				to.short().ResetsAt > now && to.short().ResetsAt-now <= horizon &&
				100-to.short().Percent > cfg.MinHeadroomPct:
				rule = "expiring"
			}
			if rule == "" {
				continue
			}
			if best == nil || better(to, *best, from.acc.Provider) {
				t := to
				best, bestModel, bestRule = &t, model, rule
			}
		}
		if best == nil {
			continue
		}
		s := Suggestion{AgentID: cat.ID, AgentName: cat.Name, FromAccountID: from.acc.ID, ToAccountID: best.acc.ID,
			ToProvider: best.acc.Provider, ToModel: bestModel, ToPercent: best.short().Percent, ResetsAt: best.short().ResetsAt}
		sw := best.short()
		if bestRule == "spent" {
			s.FromPercent = from.maxPct
			s.Reason = fmt.Sprintf("%s at %s used; %s has %s used on %s", worst(from).Window, pct(from.maxPct), best.acc.Label, pct(sw.Percent), sw.Window)
			if !best.fresh {
				s.Reason += ", " + best.expiry(now)
			}
		} else {
			s.FromPercent = from.short().Percent
			s.Reason = fmt.Sprintf("%s has %s used on %s, resetting in %s; %s only has the longer %s window (%s used)",
				best.acc.Label, pct(sw.Percent), sw.Window, inHours(sw.ResetsAt, now), from.acc.Label, from.short().Window, pct(from.short().Percent))
		}
		if best.acc.Provider != from.acc.Provider {
			s.Reason += " (" + from.acc.Provider + " → " + best.acc.Provider + ")"
		}
		if cat.Model != "" && bestModel != cat.Model {
			s.Reason += fmt.Sprintf(". Model %s → %s", cat.Model, bestModel)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AgentName != out[j].AgentName {
			return out[i].AgentName < out[j].AgentName
		}
		return out[i].AgentID < out[j].AgentID
	})
	return out, skipped
}

func worst(s balState) store.UsageWindow {
	w := s.wins[0]
	for _, x := range s.wins {
		if x.Percent > w.Percent {
			w = x
		}
	}
	return w
}

func sortedKeys(m map[string]balState) []string {
	k := make([]string, 0, len(m))
	for id := range m {
		k = append(k, id)
	}
	sort.Strings(k)
	return k
}

// SpawnChoice is the account picked for a new cat.
type SpawnChoice struct {
	AccountID string `json:"account_id"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"` // wantModel as the chosen provider serves it ("" = provider default)
	Reason    string `json:"reason"`
	// Candidates is how many ready accounts could serve the model; with 1 there was nothing to choose.
	Candidates int `json:"-"`
}

// PickSpawnAccount chooses the account for a new cat that was given none. Candidates are ready accounts that can
// serve wantModel (wantProvider is the provider wantModel is named for; "" when unknown). Order: accounts with enough
// room (the shortest window has at least SpawnMinFreePct free, no window near exhausted) ordered by `better`
// (credits that expire first are used first); else measured accounts that are not exhausted, most headroom first; else
// accounts without usable meters; else the least spent exhausted one. ok is false only when nothing is a candidate.
func PickSpawnAccount(now int64, cfg BalanceConfig, accounts []BalAccount, usage []store.Usage, wantProvider, wantModel string) (SpawnChoice, bool) {
	byUsage := map[string]store.Usage{}
	for _, u := range usage {
		byUsage[u.AccountID] = u
	}
	type cand struct {
		st    balState
		model string
		why   string // why it is unmeasured
	}
	var roomy, measured, blind, spent []cand
	for _, a := range accounts {
		if !a.Ready {
			continue
		}
		model := ""
		if wantModel != "" {
			ok := false
			if wantProvider == "" {
				for _, m := range a.Models {
					if m == wantModel {
						model, ok = m, true
					}
				}
			} else {
				model, ok = EquivalentModel(wantProvider, wantModel, a.Provider, a.Models)
			}
			if !ok {
				continue
			}
		}
		st, why := digest(now, a, byUsage[a.ID], cfg)
		c := cand{st, model, why}
		switch {
		case !st.known:
			blind = append(blind, c)
		case st.exhausted:
			spent = append(spent, c)
		case !st.near && 100-st.short().Percent >= cfg.SpawnMinFreePct:
			roomy = append(roomy, c)
		default:
			measured = append(measured, c)
		}
	}
	out := func(c cand, reason string) (SpawnChoice, bool) {
		return SpawnChoice{AccountID: c.st.acc.ID, Provider: c.st.acc.Provider, Model: c.model, Reason: reason, Candidates: len(roomy) + len(measured) + len(blind) + len(spent)}, true
	}
	total := len(roomy) + len(measured) + len(blind) + len(spent)
	if total == 0 {
		return SpawnChoice{}, false
	}
	if len(roomy) > 0 {
		sort.SliceStable(roomy, func(i, j int) bool { return better(roomy[i].st, roomy[j].st, wantProvider) })
		st := roomy[0].st
		sw := st.short()
		why := fmt.Sprintf("%s: %s, %s free on %s", st.acc.Label, st.expiry(now), pct(100-sw.Percent), sw.Window)
		if len(roomy) > 1 {
			why += fmt.Sprintf(" (soonest of %d accounts with room)", len(roomy))
		}
		return out(roomy[0], why)
	}
	if len(measured) > 0 {
		sort.SliceStable(measured, func(i, j int) bool {
			a, b := measured[i].st, measured[j].st
			if a.maxPct != b.maxPct {
				return a.maxPct < b.maxPct
			}
			return better(a, b, wantProvider)
		})
		st := measured[0].st
		return out(measured[0], fmt.Sprintf("no account has %s free; %s has the most room (%s used on %s)",
			pct(cfg.SpawnMinFreePct), st.acc.Label, pct(st.maxPct), worst(st).Window))
	}
	if len(blind) > 0 {
		sort.SliceStable(blind, func(i, j int) bool { return blind[i].st.acc.ID < blind[j].st.acc.ID })
		return out(blind[0], fmt.Sprintf("%s: %s, so the first ready account was used", blind[0].st.acc.Label, blind[0].why))
	}
	sort.SliceStable(spent, func(i, j int) bool {
		if spent[i].st.maxPct != spent[j].st.maxPct {
			return spent[i].st.maxPct < spent[j].st.maxPct
		}
		return spent[i].st.acc.ID < spent[j].st.acc.ID
	})
	st := spent[0].st
	return out(spent[0], fmt.Sprintf("every account is exhausted; %s is the least spent (%s used on %s)", st.acc.Label, pct(st.maxPct), worst(st).Window))
}

// PickSwitchAccount chooses the account a cat moves to when its account (from) hit a usage limit. It is
// PickSpawnAccount's ranking, not a second one, over the ready accounts other than from and those in limited (still
// at their limit): first the accounts of from's provider, then the other providers' accounts that serve the cat's
// model (EquivalentModel, as a suggested move; a cat on the provider default model stays on its provider). A choice
// that is exhausted is no choice: ok is false when no candidate has headroom, so the cat waits instead of moving
// onto a spent account.
func PickSwitchAccount(now int64, cfg BalanceConfig, accounts []BalAccount, usage []store.Usage, from BalAccount, model string, limited map[string]bool) (SpawnChoice, bool) {
	byUsage := map[string]store.Usage{}
	for _, u := range usage {
		byUsage[u.AccountID] = u
	}
	for _, same := range []bool{true, false} {
		var cands []BalAccount
		for _, a := range accounts {
			if a.ID == from.ID || limited[a.ID] || (a.Provider == from.Provider) != same {
				continue
			}
			if _, ok := EquivalentModel(from.Provider, model, a.Provider, a.Models); !ok {
				continue
			}
			cands = append(cands, a)
		}
		c, ok := PickSpawnAccount(now, cfg, cands, usage, from.Provider, model)
		if !ok {
			continue
		}
		for _, a := range cands {
			if a.ID == c.AccountID {
				if st, _ := digest(now, a, byUsage[a.ID], cfg); st.known && st.exhausted {
					ok = false // PickSpawnAccount falls back to the least spent one; here that means: no room
				}
			}
		}
		if ok {
			return c, true
		}
	}
	return SpawnChoice{}, false
}
