package provider

import (
	"testing"
	"time"
)

func TestDetectLimit(t *testing.T) {
	ams, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Skip("no tz data:", err)
	}
	now := time.Date(2027, 1, 1, 18, 40, 0, 0, ams)
	at := func(y int, mo time.Month, d, h, mi int) int64 {
		return time.Date(y, mo, d, h, mi, 0, 0, ams).UnixMilli()
	}
	cases := []struct {
		prov, text string
		hit        bool
		reset      int64
	}{
		{"claude", "You've hit your 5-hour limit · resets 8:40pm (Europe/Amsterdam)", true, at(2027, 1, 1, 20, 40)},
		{"claude", "You've hit your individual spend limit · run /usage-credits to ask your admin for a higher limit · your 5-hour limit resets 7pm (Europe/Amsterdam)", true, at(2027, 1, 1, 19, 0)},
		{"claude", "You've hit your 5-hour limit · resets 3:10pm (Europe/Amsterdam)", true, at(2027, 1, 2, 15, 10)}, // already past today: tomorrow
		{"claude", "You've hit your weekly limit · resets Jan 5, 9am (Europe/Amsterdam)", true, at(2027, 1, 5, 9, 0)},
		{"claude", "Claude AI usage limit reached|1799999999", true, 1799999999000},
		{"claude", "Credit balance is too low", true, 0},
		{"copilot", "You have exceeded your premium request allowance for this month.", true, 0},
		{"agy", `{"code":429,"status":"RESOURCE_EXHAUSTED"}`, true, 0},
		{"grok", "Your team has no remaining credits", true, 0},
		{"claude", "API Error: 500 Internal server error", false, 0},
		{"claude", "rate limit, retry later", false, 0},
		{"copilot", "Resource exhausted", false, 0},
	}
	for _, c := range cases {
		l, ok := DetectLimit(c.prov, c.text, now)
		if ok != c.hit || l.ResetsAt != c.reset {
			t.Errorf("%s %q: got %v reset %v, want %v %v", c.prov, c.text, ok, time.UnixMilli(l.ResetsAt).In(ams), c.hit, time.UnixMilli(c.reset).In(ams))
		}
	}
}
