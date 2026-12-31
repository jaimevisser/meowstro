package api

import (
	"fmt"
	"reflect"
	"sort"
	"sync"
)

var (
	ioMu       sync.Mutex
	ioProblems = map[string]bool{}
)

// CheckIO makes every bind and writeJSON compare its body's Go type with the route's routeIO entry (tests only;
// call before any request). IOProblems reports the mismatches seen.
func CheckIO() {
	observeIO = func(pattern, dir string, v any) {
		io, ok := routeIO[pattern]
		t := reflect.TypeOf(v)
		var want []any
		if dir == "in" {
			t = t.Elem()
			want = []any{io.In}
		} else {
			want = []any{io.Out, io.Alt, errorResponse{}, replicaErrorResponse{}}
		}
		for _, w := range want {
			if ok && w != nil && reflect.TypeOf(w) == t {
				return
			}
		}
		ioMu.Lock()
		ioProblems[fmt.Sprintf("%s: %s body is %v; routeIO declares In %T, Out %T, Alt %T", pattern, dir, t, io.In, io.Out, io.Alt)] = true
		ioMu.Unlock()
	}
}

// IOProblems lists the bodies that did not match routeIO, sorted.
func IOProblems() []string {
	ioMu.Lock()
	defer ioMu.Unlock()
	var out []string
	for p := range ioProblems {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
