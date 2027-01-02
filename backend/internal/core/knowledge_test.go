package core

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParseLogFile(t *testing.T) {
	t.Parallel()
	content := "junk\n09:05 > [Gearbox] first [x] one\n\n23:59 > [User] second\n9:5 > [Bad] no\n"
	es := parseLogFile("projects/meow/log/2026-12-18-gearbox.md", content)
	if len(es) != 2 {
		t.Fatalf("entries: %+v", es)
	}
	a, b := es[0], es[1]
	if a.ID != "projects/meow/log/2026-12-18-gearbox.md:2" || a.Cat != "Gearbox" || a.Text != "first [x] one" || a.Project != "meow" || a.Scope != "project" || a.Date != "2026-12-18" || a.Line != 2 {
		t.Fatalf("a: %+v", a)
	}
	if b.Line != 4 || b.Cat != "User" || b.TS-a.TS != (14*60+54)*60*1000 {
		t.Fatalf("b: %+v (a.TS %d)", b, a.TS)
	}
	g := parseLogFile("general/log/2026-01-01-x.md", "01:00 > [X] hi\n")
	if len(g) != 1 || g[0].Scope != "general" || g[0].Project != "" {
		t.Fatalf("general: %+v", g)
	}
	for _, bad := range []string{"general/log/notes.md", "other/log/2026-01-01-x.md", "projects/a/2026-01-01-x.md"} {
		if es := parseLogFile(bad, "01:00 > [X] hi\n"); es != nil {
			t.Fatalf("%s parsed: %+v", bad, es)
		}
	}
}

func TestCleanLogText(t *testing.T) {
	t.Parallel()
	if s, tr := cleanLogText("  a\nb\t c  "); s != "a b c" || tr {
		t.Fatalf("%q %v", s, tr)
	}
	s, tr := cleanLogText(strings.Repeat("é", 401))
	if !tr || utf8.RuneCountInString(s) != MaxLogText {
		t.Fatalf("%d %v", utf8.RuneCountInString(s), tr)
	}
	if s, tr := cleanLogText(strings.Repeat("a", 400)); tr || len(s) != 400 {
		t.Fatal("exactly 400 must pass")
	}
}

func TestManualHelpers(t *testing.T) {
	t.Parallel()
	if d := manualDescription("\n## Use when x\nmore"); d != "Use when x" {
		t.Fatal(d)
	}
	for in, want := range map[string]string{"README": "README", "readme.md": "README", "Git-Gotchas": "git-gotchas", "a.md": "a"} {
		if got, err := normManual(in); err != nil || got != want {
			t.Fatalf("%s: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "-x", "a_b", "a/b", strings.Repeat("a", 65)} {
		if _, err := normManual(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
