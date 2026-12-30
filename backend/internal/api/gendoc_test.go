package api

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/docgen"
)

func TestRoutesDocFresh(t *testing.T) {
	if err := docgen.Check("docs/api.md", "api-routes", RoutesDoc()); err != nil {
		t.Fatal(err)
	}
}
