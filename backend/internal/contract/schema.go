// Package contract builds the machine-readable contract between the node and its clients: a JSON schema for every
// HTTP request and response body and every bus event payload, written to docs/contract/api.json by cmd/gendocs.
//
// Schemas are derived from the Go types by reflection, following encoding/json's rules (json tags, omitempty,
// embedded structs), so renaming a Go JSON field changes the contract. The dialect is a small subset of JSON Schema
// (2020-12): "type" (string, integer, number, boolean, array, object), "items", "properties", "required" (the keys
// that are always present: no omitempty), "additionalProperties" (Go maps), "enum" (the values a string field may take: its `enum:"a,b"` struct tag) and "$ref" to "#/$defs/<pkg>.<Type>". An
// empty schema ({}) accepts any value (interface{} and json.RawMessage). Pointers, slices and maps may be null.
package contract

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// Schema is one JSON schema node. Fields are emitted in a fixed order, so the generated file is stable.
type Schema struct {
	Ref                  string   `json:"$ref,omitempty"`
	Type                 string   `json:"type,omitempty"`
	Items                *Schema  `json:"items,omitempty"`
	Properties           *Props   `json:"properties,omitempty"`
	Required             []string `json:"required,omitempty"`
	AdditionalProperties *Schema  `json:"additionalProperties,omitempty"`
	Enum                 []string `json:"enum,omitempty"`
	Nullable             bool     `json:"-"`
}

// Props keeps object properties in encoding/json order (the Go field order), which is also the wire order.
type Props struct {
	Names []string
	Map   map[string]*Schema
}

// MarshalJSON writes the properties in their Go field order.
func (p *Props) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteString("{")
	for i, n := range p.Names {
		if i > 0 {
			b.WriteString(",")
		}
		k, _ := json.Marshal(n)
		v, err := json.Marshal(p.Map[n])
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteString(":")
		b.Write(v)
	}
	b.WriteString("}")
	return []byte(b.String()), nil
}

// Registry collects the named struct schemas ($defs) reached from the types it is asked about.
type Registry struct {
	Defs  map[string]*Schema
	names map[reflect.Type]string
	owner map[string]reflect.Type
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{Defs: map[string]*Schema{}, names: map[reflect.Type]string{}, owner: map[string]reflect.Type{}}
}

var (
	rawMessage    = reflect.TypeFor[json.RawMessage]()
	jsonMarshaler = reflect.TypeFor[json.Marshaler]()
	textMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
	pkgPathRE     = regexp.MustCompile(`[\w.\-]+(/[\w.\-]+)+\.`)
)

// Name is the $defs name of a named struct type: "<last package path element>.<Type>", with type arguments of a
// generic type shortened the same way ("core.Page[store.Message]").
func Name(t reflect.Type) string {
	pkg := t.PkgPath()
	if i := strings.LastIndex(pkg, "/"); i >= 0 {
		pkg = pkg[i+1:]
	}
	n := pkgPathRE.ReplaceAllStringFunc(t.Name(), func(s string) string {
		s = strings.TrimSuffix(s, ".")
		return s[strings.LastIndex(s, "/")+1:] + "."
	})
	if pkg == "" {
		return n
	}
	return pkg + "." + n
}

// Of returns the schema of the Go value v (nil gives the empty object schema {"type":"object"}).
func (r *Registry) Of(v any) *Schema {
	if v == nil {
		return &Schema{Type: "object"}
	}
	return r.typ(reflect.TypeOf(v))
}

// RefName returns the $defs name for v when it is a named struct (registering it), else "".
func (r *Registry) RefName(v any) string {
	s := r.Of(v)
	return strings.TrimPrefix(s.Ref, "#/$defs/")
}

func (r *Registry) typ(t reflect.Type) *Schema {
	if t == rawMessage {
		return &Schema{}
	}
	if t.Kind() == reflect.Pointer {
		s := r.typ(t.Elem())
		c := *s
		c.Nullable = true
		return &c
	}
	if t.Implements(jsonMarshaler) || reflect.PointerTo(t).Implements(jsonMarshaler) {
		return &Schema{} // custom wire form (e.g. time.Time): not described
	}
	if t.Implements(textMarshaler) || reflect.PointerTo(t).Implements(textMarshaler) {
		return &Schema{Type: "string"}
	}
	switch t.Kind() {
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return &Schema{Type: "integer"}
	case reflect.Float32, reflect.Float64:
		return &Schema{Type: "number"}
	case reflect.Interface:
		return &Schema{}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && t.Kind() == reflect.Slice {
			return &Schema{Type: "string"} // base64
		}
		return &Schema{Type: "array", Items: r.typ(t.Elem()), Nullable: t.Kind() == reflect.Slice}
	case reflect.Map:
		return &Schema{Type: "object", AdditionalProperties: r.typ(t.Elem()), Nullable: true}
	case reflect.Struct:
		if t.Name() == "" {
			return r.object(t)
		}
		return &Schema{Ref: "#/$defs/" + r.named(t)}
	}
	panic(fmt.Sprintf("contract: no JSON form for %v", t))
}

func (r *Registry) named(t reflect.Type) string {
	if n, ok := r.names[t]; ok {
		return n
	}
	n := Name(t)
	if o, ok := r.owner[n]; ok && o != t {
		panic(fmt.Sprintf("contract: two types are named %s (%s and %s)", n, o.PkgPath(), t.PkgPath()))
	}
	r.names[t], r.owner[n] = n, t
	r.Defs[n] = &Schema{} // placeholder: recursive types refer to it while it is built
	*r.Defs[n] = *r.object(t)
	return n
}

// field is one JSON key of a struct, after encoding/json's embedding rules.
type field struct {
	name     string
	typ      reflect.Type
	enum     []string // the `enum:"a,b"` tag of a string field
	optional bool
	depth    int
	tagged   bool
	index    int // order of appearance
}

func (r *Registry) object(t reflect.Type) *Schema {
	var fields []field
	var walk func(t reflect.Type, depth int, optional bool, seen map[reflect.Type]bool)
	walk = func(t reflect.Type, depth int, optional bool, seen map[reflect.Type]bool) {
		if seen[t] {
			return
		}
		seen[t] = true
		for i := range t.NumField() {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			ft := f.Type
			if f.Anonymous && name == "" {
				et := ft
				if et.Kind() == reflect.Pointer {
					et = et.Elem()
				}
				if et.Kind() == reflect.Struct {
					walk(et, depth+1, optional || ft.Kind() == reflect.Pointer, seen)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			omit := strings.Contains(","+opts+",", ",omitempty,") || strings.Contains(","+opts+",", ",omitzero,")
			if strings.Contains(","+opts+",", ",string,") {
				ft = reflect.TypeFor[string]()
			}
			var enum []string
			if e := f.Tag.Get("enum"); e != "" {
				if ft.Kind() != reflect.String {
					panic(fmt.Sprintf("contract: enum tag on non-string field %s.%s", t, f.Name))
				}
				enum = strings.Split(e, ",")
			}
			fields = append(fields, field{name: name, typ: ft, enum: enum, optional: optional || omit, depth: depth, tagged: tag != "" && name != "", index: len(fields)})
		}
	}
	walk(t, 0, false, map[reflect.Type]bool{})
	// encoding/json: the shallowest field wins; at equal depth a tagged one wins; still tied, the key is dropped
	byName := map[string][]field{}
	for _, f := range fields {
		byName[f.name] = append(byName[f.name], f)
	}
	var keep []field
	for _, fs := range byName {
		sort.SliceStable(fs, func(i, j int) bool {
			if fs[i].depth != fs[j].depth {
				return fs[i].depth < fs[j].depth
			}
			return fs[i].tagged && !fs[j].tagged
		})
		if len(fs) > 1 && fs[0].depth == fs[1].depth && fs[0].tagged == fs[1].tagged {
			continue
		}
		keep = append(keep, fs[0])
	}
	sort.Slice(keep, func(i, j int) bool { return keep[i].index < keep[j].index })
	s := &Schema{Type: "object", Properties: &Props{Map: map[string]*Schema{}}}
	for _, f := range keep {
		s.Properties.Names = append(s.Properties.Names, f.name)
		s.Properties.Map[f.name] = r.typ(f.typ)
		if f.enum != nil {
			es := *s.Properties.Map[f.name]
			es.Enum = f.enum
			s.Properties.Map[f.name] = &es
		}
		if !f.optional {
			s.Required = append(s.Required, f.name)
		}
	}
	return s
}
