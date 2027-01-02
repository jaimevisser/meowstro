package core

import (
	"context"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Canned output of a signed-in account (`agy usage --json`, one line).
const agyUsageCanned = `{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t100%\t2026-12-22T07:58:52Z\n","duration_seconds":0,"num_turns":0,"usage":{},"command":{"name":"usage","data":{"description":"...","groups":[{"name":"Gemini Models","description":"Models within this group: Gemini 4 Hydrogen","buckets":[{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":1,"reset_time":"2026-12-22T07:58:52Z"}]}]}}}`

func agyUsageWith(remaining string) string {
	return `{"status":"SUCCESS","response":"","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":` + remaining + `,"reset_time":"2026-12-22T07:58:52Z"}]}]}}}`
}

func TestParseAgyUsageCanned(t *testing.T) {
	t.Parallel()
	got, err := ParseAgyUsage([]byte(agyUsageCanned))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Window != "week" || got[0].Used != 0 {
		t.Fatalf("got %+v", got)
	}
	want := time.Date(2026, 12, 22, 7, 58, 52, 0, time.UTC).UnixMilli()
	if got[0].ResetsAt != want {
		t.Fatalf("resets_at %d, want %d", got[0].ResetsAt, want)
	}
}

func TestParseAgyUsageQuarterRemaining(t *testing.T) {
	t.Parallel()
	got, err := ParseAgyUsage([]byte(agyUsageWith("0.25")))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Used != 75 {
		t.Fatalf("got %+v, want used 75", got)
	}
}

func TestParseAgyUsageMalformed(t *testing.T) {
	t.Parallel()
	// Not JSON at all.
	if _, err := ParseAgyUsage([]byte("usage: unknown flag")); err == nil {
		t.Fatal("non-JSON output must be an error")
	}
	// A bucket without remaining_fraction is skipped; the good bucket in the same reply is kept.
	mixed := `{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[` +
		`{"window":"monthly","reset_time":"2026-12-22T07:58:52Z"},` +
		`{"window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-22T07:58:52Z"}]}]}}}`
	got, err := ParseAgyUsage([]byte(mixed))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Window != "week" || got[0].Used != 50 {
		t.Fatalf("got %+v", got)
	}
	// Only unusable buckets: an error, not an empty meter.
	if _, err := ParseAgyUsage([]byte(agyUsageWith("1.5"))); err == nil {
		t.Fatal("remaining_fraction above 1 must not produce a window")
	}
}

func TestParseAgyUsageNotSuccess(t *testing.T) {
	t.Parallel()
	_, err := ParseAgyUsage([]byte(`{"status":"ERROR","response":"quota service unavailable"}`))
	if err == nil || err.Error() != `agy usage status "ERROR": quota service unavailable` {
		t.Fatalf("got %v", err)
	}
	_, err = ParseAgyUsage([]byte(`{"status":"ERROR","response":"Not logged in. Run agy login."}`))
	if err == nil || err.Error() != "agy is not signed in for this account; log in again" {
		t.Fatalf("auth failure must say so, got %v", err)
	}
}

func TestParseAgyUsageHighestUsedPerWindow(t *testing.T) {
	t.Parallel()
	out := `{"status":"SUCCESS","command":{"data":{"groups":[` +
		`{"buckets":[{"window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-22T07:58:52Z"}]},` +
		`{"buckets":[{"window":"weekly","remaining_fraction":0.2,"reset_time":"2026-12-22T07:58:52Z"},` +
		`{"window":"monthly","remaining_fraction":0.9,"reset_time":"2027-01-01T00:00:00Z"}]}]}}}`
	got, err := ParseAgyUsage([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Window != "week" || got[0].Used != 80 || got[1].Window != "month" {
		t.Fatalf("got %+v", got)
	}
}

func TestStoreAgyUsageWritesWindows(t *testing.T) {
	t.Parallel()
	m := testManager(t)
	ctx := context.Background()
	acc, err := m.NewAccount(ctx, store.Account{Provider: "agy", Label: "agy usage test"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.storeAgyUsage(ctx, acc.ID, []byte(agyUsageWith("0.25"))); err != nil {
		t.Fatal(err)
	}
	list, err := m.DB.ListUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range list {
		if u.AccountID != acc.ID {
			continue
		}
		if len(u.Windows) != 1 || u.Windows[0].Window != "week" || u.Windows[0].Percent != 75 || u.Windows[0].Quota != 100 {
			t.Fatalf("stored windows %+v", u.Windows)
		}
		return
	}
	t.Fatal("account missing from usage list")
}
