package vault

import "testing"

func TestRedactorSplitAndShort(t *testing.T) {
	r := newMasker([]secret{{"A_KEY", "supersecret-1234"}, {"S_KEY", "short"}}).Stream()
	var out string
	for _, c := range []string{"x supersec", "ret-12", "34 y super", "secret-nope\n", "short ", "tail supers"} {
		out += string(r.Push([]byte(c)))
	}
	r.Final()
	out += string(r.Push(nil))
	want := "x ‹secret:A_KEY› y supersecret-nope\nshort tail supers"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
	if newMasker([]secret{{"S", "abc"}}) != nil {
		t.Fatal("values shorter than 8 are not redacted")
	}
}
