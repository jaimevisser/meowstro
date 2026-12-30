package mcp

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/tools_list.golden")

// goldenToolList renders what cats see: the tools/list payload per agent kind, byte for byte, plus the flags
// tools/list does not show (hidden aliases, purrvisor-only), in registry order.
func goldenToolList() ([]byte, error) {
	s := &Server{tools: allTools()}
	var buf bytes.Buffer
	for _, kind := range []string{"agent", "purrvisor"} {
		b, err := json.Marshal(map[string]any{"tools": toolEntries(s.Tools(kind))})
		if err != nil {
			return nil, err
		}
		var ind bytes.Buffer
		if err := json.Indent(&ind, b, "", "  "); err != nil {
			return nil, err
		}
		fmt.Fprintf(&buf, "== tools/list kind=%s\n%s\n", kind, ind.Bytes())
	}
	buf.WriteString("== registry (name purrvisor_only hidden schema)\n")
	for _, t := range allTools() {
		fmt.Fprintf(&buf, "%s %v %v %s\n", t.Name, t.PurrvisorOnly, t.Hidden, t.Schema)
	}
	return buf.Bytes(), nil
}

// The tools/list output is part of every cat's context: moving tool definitions around must not change it.
// After an intended change: go test ./internal/mcp -run TestToolListGolden -update
func TestToolListGolden(t *testing.T) {
	got, err := goldenToolList()
	if err != nil {
		t.Fatal(err)
	}
	const path = "testdata/tools_list.golden"
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("tools/list changed; if intended run: go test ./internal/mcp -run TestToolListGolden -update")
	}
}
