package core

import "testing"

func TestRedactorSplitAndShort(t *testing.T) {
	r := newRedactor([]vaultSecret{{"A_KEY", "supersecret-1234"}, {"S_KEY", "short"}})
	var out string
	for _, c := range []string{"x supersec", "ret-12", "34 y super", "secret-nope\n", "short ", "tail supers"} {
		out += string(r.Push([]byte(c)))
	}
	r.final = true
	out += string(r.Push(nil))
	want := "x ‹secret:A_KEY› y supersecret-nope\nshort tail supers"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
	if newRedactor([]vaultSecret{{"S", "abc"}}) != nil {
		t.Fatal("values shorter than 8 are not redacted")
	}
}
