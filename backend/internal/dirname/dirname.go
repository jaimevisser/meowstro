// Package dirname turns the names the user sees (project, cat) into folder names under the data dir.
package dirname

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	unsafeRe = regexp.MustCompile(`[^a-z0-9._-]+`)
	dashesRe = regexp.MustCompile(`-{2,}`)
)

// Safe lowercases (easier in a terminal): spaces become "-", anything outside [a-z0-9._-] is dropped, repeated "-" collapse,
// and the result is never empty, "." or ".." (fallback is fallback, or "unnamed").
func Safe(name, fallback string) string {
	s := strings.Join(strings.Fields(strings.ToLower(name)), "-")
	s = unsafeRe.ReplaceAllString(s, "")
	s = dashesRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-.")
	}
	if s == "" {
		if fallback == "" {
			fallback = "unnamed"
		}
		return fallback
	}
	return s
}

// Claim creates parent/<name><suffix> and returns its path. When that exists (in any letter case) it tries <name>-2<suffix>, -3, ...:
// deterministic, and os.Mkdir makes the claim atomic so two callers never share a folder. Nothing existing is touched.
func Claim(parent, name, suffix string) (string, error) {
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	taken := map[string]bool{} // compared case-insensitively: the default macOS filesystem is
	if ents, err := os.ReadDir(parent); err == nil {
		for _, e := range ents {
			taken[strings.ToLower(e.Name())] = true
		}
	}
	for i := 1; i < 10000; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s-%d", name, i)
		}
		if taken[strings.ToLower(n+suffix)] {
			continue
		}
		p := filepath.Join(parent, n+suffix)
		err := os.Mkdir(p, 0o755)
		if err == nil {
			return p, nil
		}
		if !os.IsExist(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("no free folder name for %q in %s", name, parent)
}
