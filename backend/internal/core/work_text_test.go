package core

import (
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The dispatch prompt carries the brief exactly as stored: indentation and the trailing newline are kept.
func TestWorkDispatchTextKeepsBriefExactly(t *testing.T) {
	t.Parallel()
	text := "\tfunc f() {\n\t\treturn\n\t}\n"
	got := workDispatchText(store.WorkItem{ID: "W1", Intent: "do", Text: text}, "", "", "")
	if !strings.Contains(got, "intent: do).\n\n"+text+"\n\n") {
		t.Fatalf("brief altered in the dispatch: %q", got)
	}
}
