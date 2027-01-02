package core

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
)

// A recorded account limit is deleted once its reset has passed; a live one stays.
func TestLimitedUntilPrunesExpired(t *testing.T) {
	t.Parallel()
	clk := clock.NewFake(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC))
	g := newGateEnv(t, clk)
	ctx := context.Background()
	soon := clk.Now().Add(time.Hour).UnixMilli()
	later := clk.Now().Add(3 * time.Hour).UnixMilli()
	for id, v := range map[string]string{"a": strconv.FormatInt(soon, 10), "b": strconv.FormatInt(later, 10), "c": "garbage"} {
		if err := g.db.SetSetting(ctx, limitKeyPrefix+id, v); err != nil {
			t.Fatal(err)
		}
	}
	has := func(id string) bool { _, err := g.db.GetSetting(ctx, limitKeyPrefix+id); return err == nil }

	if g.m.limitedUntil(ctx, "a") != soon || !has("a") {
		t.Fatal("a live limit must be kept")
	}
	if g.m.limitedUntil(ctx, "c") != 0 || has("c") {
		t.Fatal("an unreadable record must be pruned")
	}
	clk.Advance(2 * time.Hour)
	if g.m.limitedUntil(ctx, "a") != 0 || has("a") {
		t.Fatal("an expired limit must be pruned on read")
	}
	if g.m.limitedUntil(ctx, "b") != later || !has("b") {
		t.Fatal("a limit still running must stay")
	}
}
