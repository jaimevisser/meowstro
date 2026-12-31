package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/docgen"
	"github.com/jaimevisser/meowstro/backend/internal/events"
)

// Every Bus.Publish in the backend (tests included) names an event type of the catalog, with a typed payload: not nil and not a map
// literal (a map's keys are invisible to the contract). The payload's Go type is checked at runtime by the api e2e
// tests (events.OnPublish + CheckPayload).
func TestPublishCallsAreInContract(t *testing.T) {
	root, err := docgen.Root()
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	fset := token.NewFileSet()
	n := 0
	err = filepath.WalkDir(filepath.Join(root, "backend"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "/internal/contract/events_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(x ast.Node) bool {
			call, ok := x.(*ast.CallExpr)
			if !ok || len(call.Args) != 4 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Publish" {
				return true
			}
			if inner, ok := sel.X.(*ast.SelectorExpr); !ok || inner.Sel.Name != "Bus" {
				return true
			}
			n++
			at := fset.Position(call.Pos())
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Errorf("%s: the event type must be a string literal", at)
				return true
			}
			typ, _ := strconv.Unquote(lit.Value)
			used[typ] = true
			if _, ok := EventByType(typ); !ok {
				t.Errorf("%s: event %q is not in the contract; add it to Events in internal/contract/events.go", at, typ)
			}
			switch p := call.Args[3].(type) {
			case *ast.Ident:
				if p.Name == "nil" {
					t.Errorf("%s: %s: use the event's empty payload struct, not nil", at, typ)
				}
			case *ast.CompositeLit:
				if _, isMap := p.Type.(*ast.MapType); isMap {
					t.Errorf("%s: %s: a map payload is invisible to the contract; use a struct from internal/events", at, typ)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 100 {
		t.Fatalf("found only %d Publish calls; the scan is broken", n)
	}
	var unused []string
	for _, e := range Events {
		if !used[e.Type] {
			unused = append(unused, e.Type)
		}
	}
	sort.Strings(unused)
	if len(unused) > 0 {
		t.Errorf("events in the contract that nothing publishes (remove them): %v", unused)
	}
}

func TestCheckPayload(t *testing.T) {
	if err := CheckPayload("agent.updated", Events[2].Payloads[1]); err != nil {
		t.Error(err)
	}
	if err := CheckPayload("agent.updated", map[string]any{}); err == nil {
		t.Error("a map payload passed")
	}
	if err := CheckPayload("no.such", nil); err == nil {
		t.Error("an unknown type passed")
	}
}

// The payload structs of internal/events replaced map literals: their keys stay sorted (see KeyOrderProblems).
func TestEventPayloadKeysSorted(t *testing.T) {
	var structs []any
	for _, e := range Events {
		for _, p := range e.Payloads {
			if reflect.TypeOf(p).PkgPath() == reflect.TypeFor[events.Ref]().PkgPath() {
				structs = append(structs, p)
			}
		}
	}
	if len(structs) < 15 {
		t.Fatalf("only %d payload structs", len(structs))
	}
	for _, p := range KeyOrderProblems(structs...) {
		t.Error(p)
	}
}
