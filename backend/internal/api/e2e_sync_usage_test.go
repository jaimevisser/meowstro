package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// sampledAt is when the node's stored sample of the window was taken; 0 when it has none.
func (e *env) sampledAt(accountID, window string) (at int64) {
	e.m.DB.QueryRowContext(context.Background(), `SELECT sampled_at FROM account_usage WHERE account_id=? AND window=?`, accountID, window).Scan(&at)
	return at
}

func (e *env) usageOps() (n int) {
	e.t.Helper()
	if err := e.m.DB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM oplog WHERE tbl='account_usage' AND origin=?`, e.m.NodeID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) usageWindows(accountID string) []store.UsageWindow {
	e.t.Helper()
	var us []store.Usage
	e.must("GET", "/usage", nil, &us)
	for _, u := range us {
		if u.AccountID == accountID {
			return u.Windows
		}
	}
	return nil
}

func TestUsageSampleVisibleOnPeer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := clock.NewFake(time.Now())
	a, b := newEnvClock(t, clk), newEnv(t)
	pairNodes(a, b)
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake-a"}, &acc)
	resets := clk.Now().Add(time.Hour).UnixMilli()
	put := func() {
		t.Helper()
		if err := a.m.DB.PutUsage(ctx, acc.ID, "5h", 42, 100, resets); err != nil {
			t.Fatal(err)
		}
	}
	onPeer := func(what string) {
		t.Helper()
		syncBoth(a, b)
		b.waitOn(what, func() bool { return b.sampledAt(acc.ID, "5h") == a.sampledAt(acc.ID, "5h") })
	}

	events, cancel := b.m.Bus.Subscribe()
	defer cancel()
	put()
	taken := a.sampledAt(acc.ID, "5h")
	onPeer("the sample on B")
	if w := b.usageWindows(acc.ID); len(w) != 1 || w[0].Used != 42 || w[0].Quota != 100 || w[0].ResetsAt != resets {
		t.Fatalf("usage on B: %+v", w)
	}
	for told := false; !told; {
		select {
		case ev := <-events:
			told = ev.Type == "usage.updated"
		case <-time.After(waitLimit):
			t.Fatal("B was not told about the usage")
		}
	}

	ops := a.usageOps()
	clk.Advance(4 * time.Minute)
	put()
	if got := a.usageOps(); got != ops || a.sampledAt(acc.ID, "5h") != taken {
		t.Fatalf("unchanged sample within 5 min: %d ops (had %d), sampled_at %d (was %d)", got, ops, a.sampledAt(acc.ID, "5h"), taken)
	}
	clk.Advance(time.Minute)
	seq, err := a.m.DB.LocalSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	put()
	sent, _, err := a.m.DB.OpsAfter(ctx, a.m.NodeID, seq, 10, 1<<20)
	if err != nil || len(sent) != 1 || len(sent[0].Cols) != 4 {
		t.Fatalf("a refreshed sample must send the whole row: %+v %v", sent, err)
	}
	onPeer("the refreshed sample on B")

	// no code path prunes a window yet: delete it as one would
	if _, err := a.m.DB.ExecContext(ctx, `DELETE FROM account_usage WHERE account_id=?`, acc.ID); err != nil {
		t.Fatal(err)
	}
	syncBoth(a, b)
	b.waitOn("the window gone on B", func() bool { return len(b.usageWindows(acc.ID)) == 0 })
	put()
	onPeer("the window back on B")
	if w := b.usageWindows(acc.ID); len(w) != 1 || w[0].Used != 42 {
		t.Fatalf("usage on B after the window came back: %+v", w)
	}
}
