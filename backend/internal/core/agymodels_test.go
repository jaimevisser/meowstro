package core

import "testing"

func TestParseAgyModels(t *testing.T) {
	out := "Available models:\n\nMODEL\n  gemini-4-hydrogen-medium (default)\n- gemini-3.6-flash-high   Fast, high effort\n* gemini-3.6-flash-low\ngemini-3.6-flash-low\n"
	got := ParseAgyModels(out)
	want := []string{"gemini-4-hydrogen-medium", "gemini-3.6-flash-high", "gemini-3.6-flash-low"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if got[i].ID != w {
			t.Fatalf("got %+v", got)
		}
	}
}
