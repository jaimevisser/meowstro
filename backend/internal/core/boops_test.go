package core

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestNextBoop(t *testing.T) {
	t.Parallel()
	loc := time.Local
	at := func(y int, mo time.Month, d, h, mi int) time.Time { return time.Date(y, mo, d, h, mi, 0, 0, loc) }
	now := at(2026, 12, 11, 10, 0) // a Friday
	cases := []struct {
		name string
		s    BoopSchedule
		want time.Time
		ok   bool
	}{
		{"daily later today", BoopSchedule{Kind: "daily", Time: "11:30"}, at(2026, 12, 11, 11, 30), true},
		{"daily already passed -> tomorrow", BoopSchedule{Kind: "daily", Time: "09:00"}, at(2026, 12, 12, 9, 0), true},
		{"weekly monday", BoopSchedule{Kind: "weekly", Time: "08:15", Days: []int{1}}, at(2026, 12, 14, 8, 15), true},
		{"weekdays only from friday evening", BoopSchedule{Kind: "daily", Time: "17:00", Days: []int{1, 2, 3, 4, 5}}, at(2026, 12, 11, 17, 0), true},
		{"weekdays only, passed -> monday", BoopSchedule{Kind: "daily", Time: "09:00", Days: []int{1, 2, 3, 4, 5}}, at(2026, 12, 14, 9, 0), true},
		{"interval", BoopSchedule{Kind: "interval", EveryMins: 90}, now.Add(90 * time.Minute), true},
		{"once in the future", BoopSchedule{Kind: "once", At: at(2026, 12, 25, 12, 0).UnixMilli()}, at(2026, 12, 25, 12, 0), true},
	}
	for _, c := range cases {
		got, ok := NextBoop(c.s, now)
		if ok != c.ok || (ok && got != c.want.UnixMilli()) {
			t.Errorf("%s: got %v %v, want %v", c.name, time.UnixMilli(got), ok, c.want)
		}
	}
	if _, ok := NextBoop(BoopSchedule{Kind: "once", At: now.Add(-time.Hour).UnixMilli()}, now); ok {
		t.Error("a one-off in the past has no next time")
	}
}

func TestParseSchedule(t *testing.T) {
	t.Parallel()
	bad := []string{`{"kind":"daily"}`, `{"kind":"daily","time":"25:00"}`, `{"kind":"weekly","time":"09:00"}`, `{"kind":"interval","every_mins":0}`, `{"kind":"once"}`, `{"kind":"x"}`}
	for _, b := range bad {
		if _, err := parseSchedule([]byte(b)); err == nil {
			t.Errorf("%s should be rejected", b)
		}
	}
	if _, err := parseSchedule([]byte(`{"kind":"weekly","time":"09:00","days":[1,3]}`)); err != nil {
		t.Error(err)
	}
}

// An evaluation holding a snapshot taken before its boop was deleted must not re-arm it.
func TestStaleWatchSnapshotNeverRearms(t *testing.T) {
	t.Parallel()
	m, db, kid, _ := newAssignmentFixture(t)
	ctx := context.Background()
	cfg, _ := json.Marshal(map[string]any{"agent": kid.ID, "tokens": 5})
	b, err := db.CreateBoop(ctx, store.Boop{Name: "watch", AgentID: kid.ID, Source: "cat_context", Config: cfg, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteBoop(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	m.evalWatchBoop(ctx, b, WatchConfig{Agent: kid.ID, Tokens: 5})
	if _, ok := m.watch.trip[b.ID]; ok {
		t.Fatal("a deleted boop was re-armed from a stale snapshot")
	}
}

// A standing watch boop created while its condition already holds fires once, even when another evaluation (the
// watched cat's own updates) judges it between the insert and the arming of its trip flag.
func TestWatchBoopCreatedUnderEvaluationFiresOnce(t *testing.T) {
	t.Parallel()
	m, _, kid, parent := newAssignmentFixture(t)
	ctx := context.Background()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { // the watched cat's agent.updated stream, as fast as it goes
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				m.evalWatchBoops(kid.ID)
			}
		}
	}()
	defer func() { close(stop); <-done }()
	once := false
	cfg, _ := json.Marshal(map[string]any{"agent": kid.ID, "once": once})
	for i := 0; i < 30; i++ {
		b, err := m.CreateBoop(ctx, BoopSpec{Name: "watch", AgentID: parent.ID, Source: "cat_idle", Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		m.evalWatchBoops(kid.ID) // after CreateBoop returned: the boop is armed, this only fires it if nobody has
		g, err := m.DB.GetBoop(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if g.FireCount != 1 {
			t.Fatalf("iteration %d: a standing boop whose condition held all along fired %d times", i, g.FireCount)
		}
		if err := m.DeleteBoop(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
	}
}
