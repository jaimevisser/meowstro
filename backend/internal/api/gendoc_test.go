package api

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/contract"
	"github.com/jaimevisser/meowstro/backend/internal/docgen"
)

func TestRoutesDocFresh(t *testing.T) {
	t.Parallel()
	if err := docgen.Check("docs/api.md", "api-routes", RoutesDoc()); err != nil {
		t.Fatal(err)
	}
}

func TestContractFresh(t *testing.T) {
	t.Parallel()
	if err := docgen.CheckFile(contract.File, ContractDoc()); err != nil {
		t.Fatal(err)
	}
}
