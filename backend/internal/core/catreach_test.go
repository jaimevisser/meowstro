package core

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestCanMessage(t *testing.T) {
	t.Parallel()
	pv1 := store.Agent{ID: "pv1", Kind: "purrvisor", ProjectIDs: []string{"p1", "p2"}}
	pv2 := store.Agent{ID: "pv2", Kind: "purrvisor", ProjectIDs: []string{"p3"}}
	k1 := store.Agent{ID: "k1", Kind: "agent", ParentID: "pv1", ProjectID: "p1", ProjectIDs: []string{}}
	k2 := store.Agent{ID: "k2", Kind: "agent", ParentID: "pv1", ProjectID: "p2", ProjectIDs: []string{}}
	k3 := store.Agent{ID: "k3", Kind: "agent", ParentID: "pv2", ProjectID: "p1", ProjectIDs: []string{}} // shares p1 with k1
	k4 := store.Agent{ID: "k4", Kind: "agent", ParentID: "pv2", ProjectID: "p3", ProjectIDs: []string{}} // shares nothing with k1
	solo := store.Agent{ID: "solo", Kind: "agent", ProjectID: "p9", ProjectIDs: []string{}}
	ended := k2
	ended.EndedAt = 5
	tests := []struct {
		name       string
		from, to   store.Agent
		parentLive bool
		ok         bool
		why        string
	}{
		{"self", k1, k1, true, false, ReachSelf},
		{"ended recipient", k1, ended, true, false, ReachEnded},
		{"parent to child", pv1, k1, true, true, ""},
		{"child to parent", k1, pv1, true, true, ""},
		{"siblings", k1, k2, true, true, ""},
		{"siblings, parent gone", k1, k2, false, false, ReachOut},
		{"purrvisor to purrvisor", pv1, pv2, true, true, ""},
		{"purrvisor to its own child", pv2, k3, true, true, ""},
		{"purrvisor to foreign kitten on accessible project", pv1, k3, true, true, ""},
		{"purrvisor to kitten on other project", pv1, k4, true, false, ReachOut},
		{"kitten to kitten sharing a project", k1, k3, true, true, ""},
		{"kitten to kitten sharing nothing", k1, k4, true, false, ReachOut},
		{"kitten to other purrvisor sharing a project", k1, store.Agent{ID: "pv3", Kind: "purrvisor", ProjectIDs: []string{"p1"}}, true, true, ""},
		{"kitten to other purrvisor, no shared project", k1, pv2, true, false, ReachOut},
		{"kitten to unrelated kitten", k1, solo, true, false, ReachOut},
	}
	for _, tc := range tests {
		ok, why := canMessage(tc.from, tc.to, tc.parentLive)
		if ok != tc.ok || why != tc.why {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", tc.name, ok, why, tc.ok, tc.why)
		}
	}
}

func TestRelation(t *testing.T) {
	t.Parallel()
	pv := store.Agent{ID: "pv", Kind: "purrvisor", ProjectIDs: []string{"p1"}}
	k1 := store.Agent{ID: "k1", ParentID: "pv", ProjectID: "p1"}
	k2 := store.Agent{ID: "k2", ParentID: "pv", ProjectID: "p1"}
	k3 := store.Agent{ID: "k3", ParentID: "other", ProjectID: "p1"}
	k4 := store.Agent{ID: "k4", ParentID: "other", ProjectID: "p2"}
	for _, tc := range []struct {
		me, other store.Agent
		want      string
	}{{k1, pv, "parent"}, {pv, k1, "child"}, {k1, k2, "sibling"}, {k1, k3, "same_project"}, {k1, k4, "other"}} {
		if got := Relation(tc.me, tc.other); got != tc.want {
			t.Errorf("%s vs %s: %s, want %s", tc.me.ID, tc.other.ID, got, tc.want)
		}
	}
}

func TestCatLoopLimitDefault(t *testing.T) {
	t.Parallel()
	m := &Manager{}
	if got := m.catLoopLimit(); got != CatLoopLimit {
		t.Fatalf("default limit %d, want %d", got, CatLoopLimit)
	}
	m.Cfg.CatLoopLimit = 3
	if got := m.catLoopLimit(); got != 3 {
		t.Fatalf("configured limit %d", got)
	}
}
