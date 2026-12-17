package dirname

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafe(t *testing.T) {
	for in, want := range map[string]string{
		"My App":                 "my-app",
		"Mr. Mittens":            "mr.-mittens",
		"  a   b  ":              "a-b",
		"a/b\\c:d*e":             "abcde",
		"../../etc":              "etc",
		"..":                     "unnamed",
		".":                      "unnamed",
		"":                       "unnamed",
		"🐱🐱":                     "unnamed",
		"café":                   "caf",
		"Gandalf the Grey Tabby": "gandalf-the-grey-tabby",
		"x--y - z":               "x-y-z",
		".hidden":                "hidden",
		"Dr. Zoomies":            "dr.-zoomies",
		"Jean-Claw Van D":        "jean-claw-van-d",
		"snake_case v1.2.3":      "snake_case-v1.2.3",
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

func TestClaimCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "Foo"), 0o755) // made by hand, with capitals
	p, err := Claim(root, "foo", "")
	if err != nil || filepath.Base(p) != "foo-2" {
		t.Fatalf("%q %v", p, err)
	}
	p, err = Claim(root, "FOO", "")
	if err != nil || filepath.Base(p) != "FOO-3" {
		t.Fatalf("%q %v", p, err)
	}
}
