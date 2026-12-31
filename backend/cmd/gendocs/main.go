// Command gendocs rewrites the generated sections of the reference docs from the code (see internal/docgen):
//
//	cd backend && go run ./cmd/gendocs
//
// It also writes the whole of docs/contract/api.json (internal/contract, api.ContractDoc).
// Each section has a staleness test in the package that owns its data, so a stale doc fails the gate.
package main

import (
	"fmt"
	"os"

	"github.com/jaimevisser/meowstro/backend/internal/api"
	"github.com/jaimevisser/meowstro/backend/internal/contract"
	"github.com/jaimevisser/meowstro/backend/internal/docgen"
	"github.com/jaimevisser/meowstro/backend/internal/mcp"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func main() {
	schema, err := store.SchemaDoc()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gendocs: schema:", err)
		os.Exit(1)
	}
	sections := []struct{ file, name, body string }{
		{"docs/mcp-tools.md", "mcp-tools", mcp.ToolsDoc()},
		{"docs/api.md", "api-routes", api.RoutesDoc()},
		{"docs/data-model.md", "data-model-tables", schema},
		{"docs/sync.md", "sync-tables", store.SyncDoc()},
	}
	for _, s := range sections {
		changed, err := docgen.Write(s.file, s.name, s.body)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gendocs:", err)
			os.Exit(1)
		}
		state := "up to date"
		if changed {
			state = "updated"
		}
		fmt.Printf("%s [%s]: %s\n", s.file, s.name, state)
	}
	changed, err := docgen.WriteFile(contract.File, api.ContractDoc())
	if err != nil {
		fmt.Fprintln(os.Stderr, "gendocs:", err)
		os.Exit(1)
	}
	state := "up to date"
	if changed {
		state = "updated"
	}
	fmt.Printf("%s: %s\n", contract.File, state)
}
