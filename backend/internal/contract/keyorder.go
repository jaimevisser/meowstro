package contract

import (
	"reflect"
	"strings"
)

// KeyOrderProblems returns the struct types among vs whose JSON keys are not in sorted order. The typed payloads
// and response bodies that replaced map literals keep this order, so their JSON stays byte-identical to the map's
// (encoding/json sorts map keys).
func KeyOrderProblems(vs ...any) []string {
	var out []string
	for _, v := range vs {
		t := reflect.TypeOf(v)
		prev := ""
		for i := range t.NumField() {
			name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			if name < prev {
				out = append(out, t.String()+": "+name+" after "+prev)
			}
			prev = name
		}
	}
	return out
}
