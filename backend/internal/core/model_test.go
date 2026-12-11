package core

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestEffectiveModel(t *testing.T) {
	mk := func(s string) store.Agent { return store.Agent{Settings: []byte(s)} }
	if got := effectiveModel(mk(`{"model":"sonnet","context_size":"1m"}`)); got != "sonnet[1m]" {
		t.Fatal(got)
	}
	if got := effectiveModel(mk(`{"model":"sonnet"}`)); got != "sonnet" {
		t.Fatal(got)
	}
	if got := effectiveModel(mk(`{"context_size":"1m"}`)); got != "" {
		t.Fatal(got)
	}
}
