package provider

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Limit is a turn that failed because the account hit a usage limit or ran out of credits ("account_limit"), as
// opposed to any other failure.
type Limit struct {
	Text     string // the provider's message
	ResetsAt int64  // unix ms when the provider said the limit resets; 0 = it did not say
}

// limitPhrases are matched (lower case) against a failed turn's error text, per provider; "" applies to all.
// Claude's are verified against the CLI's real output (2027-01-01: "You've hit your 5-hour limit · resets 8:40pm
// (Europe/Amsterdam)", "You've hit your individual spend limit · … · your 5-hour limit resets 7pm (…)"); the others
// follow the providers' documented wording and have not been seen in a real turn yet (docs/providers.md).
var limitPhrases = map[string][][]string{
	"": { // each entry: all words must occur
		{"usage limit reached"}, {"usage limit exceeded"}, {"hit your", "limit"},
		{"quota exceeded"}, {"exceeded your", "quota"}, {"out of credits"}, {"insufficient credits"}, {"credit balance is too low"},
	},
	"claude":  {{"claude ai usage limit reached"}, {"out of extra usage"}, {"spend limit"}},
	"copilot": {{"premium request", "allowance"}, {"premium request", "limit"}, {"monthly limit"}, {"quota", "exhausted"}},
	"agy":     {{"resource_exhausted"}, {"exhausted your capacity"}, {"quota", "exhausted"}},
	"grok":    {{"spending limit"}, {"credits", "exhausted"}, {"no remaining credits"}},
}

// DetectLimit classifies a failed turn's error text. now is the time the turn failed (the node clock), used to
// turn a reset given as a time of day into a timestamp.
func DetectLimit(provider, text string, now time.Time) (Limit, bool) {
	low := strings.ToLower(text)
	hit := false
	for _, key := range []string{"", provider} {
		for _, words := range limitPhrases[key] {
			all := true
			for _, w := range words {
				all = all && strings.Contains(low, w)
			}
			hit = hit || all
		}
	}
	if !hit {
		return Limit{}, false
	}
	return Limit{Text: strings.TrimSpace(text), ResetsAt: parseReset(text, now)}, true
}

var (
	// "resets 8:40pm (Europe/Amsterdam)", "resets 7pm", "resets Jan 5, 9am (Europe/Amsterdam)", "resets at 10:00 (UTC)"
	resetClockRe = regexp.MustCompile(`(?i)resets?\s+(?:at\s+)?(?:([A-Z][a-z]{2})\w*\s+(\d{1,2}),?\s+(?:at\s+)?)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)?(?:\s*\(([^)]+)\))?`)
	// the older Claude form "Claude AI usage limit reached|1767294000" (unix seconds)
	resetEpochRe = regexp.MustCompile(`\|(\d{10})\b`)
)

// parseReset finds the reset time in a limit message; 0 when there is none.
func parseReset(text string, now time.Time) int64 {
	if m := resetEpochRe.FindStringSubmatch(text); m != nil {
		s, _ := strconv.ParseInt(m[1], 10, 64)
		return s * 1000
	}
	m := resetClockRe.FindStringSubmatch(text)
	if m == nil || (m[4] == "" && m[5] == "") { // a bare number ("resets 5") is not a time
		return 0
	}
	h, _ := strconv.Atoi(m[3])
	mins, _ := strconv.Atoi(m[4])
	switch strings.ToLower(m[5]) {
	case "pm":
		if h < 12 {
			h += 12
		}
	case "am":
		if h == 12 {
			h = 0
		}
	}
	if h > 23 || mins > 59 {
		return 0
	}
	loc := now.Location()
	if m[6] != "" {
		if l, err := time.LoadLocation(strings.TrimSpace(m[6])); err == nil {
			loc = l
		}
	}
	local := now.In(loc)
	t := time.Date(local.Year(), local.Month(), local.Day(), h, mins, 0, 0, loc)
	if m[1] != "" {
		mon, err := time.Parse("Jan", m[1][:1]+strings.ToLower(m[1][1:3]))
		if err != nil {
			return 0
		}
		day, _ := strconv.Atoi(m[2])
		t = time.Date(local.Year(), mon.Month(), day, h, mins, 0, 0, loc)
		if !t.After(now) {
			t = t.AddDate(1, 0, 0)
		}
	} else if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t.UnixMilli()
}
