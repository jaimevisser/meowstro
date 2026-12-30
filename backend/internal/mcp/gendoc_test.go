package mcp

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/docgen"
)

func TestToolsDocFresh(t *testing.T) {
	if err := docgen.Check("docs/mcp-tools.md", "mcp-tools", ToolsDoc()); err != nil {
		t.Fatal(err)
	}
}
