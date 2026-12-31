package api_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestCanvasAndProjectSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "cv"}, &proj)
	var a, b store.CanvasItem
	e.must("POST", "/projects/"+proj.ID+"/canvas/items", map[string]any{"type": "note", "x": 10, "y": 20, "w": 200, "h": 100, "data": map[string]string{"text": "hi"}}, &a)
	e.must("POST", "/projects/"+proj.ID+"/canvas/items", map[string]any{"type": "diagram", "w": 100, "h": 100}, &b)
	e.must("PATCH", "/canvas/items/"+a.ID, map[string]any{"x": 99.5}, &a)
	if a.X != 99.5 || a.Y != 20 {
		t.Fatalf("patch %+v", a)
	}
	e.must("POST", "/projects/"+proj.ID+"/canvas/edges", map[string]any{"from_item": a.ID, "to_item": b.ID}, nil)
	var cv struct {
		Items []store.CanvasItem
		Edges []store.CanvasEdge
	}
	e.must("GET", "/projects/"+proj.ID+"/canvas", nil, &cv)
	if len(cv.Items) != 2 || len(cv.Edges) != 1 {
		t.Fatalf("canvas %+v", cv)
	}
	e.must("PATCH", "/projects/"+proj.ID, map[string]any{"context": "Use Go.", "settings": map[string]any{"test_command": "go test ./..."}}, &proj)
	if proj.Context != "Use Go." || !strings.Contains(string(proj.Settings), "go test") {
		t.Fatalf("project %+v", proj)
	}
	if c := e.do("GET", "/projects/nope", nil, nil); c != 404 {
		t.Fatalf("want 404 got %d", c)
	}
	var hits []store.SearchHit
	e.must("GET", "/search?q=cv", nil, &hits)
	if len(hits) == 0 {
		t.Fatal("project not searchable")
	}
}

// outputLine matches the command output (at the start of a line), not just the echoed command; shells differ in
// what they print between the echo and the output (bash adds \r after its bracketed-paste reset).
var outputLine = regexp.MustCompile(`[\r\n]hello-shared`)

func TestSharedTerminal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Kit", "project_id": proj.ID, "account_id": acc.ID}, &ag)
	eventually(t, "idle", func() bool { var a store.Agent; e.must("GET", "/agents/"+ag.ID, nil, &a); return a.Status == "idle" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool terminal_send {"text":"echo hello-shared"}`}, nil)
	// the agent gets its own terminal card on the project canvas...
	var item store.CanvasItem
	eventually(t, "terminal card", func() bool {
		var canvas struct {
			Items []store.CanvasItem `json:"items"`
		}
		e.must("GET", "/projects/"+proj.ID+"/canvas", nil, &canvas)
		for _, it := range canvas.Items {
			if it.Type == "terminal" {
				item = it
			}
		}
		return item.ID != ""
	})
	// ...and the same shell is what the user's card shows: the command and its output are in its scrollback
	var ws struct{ ID string }
	e.must("POST", "/canvas/items/"+item.ID+"/terminal", nil, &ws)
	var scrollback string
	defer func() {
		if t.Failed() {
			t.Logf("scrollback: %q\ntranscript: %s", scrollback, e.transcript(ag.ID))
		}
	}()
	eventually(t, "shared scrollback", func() bool {
		p := e.m.PTY(ws.ID)
		if p == nil {
			return false
		}
		back, _, unsub := p.Subscribe()
		unsub()
		scrollback = core.StripANSI(string(back))
		return outputLine.MatchString(scrollback)
	})
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool terminal_read {}`}, nil)
	eventually(t, "agent reads it back", func() bool { return strings.Count(e.transcript(ag.ID), "hello-shared") >= 4 })
}

func TestCanvasTerminalShell(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var item store.CanvasItem
	e.must("POST", "/projects/"+proj.ID+"/canvas/items", map[string]any{"type": "terminal", "data": map[string]any{}}, &item)
	var a, b struct{ ID, WS string }
	e.must("POST", "/canvas/items/"+item.ID+"/terminal", nil, &a)
	e.must("POST", "/canvas/items/"+item.ID+"/terminal", nil, &b)
	if a.ID == "" || a.ID != b.ID || !strings.HasPrefix(a.WS, "/ws/pty/") {
		t.Fatalf("expected one persistent shell, got %+v %+v", a, b)
	}
	if e.m.PTY(a.ID) == nil {
		t.Fatal("shell not running")
	}
}
