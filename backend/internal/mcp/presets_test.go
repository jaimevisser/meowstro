package mcp

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// A preset naming a toy that does not exist would be silently granted nothing, so every name must be a real toy.
func TestKittenPresetToysExist(t *testing.T) {
	known := map[string]bool{}
	for _, toy := range toyCatalog() {
		known[toy.Name] = true
	}
	for _, p := range core.KittenPresets {
		for _, n := range p.Toys {
			if !known[n] {
				t.Errorf("preset %s names unknown toy %q", p.Name, n)
			}
		}
	}
}
