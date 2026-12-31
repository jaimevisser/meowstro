package api

import (
	"net/http"
	"sync"
)

// observeIO, when set (by tests, before any request), sees every body bind decodes ("in", a pointer to the target)
// and every body writeJSON sends ("out") with the route pattern, so the e2e tests can check RouteIO against what
// the handlers really do. It is nil in the node.
var observeIO func(pattern, dir string, v any)

// observedWriters maps a ResponseWriter being served to its route pattern, while observeIO is set.
var observedWriters sync.Map

func observeOut(w http.ResponseWriter, v any) {
	if observeIO == nil {
		return
	}
	if p, ok := observedWriters.Load(w); ok {
		observeIO(p.(string), "out", v)
	}
}
