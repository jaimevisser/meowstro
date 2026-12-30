package mcp

import (
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/docgen"
)

// ToolsDoc renders the generated tool table of docs/mcp-tools.md (section "mcp-tools") from the registry, in
// tools/list order. Scope A = every cat, P = Purrvisors only; hidden tools are callable but not in tools/list.
func ToolsDoc() string {
	var rows [][]string
	for _, t := range allTools() {
		scope := "A"
		if t.PurrvisorOnly {
			scope = "P"
		}
		desc, _, _ := strings.Cut(strings.TrimSpace(t.Description), "\n")
		if t.Hidden {
			desc = "(hidden) " + desc
		}
		rows = append(rows, []string{docgen.Code(t.Name), scope, t.Area, desc})
	}
	return docgen.Table([]string{"Tool", "Scope", "Area", "Description"}, rows)
}
