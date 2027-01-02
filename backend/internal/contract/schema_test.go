package contract

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestEnumTag(t *testing.T) {
	type row struct {
		State string `json:"state" enum:"on,off"`
	}
	r := NewRegistry()
	s := r.typ(reflect.TypeFor[row]())
	b, _ := json.Marshal(r.Defs)
	if !strings.Contains(string(b), `"state":{"type":"string","enum":["on","off"]}`) {
		t.Fatalf("enum not in schema: %s", b)
	}
	if p := r.Validate(s, row{State: "on"}); p != nil {
		t.Fatalf("listed value refused: %v", p)
	}
	if p := r.Validate(s, row{State: "dim"}); len(p) != 1 || !strings.Contains(p[0], `"dim" is not one of on, off`) {
		t.Fatalf("unlisted value: %v", p)
	}
}
