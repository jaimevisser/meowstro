package dirname

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafe(t *testing.T) {
	for in, want := range map[string]string{
		"My App":            "My-App",
		"Mr. Mittens":       "Mr.-Mittens",
		"  a   b  ":         "a-b",
		"a/b\\c:d*e":        "abcde",
		"../../etc":         "etc",
		"..":                "unnamed",
		".":                 "unnamed",
		"":                  "unnamed",
		"🐱🐱":                "unnamed",
		"café":              "caf",
		"x--y - z":          "x-y-z",
		".hidden":           "hidden",
		"Dr. Zoomies":       "Dr.-Zoomies",
		"Jean-Claw Van D":   "Jean-Claw-Van-D",
		"snake_case v1.2.3": "snake_case-v1.2.3",
	} {
		if got := Safe(in, ""); got != want {
			t.Errorf("Safe(%q) = %q, want %q", in, got, want)
		}
	}
	if Safe("???", "cat") != "cat" {
		t.Error("fallback")
	}
	if n := len(Safe(string(make([]byte, 0))+"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "")); n > 80 {
		t.Errorf("too long: %d", n)
	}
}

func TestClaimCollisions(t *testing.T) {
	root := t.TempDir()
	var got []string
	for range 3 {
		p, err := Claim(root, "Kit", "")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, filepath.Base(p))
	}
	if got[0] != "Kit" || got[1] != "Kit-2" || got[2] != "Kit-3" {
		t.Fatalf("%v", got)
	}
	// a name with a suffix collides on the full name; an existing file is never touched
	os.WriteFile(filepath.Join(root, "app.git"), []byte("x"), 0o644)
	p, err := Claim(root, "app", ".git")
	if err != nil || filepath.Base(p) != "app-2.git" {
		t.Fatalf("%q %v", p, err)
	}
}
