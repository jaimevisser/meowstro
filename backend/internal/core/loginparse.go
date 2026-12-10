package core

import (
	"regexp"
	"strings"
)

var (
	urlRe       = regexp.MustCompile(`https://[^\s"'<>\x1b\x07]+`)
	deviceRe    = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4}\b`)
	claudeTokRe = regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{20,}`)
)

// ExtractURL returns the first https URL in terminal output that passes accept (nil = any).
func ExtractURL(text string, accept func(string) bool) string {
	for _, u := range urlRe.FindAllString(StripANSI(text), -1) {
		u = strings.TrimRight(u, ".,);]")
		if accept == nil || accept(u) {
			return u
		}
	}
	return ""
}

// ExtractDeviceCode returns a GitHub-style one-time device code ("ABCD-1234") from output.
func ExtractDeviceCode(text string) string {
	return deviceRe.FindString(StripANSI(text))
}

// ExtractClaudeToken returns a long-lived Claude OAuth token printed by `claude setup-token`.
// Tokens wrapped by a narrow terminal are re-joined: following lines are appended only while
// they are a single word made of token characters.
func ExtractClaudeToken(text string) string {
	lines := strings.Split(strings.ReplaceAll(StripANSI(text), "\r", ""), "\n")
	word := regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)
	for i, l := range lines {
		j := strings.Index(l, "sk-ant-")
		if j < 0 {
			continue
		}
		tok := strings.TrimSpace(l[j:])
		for k := i + 1; k < len(lines) && word.MatchString(strings.TrimSpace(lines[k])); k++ {
			tok += strings.TrimSpace(lines[k])
		}
		return claudeTokRe.FindString(tok)
	}
	return ""
}

// claudeAuthURL accepts the OAuth authorize URL (not docs links).
func claudeAuthURL(u string) bool {
	l := strings.ToLower(u)
	if strings.Contains(l, "docs.") || strings.Contains(l, "/docs") {
		return false
	}
	return strings.Contains(l, "oauth") || strings.Contains(l, "authorize") || strings.Contains(l, "claude.ai") || strings.Contains(l, "anthropic.com")
}
