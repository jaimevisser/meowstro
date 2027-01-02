package store

import (
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/docgen"
)

func TestSchemaDocFresh(t *testing.T) {
	t.Parallel()
	body, err := SchemaDoc()
	if err != nil {
		t.Fatal(err)
	}
	if err := docgen.Check("docs/data-model.md", "data-model-tables", body); err != nil {
		t.Fatal(err)
	}
}

func TestSyncDocFresh(t *testing.T) {
	t.Parallel()
	if err := docgen.Check("docs/sync.md", "sync-tables", SyncDoc()); err != nil {
		t.Fatal(err)
	}
}
