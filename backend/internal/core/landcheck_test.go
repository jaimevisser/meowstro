package core

import "testing"

func TestChooseCheck(t *testing.T) {
	t.Parallel()
	const full, fe, be, docs = "scripts/gate.sh", "scripts/gate.sh frontend", "scripts/gate.sh backend", "scripts/gate.sh docs"
	for _, c := range []struct {
		name  string
		paths []string
		want  string
	}{
		{"frontend only", []string{"frontend/lib/a.dart"}, fe},
		{"frontend plus docs", []string{"frontend/lib/a.dart", "docs/ui/storyboard.md", "AGENTS.md"}, fe},
		{"backend only", []string{"backend/internal/core/x.go"}, be},
		{"backend plus docs", []string{"backend/x.go", "docs/api.md"}, be},
		{"docs only", []string{"docs/roadmap.md"}, docs},
		{"root markdown only", []string{"AGENTS.md"}, docs},
		{"generated docs only", []string{"docs/api.md", "docs/mcp-tools.md"}, docs},
		{"both sides", []string{"frontend/a.dart", "backend/a.go"}, full},
		{"contract json", []string{"docs/contract/api.json"}, full},
		{"contract json with frontend", []string{"frontend/a.dart", "docs/contract/api.json"}, full},
		{"scripts", []string{"scripts/gate.sh"}, full},
		{"frontend plus scripts", []string{"frontend/a.dart", "scripts/x.sh"}, full},
		{"other root file", []string{"Makefile"}, full},
		{"no paths", nil, full},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, reason := chooseCheck(c.paths)
			if got != c.want || reason == "" {
				t.Fatalf("chooseCheck(%v) = %q, %q; want %q with a reason", c.paths, got, reason, c.want)
			}
		})
	}
}
