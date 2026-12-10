package core

import (
	"regexp"
	"strings"
	"time"
)

func afterSeconds(n int) <-chan time.Time { return time.After(time.Duration(n) * time.Second) }

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slug makes a short branch-safe slug.
func Slug(s string, max int) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > max {
		s = strings.Trim(s[:max], "-")
	}
	if s == "" {
		s = "work"
	}
	return s
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

var catNames = []string{"Biscuit", "Pixel", "Tofu", "Mochi", "Whiskers", "Pickles", "Noodle", "Maple", "Ziggy", "Olive", "Pepper", "Waffle",
	"Muffin", "Sprout", "Clover", "Pumpkin", "Nacho", "Bean", "Miso", "Latte", "Cinder", "Fudge", "Juniper", "Marble"}
