package core

import (
	"strings"
	"testing"
)

func TestCleanTitle(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("word ", 30)
	tests := []struct{ in, want string }{
		{"Plain title", "Plain title"},
		{"**Bold** and __also bold__", "Bold and also bold"},
		{"*italic* and _italic_ text", "italic and italic text"},
		{"***both***", "both"},
		{"~~gone~~ now", "gone now"},
		{"Fixed `foo_bar()` today", "Fixed foo_bar() today"},
		{"``double`` ticks", "double ticks"},
		{"# Heading", "Heading"},
		{"### Deep heading", "Deep heading"},
		{"> quoted", "quoted"},
		{"- bullet", "bullet"},
		{"* star bullet", "star bullet"},
		{"1. first", "first"},
		{"2) second", "second"},
		{"See [the docs](https://example.com/x_y) now", "See the docs now"},
		{"![alt text](img.png) pic", "alt text pic"},
		{"snake_case_name stays", "snake_case_name stays"},
		{"a_b_c and __init__ and _private_", "a_b_c and init and private"},
		{"use my_var_name and *emph*", "use my_var_name and emph"},
		{"2 * 3 * 4", "2 * 3 * 4"},
		{"line one\nline two", "line one line two"},
		{"# Title\n\nbody  text", "Title body text"},
		{"  spaced   out  ", "spaced out"},
		{"**", "**"}, // nothing to strip: left alone
		{long, strings.TrimSpace(strings.Repeat("word ", 15)) + "…"},
		{strings.Repeat("x", 120), strings.Repeat("x", 80) + "…"},
	}
	for _, tc := range tests {
		got := CleanTitle(tc.in)
		if tc.in == long {
			// cut on a word boundary at or below the limit
			if !strings.HasSuffix(got, "…") || len([]rune(got)) > titleMax+1 || strings.Contains(strings.TrimSuffix(got, "…"), "wor…") || !strings.HasSuffix(strings.TrimSuffix(got, "…"), "word") {
				t.Errorf("long title: %q", got)
			}
			continue
		}
		if got != tc.want {
			t.Errorf("CleanTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
