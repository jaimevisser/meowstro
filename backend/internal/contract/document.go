package contract

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/docgen"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// File is the repo path of the generated contract.
const File = "docs/contract/api.json"

// RawFields names the Go type behind a field that is raw JSON (json.RawMessage) in its struct, so clients can
// check their model of it too. A raw field not listed here is opaque in the contract.
var RawFields = map[string]any{
	"store.Node.capabilities": core.NodeCaps{},
	"store.Event.payload":     "one of the event's payload schemas (events)",
}

// Route is one HTTP route with its JSON bodies. In and Out are zero values of the Go types bind decodes and
// writeJSON sends, Alt a second response some query answers; nil means no JSON body (or, with a Note, a body the
// contract does not describe).
type Route struct {
	Method, Path, File string
	In, Out, Alt       any
	Note               string
	// Owner is the route's ownership class (api.Owner: class plus its arguments), written as is.
	Owner any
	// Settings are the setting keys a settings route reads or writes.
	Settings []string
}

type docEvent struct {
	Type      string    `json:"type"`
	Doc       string    `json:"doc"`
	Transient bool      `json:"transient,omitempty"`
	Payload   []*Schema `json:"payload"`
}

type docRoute struct {
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	File     string   `json:"file"`
	Request  *Schema  `json:"request,omitempty"`
	Response *Schema  `json:"response,omitempty"`
	Alt      *Schema  `json:"alt_response,omitempty"`
	Note     string   `json:"note,omitempty"`
	Owner    any      `json:"owner,omitempty"`
	Settings []string `json:"settings,omitempty"`
}

type document struct {
	Comment  string             `json:"$comment"`
	Schema   string             `json:"$schema"`
	Envelope *Schema            `json:"envelope"`
	Error    *Schema            `json:"error"`
	Replica  *Schema            `json:"replica_error"`
	Raw      map[string]any     `json:"raw_fields"`
	Events   []docEvent         `json:"events"`
	Routes   []docRoute         `json:"routes"`
	Defs     map[string]*Schema `json:"$defs"`
}

// Document renders docs/contract/api.json: the WS event envelope, the error body and the 409 replica body (a
// request another node owns), every event type with its payload schemas, every route with its request and response
// schemas and its ownership class, and the named schemas they refer to.
func Document(routes []Route, errorBody, replicaBody any) []byte {
	r := NewRegistry()
	d := document{
		Comment:  "Generated from the Go types by `" + docgen.Command + "`: edit the code, not this file. Dialect: internal/contract/schema.go.",
		Schema:   "https://json-schema.org/draft/2020-12/schema",
		Envelope: r.Of(store.Event{}),
		Error:    r.Of(errorBody),
		Replica:  r.Of(replicaBody),
		Raw:      map[string]any{},
		Defs:     r.Defs,
	}
	for k, v := range RawFields {
		if s, ok := v.(string); ok {
			d.Raw[k] = map[string]string{"$comment": s}
			continue
		}
		d.Raw[k] = r.Of(v)
	}
	for _, e := range Events {
		de := docEvent{Type: e.Type, Doc: e.Doc, Transient: events.Transient(e.Type)}
		for _, p := range e.Payloads {
			de.Payload = append(de.Payload, r.Of(p))
		}
		d.Events = append(d.Events, de)
	}
	sort.SliceStable(routes, func(i, j int) bool {
		if routes[i].Path != routes[j].Path {
			return routes[i].Path < routes[j].Path
		}
		return routes[i].Method < routes[j].Method
	})
	for _, rt := range routes {
		dr := docRoute{Method: rt.Method, Path: rt.Path, File: rt.File, Note: rt.Note, Owner: rt.Owner, Settings: rt.Settings}
		if rt.In != nil {
			dr.Request = r.Of(rt.In)
		}
		if rt.Out != nil {
			dr.Response = r.Of(rt.Out)
		}
		if rt.Alt != nil {
			dr.Alt = r.Of(rt.Alt)
		}
		d.Routes = append(d.Routes, dr)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(d); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// SameType says whether v has the Go type of want (the declared In or Out of a route), for the e2e check.
func SameType(want, v any) bool { return reflect.TypeOf(want) == reflect.TypeOf(v) }

// TypeName is a short readable name of v's type, for messages.
func TypeName(v any) string {
	if v == nil {
		return "nil"
	}
	return strings.ReplaceAll(reflect.TypeOf(v).String(), "github.com/jaimevisser/meowstro/backend/internal/", "")
}
