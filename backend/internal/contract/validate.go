package contract

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// Validate checks the JSON encoding of v against s (resolving $refs in r): every key of an object must be a
// declared property, every required property must be present, and values must have the declared JSON type (and a listed value where the schema has an enum). null
// passes anywhere (Go pointers, slices and maps). It returns the problems found, nil when v conforms.
func (r *Registry) Validate(s *Schema, v any) []string {
	b, err := json.Marshal(v)
	if err != nil {
		return []string{err.Error()}
	}
	var doc any
	if err := json.Unmarshal(b, &doc); err != nil {
		return []string{err.Error()}
	}
	var out []string
	r.validate(s, doc, "$", &out)
	return out
}

func (r *Registry) validate(s *Schema, v any, path string, out *[]string) {
	if len(*out) > 20 || v == nil {
		return
	}
	if s.Ref != "" {
		d, ok := r.Defs[strings.TrimPrefix(s.Ref, "#/$defs/")]
		if !ok {
			*out = append(*out, path+": unknown "+s.Ref)
			return
		}
		s = d
	}
	bad := func(want string) { *out = append(*out, fmt.Sprintf("%s: want %s, got %T", path, want, v)) }
	switch s.Type {
	case "":
		return
	case "string":
		str, ok := v.(string)
		if !ok {
			bad("string")
		} else if len(s.Enum) > 0 && !slices.Contains(s.Enum, str) {
			*out = append(*out, fmt.Sprintf("%s: %q is not one of %s", path, str, strings.Join(s.Enum, ", ")))
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			bad("boolean")
		}
	case "number":
		if _, ok := v.(float64); !ok {
			bad("number")
		}
	case "integer":
		if f, ok := v.(float64); !ok || f != math.Trunc(f) {
			bad("integer")
		}
	case "array":
		a, ok := v.([]any)
		if !ok {
			bad("array")
			return
		}
		for i, e := range a {
			r.validate(s.Items, e, fmt.Sprintf("%s[%d]", path, i), out)
		}
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			bad("object")
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch {
			case s.Properties != nil:
				ps, ok := s.Properties.Map[k]
				if !ok {
					*out = append(*out, fmt.Sprintf("%s: key %q is not in the contract", path, k))
					continue
				}
				r.validate(ps, m[k], path+"."+k, out)
			case s.AdditionalProperties != nil:
				r.validate(s.AdditionalProperties, m[k], path+"."+k, out)
			}
		}
		for _, k := range s.Required {
			if _, ok := m[k]; !ok {
				*out = append(*out, fmt.Sprintf("%s: required key %q is missing", path, k))
			}
		}
	}
}
