package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestToybox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var cat struct {
		Toys []struct {
			Name   string
			Locked bool
		}
		Defaults map[string][]string
	}
	e.must("GET", "/toys", nil, &cat)
	found := map[string]bool{}
	for _, x := range cat.Toys {
		found[x.Name] = x.Locked
	}
	if _, ok := found["builtin_shell"]; !ok {
		t.Fatalf("built-in toys missing: %+v", found)
	}
	if _, ok := found["terminal_send"]; !ok || !found["ask_user"] {
		t.Fatalf("catalog %+v", found)
	}
	if _, hidden := found["approve"]; hidden {
		t.Fatal("internal tool listed")
	}
	// kittens lose terminal_send by default (locked toys cannot be turned off)
	e.must("PUT", "/toys/defaults", map[string]any{"kind": "agent", "disabled": []string{"terminal_send", "ask_user"}}, nil)
	e.must("GET", "/toys", nil, &cat)
	if len(cat.Defaults["agent"]) != 1 || cat.Defaults["agent"][0] != "terminal_send" {
		t.Fatalf("defaults %+v", cat.Defaults)
	}
	var a, b store.Agent
	e.must("POST", "/agents", map[string]any{"name": "A", "account_id": acc.ID}, &a)
	e.must("POST", "/agents", map[string]any{"name": "B", "account_id": acc.ID, "settings": map[string]any{"disabled_toys": []string{}}}, &b)
	for _, id := range []string{a.ID, b.ID} {
		id := id
		eventually(t, "idle", func() bool { var x store.Agent; e.must("GET", "/agents/"+id, nil, &x); return x.Status == "idle" })
		e.must("POST", "/agents/"+id+"/messages", map[string]string{"text": `tool terminal_send {"text":"echo x"}`}, nil)
	}
	eventually(t, "default applies", func() bool { return strings.Contains(e.transcript(a.ID), "Toybox") })
	eventually(t, "per-agent override wins", func() bool { return strings.Contains(e.transcript(b.ID), "attach a project first") })
}

func TestSpawnWithEnabledToys(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	// the user switched terminal_send off for kittens: a Purrvisor cannot grant it
	e.must("PUT", "/toys/defaults", map[string]any{"kind": "agent", "disabled": []string{"terminal_send"}}, nil)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say a\"}\n" + // no enabled_toys
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say b\",\"enabled_toys\":[\"terminal_send\"]}\n" + // not offered to kittens
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say c\",\"enabled_toys\":[\"nope\"]}\n" + // unknown
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say d\",\"effort\":\"max\",\"enabled_toys\":[]}\n" + // fake has no effort levels
			"tool list_toys {}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say ok\",\"name\":\"Kid\",\"notify_on\":\"none\",\"enabled_toys\":[\"terminal_read\",\"canvas_add\"]}"}, &pv)
	eventually(t, "all spawn attempts answered", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "enabled_toys or preset is required") && strings.Contains(tr, "not available for kittens: terminal_send") &&
			strings.Contains(tr, "not available for kittens: nope") && strings.Contains(tr, "effort is not supported") &&
			strings.Contains(tr, "always_on") && strings.Contains(tr, "agent_id")
	})
	if tr := e.transcript(pv.ID); strings.Contains(tr, `"name": "terminal_send"`) {
		t.Fatalf("list_toys offered a toy the user disabled for kittens:\n%s", tr)
	}
	var kids []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &kids)
	if len(kids) != 1 || kids[0].Name != "Kid" {
		t.Fatalf("only the valid spawn should have created a kitten: %+v", kids)
	}
	var set struct {
		Enabled  []string `json:"enabled_toys"`
		NotifyOn string   `json:"notify_on"`
	}
	json.Unmarshal(kids[0].Settings, &set)
	if strings.Join(set.Enabled, ",") != "canvas_add,terminal_read" || set.NotifyOn != "none" {
		t.Fatalf("kitten settings %s", kids[0].Settings)
	}
	// the allow-list is enforced: a listed toy works, an unlisted one is hidden and rejected, locked ones stay on
	eventually(t, "kid idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kids[0].ID, nil, &a)
		return a.Status == "idle"
	})
	e.must("POST", "/agents/"+kids[0].ID+"/messages", map[string]string{"text": "tool task_list {}\ntool whoami {}"}, nil)
	eventually(t, "unlisted toy rejected, whoami still works", func() bool {
		tr := e.transcript(kids[0].ID)
		return strings.Contains(tr, "Toybox") && strings.Contains(tr, "can_add_projects")
	})
}

func TestMcpServers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	pw := map[string]any{"type": "stdio", "command": "npx", "args": []string{"@playwright/mcp@latest"}, "env": map[string]string{"TOKEN": "s3cret"}}
	var v map[string]any
	e.must("PUT", "/mcp-servers/playwright", pw, &v)
	if v["env"].(map[string]any)["TOKEN"] != "********" {
		t.Fatalf("PUT must mask: %v", v)
	}
	var list []map[string]any
	e.must("GET", "/mcp-servers", nil, &list)
	if len(list) != 1 || list[0]["env"].(map[string]any)["TOKEN"] != "********" {
		t.Fatalf("list %v", list)
	}
	e.must("GET", "/mcp-servers/playwright?reveal=true", nil, &v)
	if v["env"].(map[string]any)["TOKEN"] != "s3cret" {
		t.Fatalf("reveal %v", v)
	}
	// resubmitting the masked value keeps the secret
	pw["env"] = map[string]string{"TOKEN": "********", "NEW": "x"}
	e.must("PUT", "/mcp-servers/playwright", pw, nil)
	e.must("GET", "/mcp-servers/playwright?reveal=true", nil, &v)
	if env := v["env"].(map[string]any); env["TOKEN"] != "s3cret" || env["NEW"] != "x" {
		t.Fatalf("masked resubmit %v", v)
	}
	// validation
	for name, body := range map[string]map[string]any{
		"meowstro": {"type": "stdio", "command": "x"},
		"Bad Name": {"type": "stdio", "command": "x"},
		"nocmd":    {"type": "stdio"},
		"badurl":   {"type": "http", "url": "ftp://x"},
		"mixed":    {"type": "http", "url": "http://x", "command": "y"},
		"badtype":  {"type": "ws"},
	} {
		if c := e.do("PUT", "/mcp-servers/"+strings.ReplaceAll(name, " ", "%20"), body, nil); c != 400 {
			t.Errorf("%s: want 400, got %d", name, c)
		}
	}
	e.must("PUT", "/mcp-servers/web", map[string]any{"type": "http", "url": "https://h/mcp", "headers": map[string]string{"Authorization": "Bearer z"}}, nil)

	// per-cat enablement is validated and counted
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var a store.Agent
	if c := e.do("POST", "/agents", map[string]any{"name": "A", "account_id": acc.ID, "settings": map[string]any{"mcp_servers": []string{"nope"}}}, nil); c != 400 {
		t.Fatalf("unknown server at spawn: %d", c)
	}
	e.must("POST", "/agents", map[string]any{"name": "A", "account_id": acc.ID, "settings": map[string]any{"mcp_servers": []string{"playwright"}}}, &a)
	if c := e.do("PATCH", "/agents/"+a.ID, map[string]any{"settings": map[string]any{"mcp_servers": []string{"zzz"}}}, nil); c != 400 {
		t.Fatalf("unknown server at patch: %d", c)
	}
	if c := e.do("PATCH", "/projects/"+proj.ID, map[string]any{"settings": map[string]any{"mcp_servers": []string{"zzz"}}}, nil); c != 400 {
		t.Fatalf("unknown server on project: %d", c)
	}
	e.must("PATCH", "/projects/"+proj.ID, map[string]any{"settings": map[string]any{"mcp_servers": []string{"web"}}}, nil)
	e.must("GET", "/mcp-servers/playwright", nil, &v)
	if v["used_by"].(float64) != 1 {
		t.Fatalf("used_by %v", v)
	}
	// deleting removes the name from cats and projects
	if c := e.do("DELETE", "/mcp-servers/playwright", nil, nil); c != 204 {
		t.Fatalf("delete %d", c)
	}
	if c := e.do("DELETE", "/mcp-servers/playwright", nil, nil); c != 404 {
		t.Fatalf("delete again %d", c)
	}
	e.must("GET", "/agents/"+a.ID, nil, &a)
	if strings.Contains(string(a.Settings), "playwright") {
		t.Fatalf("settings still list it: %s", a.Settings)
	}

	// a Purrvisor can enable but not define; unknown names are refused
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say a\",\"enabled_toys\":[],\"mcp_servers\":[\"nope\"]}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say b\",\"name\":\"Kid\",\"notify_on\":\"none\",\"enabled_toys\":[],\"mcp_servers\":[\"web\"]}"}, &pv)
	eventually(t, "spawn answered", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "unknown MCP server(s): nope") && strings.Contains(tr, "agent_id")
	})
	var all []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &all)
	found := false
	for _, x := range all {
		if x.Name == "Kid" && strings.Contains(string(x.Settings), `"mcp_servers":["web"]`) {
			found = true
		}
	}
	if !found {
		t.Fatal("kitten has no mcp_servers setting")
	}
}

func TestMcpServersChangedEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	evs, unsub := e.m.Bus.Subscribe()
	defer unsub()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	e.must("PUT", "/mcp-servers/web", map[string]any{"type": "http", "url": "https://h/mcp"}, nil)
	var a store.Agent
	e.must("POST", "/agents", map[string]any{"name": "A", "account_id": acc.ID, "settings": map[string]any{"mcp_servers": []string{"web"}}}, &a)
	want := func(typ string, check func(store.Event) bool) {
		t.Helper()
		deadline := time.After(waitLimit)
		for {
			select {
			case ev := <-evs:
				if ev.Type == typ && check(ev) {
					return
				}
			case <-deadline:
				t.Fatalf("no %s event", typ)
			}
		}
	}
	want("mcp_servers.changed", func(ev store.Event) bool {
		return strings.Contains(string(ev.Payload), `"name":"web"`) && !strings.Contains(string(ev.Payload), "deleted")
	})
	if c := e.do("DELETE", "/mcp-servers/web", nil, nil); c != 204 {
		t.Fatalf("delete %d", c)
	}
	want("agent.updated", func(ev store.Event) bool { return ev.AgentID == a.ID && !strings.Contains(string(ev.Payload), "web") })
	want("mcp_servers.changed", func(ev store.Event) bool { return strings.Contains(string(ev.Payload), `"deleted":true`) })
}

func TestMcpServersMultiProjectUnion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	for _, n := range []string{"playwright", "web", "other"} {
		e.must("PUT", "/mcp-servers/"+n, map[string]any{"type": "http", "url": "https://h/" + n}, nil)
	}
	var p1, p2 store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &p1)
	e.must("POST", "/projects", map[string]any{"name": "p2"}, &p2)
	e.must("PATCH", "/projects/"+p1.ID, map[string]any{"settings": map[string]any{"mcp_servers": []string{"playwright"}}}, nil)
	e.must("PATCH", "/projects/"+p2.ID, map[string]any{"settings": map[string]any{"mcp_servers": []string{"playwright", "web"}}}, nil)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Muffin", "project_ids": []string{p1.ID, p2.ID}, "account_id": acc.ID}, &pv)
	used := func(n string) float64 {
		var v map[string]any
		e.must("GET", "/mcp-servers/"+n, nil, &v)
		return v["used_by"].(float64)
	}
	if used("playwright") != 1 || used("web") != 1 || used("other") != 0 {
		t.Fatalf("union not inherited: playwright=%v web=%v other=%v", used("playwright"), used("web"), used("other"))
	}
	if names := e.m.AgentMcpNames(context.Background(), mustAgent(t, e, pv.ID)); strings.Join(names, ",") != "playwright,web" {
		t.Fatalf("names %v", names)
	}
	// the cat's own list wins, even when empty
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"settings": map[string]any{"mcp_servers": []string{}}}, nil)
	if used("playwright") != 0 || used("web") != 0 {
		t.Fatal("own empty list must beat the projects")
	}
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"settings": map[string]any{"mcp_servers": []string{"other"}}}, nil)
	if used("other") != 1 || used("playwright") != 0 {
		t.Fatal("own list must beat the projects")
	}
}

func mustAgent(t *testing.T, e *env, id string) store.Agent {
	t.Helper()
	a, err := e.m.DB.GetAgent(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
