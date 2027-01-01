package api

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// localSettingRoutes are the settings routes that are `local` although their class would follow from
// store.SyncedSettingKeys, each with its reason (docs/design/mesh-one-workspace.md §4). Nothing else may be.
var localSettingRoutes = map[string]string{
	"PUT /api/v1/settings/primary-node": "primary_node_id syncs, but it decides which node the app and new cats start from: it is written on the node the user talks to and reaches the others through sync, never through a forward",
	"PUT /api/v1/settings/mesh":         "mesh.accept_v1 decides which peer signatures this node accepts: a mesh request must never be able to weaken that node's own verification, so it is edited only on the node itself",
}

// localRoutes are `local` by design (§4 class table): they describe the node you talk to, hand out its credentials
// or change its pairings.
var localRoutes = []string{
	"GET /api/v1/info", "GET /api/v1/pairing", "POST /api/v1/pairing/rotate", "GET /api/v1/nodes/{id}/credential",
	"POST /api/v1/nodes", "DELETE /api/v1/nodes/{id}", "GET /ws/events",
}

// settingsClass is the class a settings route must have: shared when every key it touches syncs, node when none
// does; a mix cannot be classified (split the route).
func settingsClass(keys, synced []string) (OwnerClass, error) {
	var in, out []string
	for _, k := range keys {
		if slices.Contains(synced, k) {
			in = append(in, k)
		} else {
			out = append(out, k)
		}
	}
	switch {
	case len(in) > 0 && len(out) > 0:
		return "", fmt.Errorf("mixes synced keys %v with node-local keys %v: split the route", in, out)
	case len(in) > 0:
		return OwnerShared, nil
	}
	return OwnerNode, nil
}

// Every route declares an ownership class with valid arguments, and the class of a settings route follows from the
// sync whitelist (docs/api.md "Ownership classes").
func TestEveryRouteDeclaresOwnership(t *testing.T) {
	t.Parallel()
	for p, io := range routeIO {
		o := io.Owner
		method, path, _ := strings.Cut(p, " ")
		if path == "" {
			path = method
		}
		read := method == "GET" || method == "HEAD"
		switch o.Class {
		case OwnerAgent, OwnerRead:
			if !slices.Contains(store.OwnerNodeKinds, o.Kind) {
				t.Errorf("%s: %s kind %q is not a store.OwnerNode kind %v", p, o.Class, o.Kind, store.OwnerNodeKinds)
			}
			if !strings.Contains(path, "{"+o.param()+"}") {
				t.Errorf("%s: %s names path wildcard {%s}, which the pattern does not have", p, o.Class, o.param())
			}
			if o.Class == OwnerRead && !read {
				t.Errorf("%s: ownerRead is for reads; a write is agent class", p)
			}
		case OwnerAgentBody:
			if read || io.In == nil || !hasStringField(io.In, o.Field) {
				t.Errorf("%s: agentBody needs a write whose request body (%T) has the string field %q", p, io.In, o.Field)
			}
		case OwnerSpawn:
			if read || io.In == nil || !hasStringField(io.In, "node_id") {
				t.Errorf("%s: spawn needs a write whose request body (%T) has the string field node_id", p, io.In)
			}
		case OwnerNode, OwnerShared, OwnerLocal, OwnerMesh:
			if o.Kind != "" || o.Param != "" || o.Field != "" {
				t.Errorf("%s: %s takes no arguments: %+v", p, o.Class, o)
			}
		default:
			t.Errorf("route %q declares no ownership class (Owner in internal/api/routes_contract.go)", p)
			continue
		}
		if isMesh := strings.HasPrefix(path, "/api/v1/mesh/"); isMesh != (o.Class == OwnerMesh) {
			t.Errorf("%s: mesh class is exactly the /api/v1/mesh/* routes, got %s", p, o.Class)
		}

		// settings routes: the class follows from the sync whitelist
		if strings.Contains(path, "/settings/") && len(io.Settings) == 0 {
			t.Errorf("%s: a settings route declares the setting keys it touches (Settings)", p)
		}
		if len(io.Settings) == 0 {
			if _, ok := localSettingRoutes[p]; ok {
				t.Errorf("%s: a local settings exception declares its setting keys", p)
			}
			continue
		}
		want, err := settingsClass(io.Settings, store.SyncedSettingKeys)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if _, ok := localSettingRoutes[p]; ok {
			want = OwnerLocal
		}
		if o.Class != want {
			t.Errorf("%s: settings %v make it %s, it declares %s (store.SyncedSettingKeys decides; local only with a reason in localSettingRoutes)", p, io.Settings, want, o.Class)
		}
	}
	for _, p := range localRoutes {
		if routeIO[p].Owner.Class != OwnerLocal {
			t.Errorf("%s must be local (docs/design/mesh-one-workspace.md §4), is %q", p, routeIO[p].Owner.Class)
		}
	}
	for _, r := range []string{"/mcp/", "/cat/secrets", "GET /healthz"} { // root routes: a cat's own node, or a probe
		if routeIO[r].Owner.Class != OwnerLocal {
			t.Errorf("%s must be local, is %q", r, routeIO[r].Owner.Class)
		}
	}
	// a key per thing ("prefix.*") never matches the whitelist, so no synced key may start with the prefix
	for p, io := range routeIO {
		for _, k := range io.Settings {
			if pre, ok := strings.CutSuffix(k, "*"); ok {
				for _, s := range store.SyncedSettingKeys {
					if strings.HasPrefix(s, pre) {
						t.Errorf("%s: %s covers the synced key %s: list the keys", p, k, s)
					}
				}
			}
		}
	}
}

// The derivation itself: adding a route's key to the whitelist moves it to shared, a mix fails.
func TestSettingsClassFromWhitelist(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		keys, synced []string
		want         OwnerClass
		fail         bool
	}{
		{[]string{"keep_awake"}, []string{"general_context"}, OwnerNode, false},
		{[]string{"keep_awake"}, []string{"general_context", "keep_awake"}, OwnerShared, false},
		{[]string{"a", "b"}, []string{"a"}, "", true},
	} {
		got, err := settingsClass(c.keys, c.synced)
		if got != c.want || (err != nil) != c.fail {
			t.Errorf("settingsClass(%v, %v) = %q, %v", c.keys, c.synced, got, err)
		}
	}
}

// Every class is in use (the docs/api.md class table lists these).
func TestOwnershipClassesInUse(t *testing.T) {
	t.Parallel()
	seen := map[OwnerClass]bool{}
	for _, io := range routeIO {
		seen[io.Owner.Class] = true
	}
	var got []string
	for c := range seen {
		got = append(got, string(c))
	}
	sort.Strings(got)
	want := []string{"agent", "agentBody", "local", "mesh", "node", "ownerRead", "shared", "spawn"}
	if !slices.Equal(got, want) {
		t.Errorf("classes in use %v, want %v", got, want)
	}
}

func hasStringField(v any, name string) bool {
	t := reflect.TypeOf(v)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	for i := range t.NumField() {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == name && f.Type.Kind() == reflect.String {
			return true
		}
	}
	return false
}
