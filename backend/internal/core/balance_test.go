package core

import (
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const hr = int64(3600000)

func win(name string, pct float64, resets int64) store.UsageWindow {
	return store.UsageWindow{Window: name, Used: pct, Quota: 100, Percent: pct, ResetsAt: resets}
}

func use(id string, ws ...store.UsageWindow) store.Usage {
	return store.Usage{AccountID: id, Label: id, Windows: ws}
}

func acct(id, provider string, models ...string) BalAccount {
	return BalAccount{ID: id, Label: id, Provider: provider, Ready: true, Models: models}
}

func TestEquivalentModel(t *testing.T) {
	t.Parallel()
	cp := []string{"claude-haiku-4.5", "claude-sonnet-4.5", "claude-sonnet-4", "gpt-5"}
	tests := []struct {
		name, from, model, to string
		targets               []string
		want                  string
		ok                    bool
	}{
		{"same provider keeps anything", "claude", "claude-x-9", "claude", nil, "claude-x-9", true},
		{"empty model same provider", "claude", "", "claude", nil, "", true},
		{"empty model cross provider", "claude", "", "copilot", cp, "", false},
		{"alias → latest offered", "claude", "sonnet", "copilot", cp, "claude-sonnet-4.5", true},
		{"alias haiku", "claude", "haiku", "copilot", cp, "claude-haiku-4.5", true},
		{"full id exact version", "claude", "claude-sonnet-4-5-20250929", "copilot", cp, "claude-sonnet-4.5", true},
		{"full id major only", "claude", "claude-sonnet-4", "copilot", cp, "claude-sonnet-4", true},
		{"1m variant", "claude", "haiku[1m]", "copilot", cp, "claude-haiku-4.5", true},
		{"version not offered", "claude", "claude-haiku-3-5", "copilot", cp, "", false},
		{"family not offered", "claude", "opus", "copilot", cp, "", false},
		{"identical id", "copilot", "gpt-5", "agy", []string{"gpt-5"}, "gpt-5", true},
		{"copilot → claude full id", "copilot", "claude-haiku-4.5", "claude", []string{"opus", "sonnet", "haiku"}, "claude-haiku-4-5", true},
		{"copilot gpt → claude not mapped", "copilot", "gpt-5", "claude", []string{"opus", "sonnet", "haiku"}, "", false},
		{"claude → agy not mapped", "claude", "sonnet", "agy", []string{"gemini-3.6-flash-high"}, "", false},
		{"unparseable", "claude", "my-model", "copilot", cp, "", false},
	}
	for _, tc := range tests {
		got, ok := EquivalentModel(tc.from, tc.model, tc.to, tc.targets)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: got %q,%v want %q,%v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestWindowLen(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]float64{"5h": 5, "7d": 168, "week": 168, "month": 720, "daily": 24, "1.5h": 1.5} {
		if got, ok := windowLen(in); !ok || got != want {
			t.Errorf("%s: %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "x", "h", "weird", "-5h"} {
		if _, ok := windowLen(in); ok {
			t.Errorf("%q should be unknown", in)
		}
	}
}

func TestSuggest(t *testing.T) {
	t.Parallel()
	now := int64(1_000_000_000_000)
	cfg := DefaultBalanceConfig()
	idle := func(id, acc, model string) BalCat {
		return BalCat{ID: id, Name: id, AccountID: acc, Status: "idle", Model: model}
	}
	cp := []string{"claude-haiku-4.5"}
	cl := []string{"opus", "sonnet", "haiku"}
	type want struct{ agent, to, model string }
	tests := []struct {
		name     string
		accounts []BalAccount
		usage    []store.Usage
		cats     []BalCat
		want     []want
		skipped  int
		reason   string
	}{
		{"5h nearly full, weekly fresh → account with room",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 93, now+hr), win("week", 10, now+100*hr)), use("b", win("5h", 20, now+3*hr), win("week", 40, now+90*hr))},
			[]BalCat{idle("c1", "a", "")}, []want{{"c1", "b", ""}}, 0, "5h at 93%"},
		{"unified exhausted (single window)",
			[]BalAccount{acct("a", "copilot"), acct("b", "copilot")},
			[]store.Usage{use("a", win("month", 97, now+hr)), use("b", win("month", 30, now+hr))},
			[]BalCat{idle("c1", "a", "")}, []want{{"c1", "b", ""}}, 0, ""},
		{"target also exhausted → nothing",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 99, now+hr)), use("b", win("5h", 40, now+hr), win("week", 96, now+hr))},
			[]BalCat{idle("c1", "a", "")}, nil, 0, ""},
		{"unknown meter is skipped, not empty",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...), acct("c", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 99, now+hr)), {AccountID: "b", Label: "b", Error: "signed out"}, use("c")},
			[]BalCat{idle("c1", "a", "")}, nil, 2, ""},
		{"cross provider needs the same model",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "copilot", cp...)},
			[]store.Usage{use("a", win("5h", 99, now+hr)), use("b", win("month", 10, now+300*hr))},
			[]BalCat{idle("haiku", "a", "haiku"), idle("opus", "a", "opus"), idle("plain", "a", "")},
			[]want{{"haiku", "b", "claude-haiku-4.5"}}, 0, "Model haiku → claude-haiku-4.5"},
		{"same provider wins a tie",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "copilot", cp...), acct("c", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 99, now+hr)), use("b", win("5h", 10, now+2*hr)), use("c", win("5h", 10, now+2*hr))},
			[]BalCat{idle("c1", "a", "haiku")}, []want{{"c1", "c", "haiku"}}, 0, ""},
		{"expiring short window beats a long-window-only account",
			[]BalAccount{acct("a", "agy", "m"), acct("b", "agy", "m")},
			[]store.Usage{use("a", win("week", 20, now+50*hr)), use("b", win("5h", 10, now+2*hr), win("week", 60, now+50*hr))},
			[]BalCat{idle("c1", "a", "m")}, []want{{"c1", "b", "m"}}, 0, "resetting in 2h"},
		{"short window resets beyond the horizon → no move",
			[]BalAccount{acct("a", "agy", "m"), acct("b", "agy", "m")},
			[]store.Usage{use("a", win("week", 20, now+50*hr)), use("b", win("5h", 10, now+8*hr))},
			[]BalCat{idle("c1", "a", "m")}, nil, 0, ""},
		{"short window without headroom → no move",
			[]BalAccount{acct("a", "agy", "m"), acct("b", "agy", "m")},
			[]store.Usage{use("a", win("week", 20, now+50*hr)), use("b", win("5h", 60, now+2*hr))},
			[]BalCat{idle("c1", "a", "m")}, nil, 0, ""},
		{"nothing better: both healthy and equal",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 30, now+hr), win("week", 30, now+hr)), use("b", win("5h", 30, now+hr), win("week", 30, now+hr))},
			[]BalCat{idle("c1", "a", "")}, nil, 0, ""},
		{"only idle cats, never replicas",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 99, now+hr)), use("b", win("5h", 10, now+hr))},
			[]BalCat{{ID: "w", Name: "w", AccountID: "a", Status: "working"}, {ID: "q", Name: "q", AccountID: "a", Status: "waiting"},
				{ID: "r", Name: "r", AccountID: "a", Status: "idle", Replica: true}, idle("ok", "a", "")}, []want{{"ok", "b", ""}}, 0, ""},
		{"unnamed windows fall back to resets_at order",
			[]BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("x", 96, now+hr), win("y", 10, now+90*hr)), use("b", win("p", 10, now+2*hr), win("q", 10, now+80*hr))},
			[]BalCat{idle("c1", "a", "")}, []want{{"c1", "b", ""}}, 0, ""},
		{"account not ready is skipped",
			[]BalAccount{acct("a", "claude", cl...), {ID: "b", Label: "b", Provider: "claude", Models: cl}},
			[]store.Usage{use("a", win("5h", 99, now+hr)), use("b", win("5h", 1, now+hr))},
			[]BalCat{idle("c1", "a", "")}, nil, 1, ""},
	}
	for _, tc := range tests {
		got, sk := Suggest(now, cfg, tc.accounts, tc.usage, tc.cats)
		if len(sk) != tc.skipped {
			t.Errorf("%s: skipped %v", tc.name, sk)
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %+v want %v", tc.name, got, tc.want)
			continue
		}
		for i, w := range tc.want {
			g := got[i]
			if g.AgentID != w.agent || g.ToAccountID != w.to || g.ToModel != w.model || g.FromAccountID == g.ToAccountID {
				t.Errorf("%s: got %+v want %+v", tc.name, g, w)
			}
			if tc.reason != "" && !strings.Contains(g.Reason, tc.reason) {
				t.Errorf("%s: reason %q lacks %q", tc.name, g.Reason, tc.reason)
			}
		}
	}
}

func TestSuggestUsesRankOrder(t *testing.T) {
	t.Parallel()
	now := int64(1_000_000_000_000)
	acs := []BalAccount{acct("a", "claude"), acct("late", "claude"), acct("soon", "claude")}
	us := []store.Usage{use("a", win("5h", 99, now+hr)), use("late", win("5h", 5, now+4*hr)), use("soon", win("5h", 50, now+hr))}
	got, _ := Suggest(now, DefaultBalanceConfig(), acs, us, []BalCat{{ID: "c", Name: "c", AccountID: "a", Status: "idle"}})
	if len(got) != 1 || got[0].ToAccountID != "soon" {
		t.Fatalf("credits that expire first are spent first: %+v", got)
	}
}

func TestBalanceConfigValidate(t *testing.T) {
	t.Parallel()
	ok := DefaultBalanceConfig()
	if ok.Validate() != nil {
		t.Fatal("defaults must be valid")
	}
	for name, mod := range map[string]func(*BalanceConfig){
		"near > exhausted": func(c *BalanceConfig) { c.NearPct = 99 },
		"exhausted > 100":  func(c *BalanceConfig) { c.ExhaustedPct = 101 },
		"near < 1":         func(c *BalanceConfig) { c.NearPct = 0 },
		"horizon 0":        func(c *BalanceConfig) { c.HorizonHours = 0 },
		"horizon huge":     func(c *BalanceConfig) { c.HorizonHours = 500 },
		"headroom 100":     func(c *BalanceConfig) { c.MinHeadroomPct = 100 },
		"headroom < 0":     func(c *BalanceConfig) { c.MinHeadroomPct = -1 },
	} {
		c := ok
		mod(&c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPickSpawnAccount(t *testing.T) {
	t.Parallel()
	const now = int64(1_000_000_000)
	cfg := DefaultBalanceConfig() // spawn_min_free_pct 25
	cl := []string{"opus", "sonnet", "haiku"}
	cp := []string{"claude-haiku-4.5", "gpt-5"}
	tests := []struct {
		name            string
		accounts        []BalAccount
		usage           []store.Usage
		provider, model string
		wantID, wantMdl string
		wantReason      string
		ok              bool
	}{
		{"nearest reset wins", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 10, now+4*hr)), use("b", win("5h", 60, now+1*hr))}, "", "", "b", "", "free on 5h", true},
		{"below threshold skipped", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 10, now+4*hr)), use("b", win("5h", 80, now+1*hr))}, "", "", "a", "", "", true},
		{"near longer window skipped", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 10, now+4*hr), win("week", 92, now+50*hr)), use("b", win("5h", 50, now+5*hr))}, "", "", "b", "", "", true},
		{"all below threshold: most headroom", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...), acct("c", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 80, now+hr)), use("b", win("5h", 78, now+2*hr)), use("c", win("5h", 96, now+hr))}, "", "", "b", "", "no account has 25% free", true},
		{"measured before unmeasured", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("b", win("5h", 85, now+hr))}, "", "", "b", "", "", true},
		{"no usage data at all still picks", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			nil, "", "", "a", "", "no usage data", true},
		{"meter error still usable", []BalAccount{acct("a", "claude", cl...)},
			[]store.Usage{{AccountID: "a", Error: "boom"}}, "", "", "a", "", "meter unavailable", true},
		{"all exhausted: least spent", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 99, now+hr)), use("b", win("5h", 96, now+hr))}, "", "", "b", "", "exhausted", true},
		{"exhausted loses to unmeasured", []BalAccount{acct("a", "claude", cl...), acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 99, now+hr))}, "", "", "b", "", "", true},
		{"not ready skipped", []BalAccount{{ID: "a", Label: "a", Provider: "claude", Models: cl}, acct("b", "claude", cl...)},
			[]store.Usage{use("a", win("5h", 1, now+hr)), use("b", win("5h", 50, now+9*hr))}, "", "", "b", "", "", true},
		{"nothing ready", []BalAccount{{ID: "a", Label: "a", Provider: "claude"}}, nil, "", "", "", "", "", false},
		{"model maps across providers", []BalAccount{acct("a", "claude", cl...), acct("c", "copilot", cp...)},
			[]store.Usage{use("a", win("5h", 10, now+5*hr)), use("c", win("5h", 10, now+1*hr))}, "claude", "haiku", "c", "claude-haiku-4.5", "", true},
		{"unmappable model skips provider", []BalAccount{acct("a", "claude", cl...), acct("c", "copilot", cp...)},
			[]store.Usage{use("a", win("5h", 10, now+5*hr)), use("c", win("5h", 10, now+1*hr))}, "claude", "opus", "a", "opus", "", true},
		{"model nobody serves", []BalAccount{acct("c", "copilot", cp...)}, nil, "claude", "opus", "", "", "", false},
		{"model without provider needs exact id", []BalAccount{acct("a", "claude", cl...), acct("c", "copilot", cp...)},
			[]store.Usage{use("a", win("5h", 10, now+5*hr)), use("c", win("5h", 10, now+1*hr))}, "", "gpt-5", "c", "gpt-5", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := PickSpawnAccount(now, cfg, tc.accounts, tc.usage, tc.provider, tc.model)
			if ok != tc.ok || got.AccountID != tc.wantID || got.Model != tc.wantMdl || !strings.Contains(got.Reason, tc.wantReason) {
				t.Fatalf("got %+v ok=%v, want id=%q model=%q reason~%q ok=%v", got, ok, tc.wantID, tc.wantMdl, tc.wantReason, tc.ok)
			}
			if ok && got.Reason == "" {
				t.Fatal("empty reason")
			}
		})
	}
}

func TestPickPrefersCreditsExpiringSoonest(t *testing.T) {
	const now = int64(1_000_000_000_000)
	const day = 24 * hr
	cfg := DefaultBalanceConfig()
	accs := []BalAccount{acct("Jaime", "claude"), acct("HTI", "claude")}
	jaime := use("Jaime", win("5h", 7, now+5*hr), win("week", 1, now+7*day))
	tests := []struct {
		name   string
		usage  []store.Usage
		wantID string
		reason string
	}{
		{"unused 5h without reset", []store.Usage{jaime, use("HTI", win("5h", 0, 0), win("week", 49, now+3*day))},
			"HTI", "HTI: week credits expire in 3d, 100% free on 5h"},
		{"5h reset in the past counts as unused", []store.Usage{jaime, use("HTI", win("5h", 90, now-hr), win("week", 49, now+3*day))},
			"HTI", "HTI: week credits expire in 3d, 100% free on 5h"},
		{"fresher 5h loses to the sooner week", []store.Usage{use("Jaime", win("5h", 0, now+hr), win("week", 1, now+7*day)),
			use("HTI", win("5h", 60, now+4*hr), win("week", 49, now+3*day))}, "HTI", ""},
		{"week not started does not borrow the 5h reset", []store.Usage{use("Jaime", win("5h", 7, now+hr), win("week", 0, 0)),
			use("HTI", win("5h", 0, 0), win("week", 49, now+3*day))}, "HTI", ""},
		{"near exhausted is still skipped", []store.Usage{jaime, use("HTI", win("5h", 0, 0), win("week", 92, now+3*day))},
			"Jaime", ""},
		{"month only account ordered by its month", []store.Usage{jaime, use("HTI", win("month", 40, now+2*day))},
			"HTI", "month credits expire in 2d"},
		{"month only account expiring later", []store.Usage{jaime, use("HTI", win("month", 40, now+20*day))},
			"Jaime", "week credits expire in 7d"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spawn, _ := PickSpawnAccount(now, cfg, accs, tc.usage, "", "")
			if spawn.AccountID != tc.wantID || !strings.Contains(spawn.Reason, tc.reason) {
				t.Errorf("spawn: got %+v, want %q reason~%q", spawn, tc.wantID, tc.reason)
			}
			from := acct("full", "claude")
			sw, _ := PickSwitchAccount(now, cfg, accs, tc.usage, from, "", nil)
			if sw.AccountID != tc.wantID {
				t.Errorf("switch: got %+v, want %q", sw, tc.wantID)
			}
			moves, _ := Suggest(now, cfg, append([]BalAccount{from}, accs...),
				append([]store.Usage{use("full", win("5h", 99, now+hr))}, tc.usage...),
				[]BalCat{{ID: "c", Name: "c", AccountID: "full", Status: "idle"}})
			if len(moves) != 1 || moves[0].ToAccountID != tc.wantID {
				t.Errorf("suggest: got %+v, want %q", moves, tc.wantID)
			}
		})
	}
}

func TestBalanceConfigSpawnMinFree(t *testing.T) {
	t.Parallel()
	c := DefaultBalanceConfig()
	if c.SpawnMinFreePct != 25 || c.Validate() != nil {
		t.Fatalf("%+v", c)
	}
	for _, v := range []float64{-1, 100} {
		c.SpawnMinFreePct = v
		if c.Validate() == nil {
			t.Fatalf("spawn_min_free_pct %v accepted", v)
		}
	}
}

func TestPickSwitchAccount(t *testing.T) {
	t.Parallel()
	const now = int64(1_000_000_000)
	cfg := DefaultBalanceConfig()
	cl := []string{"opus", "sonnet", "haiku"}
	cp := []string{"claude-haiku-4.5", "gpt-5"}
	from := acct("a", "claude", cl...)
	tests := []struct {
		name     string
		accounts []BalAccount
		usage    []store.Usage
		model    string
		limited  map[string]bool
		wantID   string
		ok       bool
	}{
		{"same provider first even when the other resets sooner", []BalAccount{from, acct("b", "claude", cl...), acct("c", "copilot", cp...)},
			[]store.Usage{use("b", win("5h", 40, now+4*hr)), use("c", win("5h", 0, now+hr))}, "haiku", nil, "b", true},
		{"same provider ranked like spawn", []BalAccount{from, acct("b", "claude", cl...), acct("d", "claude", cl...)},
			[]store.Usage{use("b", win("5h", 10, now+4*hr)), use("d", win("5h", 60, now+1*hr))}, "", nil, "d", true},
		{"exhausted same provider falls to a mapped one", []BalAccount{from, acct("b", "claude", cl...), acct("c", "copilot", cp...)},
			[]store.Usage{use("b", win("5h", 99, now+hr)), use("c", win("5h", 10, now+hr))}, "haiku", nil, "c", true},
		{"default model stays on its provider", []BalAccount{from, acct("b", "claude", cl...), acct("c", "copilot", cp...)},
			[]store.Usage{use("b", win("5h", 99, now+hr)), use("c", win("5h", 10, now+hr))}, "", nil, "", false},
		{"limited accounts are skipped", []BalAccount{from, acct("b", "claude", cl...)},
			[]store.Usage{use("b", win("5h", 0, now+hr))}, "", map[string]bool{"b": true}, "", false},
		{"never the account itself", []BalAccount{from}, []store.Usage{use("a", win("5h", 0, now+hr))}, "", nil, "", false},
		{"unmeasured is usable", []BalAccount{from, acct("b", "claude", cl...)}, nil, "", nil, "b", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := PickSwitchAccount(now, cfg, tc.accounts, tc.usage, from, tc.model, tc.limited)
			if ok != tc.ok || got.AccountID != tc.wantID {
				t.Fatalf("got %+v ok=%v, want %q %v", got, ok, tc.wantID, tc.ok)
			}
		})
	}
}
