package provider

import (
	"os"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/testenv"
)

// TestMain drops a cat's git env (hooksPath override, trailer, wrapper on PATH) so tests pass inside a cat too.
func TestMain(m *testing.M) {
	testenv.Clean()
	os.Exit(m.Run())
}
