package api

import "testing"

// Every route has a routeIO entry (docs/contract/api.json describes it) and every entry is a route.
func TestRouteIOComplete(t *testing.T) {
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
