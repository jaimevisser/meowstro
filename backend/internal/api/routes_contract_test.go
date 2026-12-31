package api

import (
	"reflect"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/contract"
	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// Every route has a routeIO entry (docs/contract/api.json describes it) and every entry is a route.
func TestRouteIOComplete(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, r := range Routes() {
		seen[r.Pattern] = true
		if _, ok := routeIO[r.Pattern]; !ok {
			t.Errorf("route %q has no routeIO entry (internal/api/routes_contract.go)", r.Pattern)
		}
	}
	for p, io := range routeIO {
		if !seen[p] {
			t.Errorf("routeIO entry %q is not a route", p)
		}
		if io.In == nil && io.Out == nil && io.Note == "" {
			t.Errorf("routeIO %q: no body declared; say why in Note", p)
		}
	}
}

// The response structs that replaced map literals keep their JSON keys sorted, so the wire bytes stay what the map
// produced (contract.KeyOrderProblems).
func TestResponseKeysSorted(t *testing.T) {
	t.Parallel()
	vs := []any{errorDetail{}, replicaError{}, core.SyncStatusView{}, core.TaskSlots{}, core.WorkerAdvert{}}
	for _, io := range routeIO {
		for _, v := range []any{io.Out, io.Alt} {
			if v != nil && reflect.TypeOf(v).Kind() == reflect.Struct && reflect.TypeOf(v).PkgPath() == reflect.TypeFor[okResponse]().PkgPath() && reflect.TypeOf(v) != reflect.TypeFor[toolStatsResponse]() {
				vs = append(vs, v)
			}
		}
	}
	for _, p := range contract.KeyOrderProblems(vs...) {
		t.Error(p)
	}
}
