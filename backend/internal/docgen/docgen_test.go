package docgen

import (
	"strings"
	"testing"
)

func TestSplice(t *testing.T) {
	doc := "intro\n" + Begin("x") + "\nold\n" + End + "\noutro\n"
	out, err := Splice(doc, "x", "new | row\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "intro\n"+Begin("x")+"\n<!-- Generated") || !strings.HasSuffix(out, "\n\nnew | row\n"+End+"\noutro\n") {
		t.Fatalf("unexpected splice:\n%s", out)
	}
	again, _ := Splice(out, "x", "new | row\n")
	if again != out {
		t.Fatal("splice is not idempotent")
	}
	if _, err := Splice("no markers", "x", ""); err == nil {
		t.Fatal("missing markers should fail")
	}
	if _, err := Splice(doc+doc, "x", ""); err == nil {
		t.Fatal("duplicate markers should fail")
	}
}

func TestTableEscapes(t *testing.T) {
	got := Table([]string{"a", "b"}, [][]string{{"x|y", "1\n2"}})
	want := "| a | b |\n|---|---|\n| x\\|y | 1 2 |\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
