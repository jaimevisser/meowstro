package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jaimevisser/meowstro/backend/internal/api"
	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel/fakeollama"
	"github.com/jaimevisser/meowstro/backend/internal/secretcli"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/testenv"
)

type env struct {
	t   *testing.T
	url string
	tok string
	m   *core.Manager
	srv *httptest.Server
	ln  net.Listener
	h   http.Handler
}

// tag is the node suffix of the log files this node writes (last 6 characters of the node id, lowercased).
func (e *env) tag() string { id := strings.ToLower(e.m.NodeID); return id[len(id)-6:] }

func newEnv(t *testing.T) *env { return newEnvAuth(t, auth.Config{}) }

// newEnvAuth starts a node; the local token is always set, other credentials come from cfg.
func newEnvAuth(t *testing.T, cfg auth.Config) *env { return newEnvSeed(t, cfg, nil) }

// newEnvSeed is newEnvAuth with a hook that fills the database before the node starts.
func newEnvSeed(t *testing.T, cfg auth.Config, seed func(*store.DB)) *env {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if seed != nil {
		seed(db)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	m, err := core.New(core.Config{DataDir: dir, NodeName: "test", MCPBase: url, Version: "test", LocalModelHost: freeLocalHost()}, db, events.New(db))
	if err != nil {
		t.Fatal(err)
	}
	tok := "test-token-test-token-test-token-0123"
	cfg.LocalToken = tok
	h := api.New(m, auth.New(cfg)).Handler()
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	e := &env{t: t, url: url, tok: tok, m: m, srv: srv, ln: ln, h: h}
	t.Cleanup(func() { e.srv.Close(); m.Close(); db.Close() })
	return e
}

func (e *env) do(method, path string, body any, out any) int {
	e.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, e.url+"/api/v1"+path, rd)
	req.Header.Set("Authorization", "Bearer "+e.tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil && resp.StatusCode < 300 {
			e.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

// pvProject creates a throw-away project and returns it as the project_ids of a Purrvisor (which needs one).
func (e *env) pvProject() []string {
	e.t.Helper()
	var p store.Project
	e.must("POST", "/projects", map[string]any{"name": fmt.Sprintf("home-%d", time.Now().UnixNano())}, &p)
	return []string{p.ID}
}

func (e *env) must(method, path string, body any, out any) {
	e.t.Helper()
	if c := e.do(method, path, body, out); c >= 300 {
		e.t.Fatalf("%s %s -> %d", method, path, c)
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func (e *env) transcript(agentID string) string {
	var ms []store.Message
	e.must("GET", "/agents/"+agentID+"/messages", nil, &ms)
	var sb strings.Builder
	for _, m := range ms {
		sb.WriteString(m.Role + ": " + string(m.Content) + "\n")
	}
	return sb.String()
}

func TestAuthRequired(t *testing.T) {
	e := newEnv(t)
	resp, _ := http.Get(e.url + "/api/v1/info")
	if resp.StatusCode != 401 {
		t.Fatalf("want 401 got %d", resp.StatusCode)
	}
	var info map[string]any
	e.must("GET", "/info", nil, &info)
	if info["version"] != "test" {
		t.Fatal(info)
	}
}

func TestAgentTaskFeedFlow(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	if len(acc.Nodes) != 1 || acc.Nodes[0].Status != "ready" {
		t.Fatalf("account %+v", acc)
	}
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "demo"}, &proj)
	if proj.DefaultBranch != "main" || len(proj.Replicas) != 1 {
		t.Fatalf("project %+v", proj)
	}

	// agent starts a background task; exit pokes it back
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": "say starting\ntool task_start {\"name\":\"build\",\"command\":\"echo hello-task; exit 3\"}"}, &ag)
	if ag.Name == "" || ag.WorktreePath == "" || ag.Branch == "" {
		t.Fatalf("agent %+v", ag)
	}
	eventually(t, "task poke in transcript", func() bool { return strings.Contains(e.transcript(ag.ID), "finished with exit code 3") })
	var tasks []store.Task
	e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
	if len(tasks) != 1 || tasks[0].State != "failed" || tasks[0].ExitCode == nil || *tasks[0].ExitCode != 3 {
		t.Fatalf("tasks %+v", tasks)
	}
	var out struct {
		Output string
		Next   int
	}
	e.must("GET", "/tasks/"+tasks[0].ID+"/output", nil, &out)
	if !strings.Contains(out.Output, "hello-task") {
		t.Fatalf("output %q", out.Output)
	}

	// ask_user -> feed -> answer -> poke
	eventually(t, "agent idle after task poke", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "idle"
	})
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"Proceed with plan B?","options":["Yes","No"]}`}, nil)
	var feed []store.FeedItem
	eventually(t, "feed item", func() bool { e.must("GET", "/feed?state=open", nil, &feed); return len(feed) == 1 })
	if feed[0].Kind != "question" || feed[0].AgentName != ag.Name {
		t.Fatalf("feed %+v", feed[0])
	}
	eventually(t, "agent waiting", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "waiting"
	})
	e.must("POST", "/feed/"+feed[0].ID+"/answer", map[string]string{"answer": "Yes"}, nil)
	eventually(t, "answer poke", func() bool { return strings.Contains(e.transcript(ag.ID), "User answered") })
	eventually(t, "agent idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "idle"
	})

	// the first turn installed the attribution hook in the worktree
	if out, err := gitx.Run(context.Background(), ag.WorktreePath, "config", "--get", "core.hooksPath"); err != nil || !strings.HasSuffix(out, "meowstro-hooks") {
		t.Fatalf("attribution hook not wired: %q %v", out, err)
	}
	// worktree changes -> diff -> merge
	os.WriteFile(filepath.Join(ag.WorktreePath, "hello.txt"), []byte("hi\nthere\n"), 0o644)
	var ch struct{ Files []struct{ Path string } }
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &ch)
	if len(ch.Files) != 1 || ch.Files[0].Path != "hello.txt" {
		t.Fatalf("changes %+v", ch)
	}
	var d struct{ Unified string }
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt", nil, &d)
	if !strings.Contains(d.Unified, "+there") {
		t.Fatalf("diff %q", d.Unified)
	}
	// layers: hello.txt is uncommitted only; after commit it is committed only; a clean commit is a no-op
	var lay struct {
		Files, Uncommitted, Committed []struct{ Path string }
	}
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &lay)
	if len(lay.Files) != 1 || len(lay.Uncommitted) != 1 || lay.Uncommitted[0].Path != "hello.txt" || len(lay.Committed) != 0 {
		t.Fatalf("layers before commit: %+v", lay)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt&layer=uncommitted", nil, &d)
	if !strings.Contains(d.Unified, "+there") {
		t.Fatalf("uncommitted diff %q", d.Unified)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?layer=committed", nil, &d)
	if d.Unified != "" {
		t.Fatalf("committed diff before commit %q", d.Unified)
	}
	var cm struct{ Committed bool }
	e.must("POST", "/agents/"+ag.ID+"/commit", map[string]string{"message": "hello"}, &cm)
	if !cm.Committed {
		t.Fatalf("commit: %+v", cm)
	}
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &lay)
	if len(lay.Files) != 1 || len(lay.Uncommitted) != 0 || len(lay.Committed) != 1 || lay.Committed[0].Path != "hello.txt" {
		t.Fatalf("layers after commit: %+v", lay)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt&layer=committed", nil, &d)
	if !strings.Contains(d.Unified, "+there") {
		t.Fatalf("committed diff %q", d.Unified)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?layer=uncommitted", nil, &d)
	if d.Unified != "" {
		t.Fatalf("uncommitted diff after commit %q", d.Unified)
	}
	e.must("POST", "/agents/"+ag.ID+"/commit", nil, &cm)
	if cm.Committed {
		t.Fatalf("clean commit reported committed")
	}
	if code := e.do("GET", "/agents/"+ag.ID+"/diff?layer=bogus", nil, nil); code != 400 {
		t.Fatalf("bad layer: %d", code)
	}
	// a huge diff is capped on a line boundary and says so; a small one is not
	var cd struct {
		Unified    string
		Truncated  bool `json:"truncated"`
		TotalBytes int  `json:"total_bytes"`
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt&layer=committed", nil, &cd)
	if cd.Truncated || cd.TotalBytes != len(cd.Unified) {
		t.Fatalf("small diff: truncated=%v total=%d len=%d", cd.Truncated, cd.TotalBytes, len(cd.Unified))
	}
	bigPath := filepath.Join(ag.WorktreePath, "big.txt")
	os.WriteFile(bigPath, []byte(strings.Repeat("0123456789abcdef\n", 90000)), 0o644)
	for _, q := range []string{"?layer=uncommitted", "?layer=all", ""} {
		e.must("GET", "/agents/"+ag.ID+"/diff"+q, nil, &cd)
		if !cd.Truncated || len(cd.Unified) > gitx.MaxDiffBytes || cd.TotalBytes <= gitx.MaxDiffBytes || !strings.HasSuffix(cd.Unified, "\n") {
			t.Fatalf("big diff %q: truncated=%v len=%d total=%d", q, cd.Truncated, len(cd.Unified), cd.TotalBytes)
		}
	}
	os.Remove(bigPath)
	var mr struct {
		Merged         bool
		NothingToMerge bool `json:"nothing_to_merge"`
	}
	e.must("POST", "/agents/"+ag.ID+"/merge", nil, &mr)
	if !mr.Merged || mr.NothingToMerge {
		t.Fatalf("merge: %+v", mr)
	}
	// merged work is no longer "changes to review"; merging again is a harmless no-op
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &ch)
	if len(ch.Files) != 0 {
		t.Fatalf("changes after merge: %+v", ch)
	}
	e.must("POST", "/agents/"+ag.ID+"/merge", nil, &mr)
	if mr.Merged || !mr.NothingToMerge {
		t.Fatalf("second merge: %+v", mr)
	}
	// new work after the merge is the only thing counted
	os.WriteFile(filepath.Join(ag.WorktreePath, "later.txt"), []byte("x\n"), 0o644)
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &ch)
	if len(ch.Files) != 1 || ch.Files[0].Path != "later.txt" {
		t.Fatalf("changes after new work: %+v", ch)
	}
	e.must("POST", "/agents/"+ag.ID+"/merge", nil, nil)

	// slash commands
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/status"}, nil)
	if !strings.Contains(e.transcript(ag.ID), "fake · test") {
		t.Fatal("/status reply missing")
	}
	var cmds []core.Command
	e.must("GET", "/commands?agent="+ag.ID, nil, &cmds)
	hasSpawn := false
	for _, c := range cmds {
		if c.Name == "spawn" {
			hasSpawn = true
		}
	}
	if len(cmds) < 15 || hasSpawn {
		t.Fatalf("agent commands: %d (spawn should be purrvisor-only)", len(cmds))
	}
}

func TestPurrvisorSpawnsAgents(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"context": "You lead.", "settings": map[string]any{"max_children": 1},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say child working\",\"name\":\"Kid\",\"enabled_toys\":[]}\ntool spawn_agent {\"project\":\"p1\",\"task\":\"say second\",\"enabled_toys\":[]}"}, &pv)
	if pv.WorktreePath == "" || pv.Branch == "" || !strings.HasPrefix(pv.Branch, "purrvisor/whiskers-") || pv.Kind != "purrvisor" || len(pv.ProjectIDs) != 1 {
		t.Fatalf("purrvisor %+v", pv)
	}
	eventually(t, "child spawned and limit enforced", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "agent_id") && strings.Contains(tr, "max child agents")
	})
	var kids []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &kids)
	if len(kids) != 1 || kids[0].Name != "Kid" || kids[0].ParentID != pv.ID {
		t.Fatalf("kids %+v", kids)
	}
	eventually(t, "child idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kids[0].ID, nil, &a)
		return a.Status == "idle"
	})
	// child finishes -> report_done pokes the Purrvisor
	e.must("POST", "/agents/"+kids[0].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"all good"}`}, nil)
	eventually(t, "parent poked about completion", func() bool { return strings.Contains(e.transcript(pv.ID), "Kid finished: all good") })
	eventually(t, "child done", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kids[0].ID, nil, &a)
		return a.Status == "done"
	})
	// plain agents cannot use purrvisor-only tools
	e.must("POST", "/agents/"+kids[0].ID+"/messages", map[string]string{"text": `tool list_nodes`}, nil)
	eventually(t, "forbidden for plain agent", func() bool { return strings.Contains(e.transcript(kids[0].ID), "forbidden") })
}

func TestCanvasAndProjectSettings(t *testing.T) {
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

func TestLoginWizardFake(t *testing.T) {
	e := newEnv(t)
	var ps []struct {
		ID        string
		Dev       bool
		Installed bool
	}
	e.must("GET", "/providers", nil, &ps)
	found := false
	for _, p := range ps {
		if p.ID == "fake" && p.Dev && p.Installed {
			found = true
		}
	}
	if !found {
		t.Fatalf("fake provider missing: %+v", ps)
	}
	var l struct {
		ID        string
		State     string
		AccountID string `json:"account_id"`
	}
	e.must("POST", "/logins", map[string]any{"provider": "fake", "label": "Demo"}, &l)
	if l.AccountID == "" {
		t.Fatal("no account created")
	}
	eventually(t, "login done", func() bool {
		e.must("GET", "/logins/"+l.ID, nil, &l)
		return l.State == "done"
	})
	var accs []struct{ ID, Label string }
	e.must("GET", "/accounts", nil, &accs)
	ok := false
	for _, a := range accs {
		ok = ok || a.ID == l.AccountID
	}
	if !ok {
		t.Fatal("account missing after login")
	}
	if code := e.do("POST", "/logins", map[string]any{"provider": "nope"}, nil); code != 400 {
		t.Fatalf("unknown provider: got %d", code)
	}
}

func TestProjectlessAgentSwitchesProjects(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	var p1, p2 store.Project
	e.must("POST", "/projects", map[string]any{"name": "one"}, &p1)
	e.must("POST", "/projects", map[string]any{"name": "two"}, &p2)

	var sug struct{ Name string }
	e.must("GET", "/agents/suggest-name", nil, &sug)
	if sug.Name == "" {
		t.Fatal("no suggested name")
	}

	// no project, explicit model
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "account_id": acc.ID, "name": sug.Name, "model": "opus"}, &ag)
	if ag.ProjectID != "" || ag.WorktreePath != "" || !strings.Contains(string(ag.Settings), `"model":"opus"`) {
		t.Fatalf("agent %+v settings %s", ag, ag.Settings)
	}

	e.must("PATCH", "/agents/"+ag.ID, map[string]any{"settings": map[string]any{"effort": "high", "context_size": "1m"}}, &ag)
	if st := string(ag.Settings); !strings.Contains(st, `"model":"opus"`) || !strings.Contains(st, `"effort":"high"`) || !strings.Contains(st, `"cwd":"scratch"`) {
		t.Fatalf("settings not merged: %s", st)
	}
	e.must("POST", "/agents/"+ag.ID+"/project", map[string]any{"project_id": p1.ID}, &ag)
	if ag.ProjectID != p1.ID || ag.WorktreePath == "" || ag.Branch == "" {
		t.Fatalf("attach p1: %+v", ag)
	}
	first := ag.WorktreePath
	e.must("POST", "/agents/"+ag.ID+"/project", map[string]any{"project_id": p2.ID}, &ag)
	if ag.ProjectID != p2.ID || ag.WorktreePath == "" || ag.WorktreePath == first {
		t.Fatalf("attach p2: %+v", ag)
	}
	e.must("POST", "/agents/"+ag.ID+"/project", map[string]any{"project_id": ""}, &ag)
	if ag.ProjectID != "" || ag.WorktreePath != "" {
		t.Fatalf("detach: %+v", ag)
	}

	// project-bound agents cannot switch
	var bound store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": p1.ID, "account_id": acc.ID}, &bound)
	if code := e.do("POST", "/agents/"+bound.ID+"/project", map[string]any{"project_id": p2.ID}, nil); code != 400 {
		t.Fatalf("bound agent switch: got %d", code)
	}
}

func TestProviderDefaults(t *testing.T) {
	e := newEnv(t)
	var d map[string]map[string]string
	e.must("PUT", "/providers/fake/defaults", map[string]any{"kind": "purrvisor", "model": "opus", "effort": "high"}, &d)
	if d["purrvisor"]["model"] != "opus" || d["agent"]["model"] != "" {
		t.Fatalf("defaults %+v", d)
	}
	var ps []struct {
		ID       string
		Defaults map[string]map[string]string
	}
	e.must("GET", "/providers", nil, &ps)
	for _, p := range ps {
		if p.ID == "fake" && p.Defaults["purrvisor"]["effort"] != "high" {
			t.Fatalf("providers defaults %+v", p)
		}
	}
	if code := e.do("PUT", "/providers/nope/defaults", map[string]any{"kind": "agent"}, nil); code != 400 {
		t.Fatalf("unknown provider: %d", code)
	}
}

func TestStorageInfo(t *testing.T) {
	e := newEnv(t)
	var st struct {
		DataDir      string `json:"data_dir"`
		Configurable bool   `json:"configurable"`
	}
	e.must("GET", "/storage", nil, &st)
	if st.DataDir == "" || st.Configurable {
		t.Fatalf("storage %+v", st) // test nodes use an explicit data dir, so it is not configurable
	}
	if code := e.do("POST", "/storage", map[string]any{"path": "/tmp/x"}, nil); code != 400 {
		t.Fatalf("move on a fixed data dir: %d", code)
	}
}

func TestEscalationPurrsAndShellMirror(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"bash echo hi\",\"name\":\"Kid\",\"enabled_toys\":[\"builtin_shell\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]

	// parent_name: the kitten carries its Purrvisor's name (get + list), a parentless agent has "", and it survives archiving the parent
	var kidGot store.Agent
	e.must("GET", "/agents/"+kid.ID, nil, &kidGot)
	if kidGot.ParentID != pv.ID || kidGot.ParentName != "Whiskers" || kid.ParentName != "Whiskers" {
		t.Fatalf("parent_name: get %q list %q", kidGot.ParentName, kid.ParentName)
	}
	var pvGot store.Agent
	e.must("GET", "/agents/"+pv.ID, nil, &pvGot)
	if pvGot.ParentName != "" {
		t.Fatalf("parentless agent has parent_name %q", pvGot.ParentName)
	}

	// a kitten's question goes to its Purrvisor, not the user
	eventually(t, "kid idle", func() bool { var a store.Agent; e.must("GET", "/agents/"+kid.ID, nil, &a); return a.Status == "idle" })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"tabs or spaces?"}`}, nil)
	eventually(t, "purrvisor asked", func() bool { return strings.Contains(e.transcript(pv.ID), "tabs or spaces?") })
	var hairballs []store.FeedItem
	e.must("GET", "/feed?state=open", nil, &hairballs)
	if len(hairballs) != 0 {
		t.Fatalf("kitten question leaked to the user: %+v", hairballs)
	}

	// the Purrvisor escalates -> Hairball; progress updates -> Purrs
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool ask_user {\"question\":\"ship it?\"}\ntool post_purr {\"title\":\"Halfway\",\"markdown\":\"2 of 4 done\"}"}, nil)
	eventually(t, "hairball", func() bool { e.must("GET", "/feed?state=open", nil, &hairballs); return len(hairballs) == 1 })
	if hairballs[0].Kind != "question" {
		t.Fatalf("hairball %+v", hairballs[0])
	}
	var purrs []store.FeedItem
	eventually(t, "purr", func() bool { e.must("GET", "/feed?kind=purr", nil, &purrs); return len(purrs) == 1 })
	if purrs[0].Title != "Halfway" || purrs[0].AgentName != "Whiskers" {
		t.Fatalf("purr %+v", purrs[0])
	}

	// `text` is accepted as an alias for `markdown`; a call with no usable body is rejected, not stored as an empty "Message"
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool post_purr {\"foo\":\"nothing usable\"}\ntool post_purr {\"text\":\"alias works\"}\ntool post_purr {\"title\":\"Done\",\"markdown\":\"all done\"}"}, nil)
	eventually(t, "more purrs", func() bool { e.must("GET", "/feed?kind=purr", nil, &purrs); return len(purrs) >= 3 })
	time.Sleep(200 * time.Millisecond)
	e.must("GET", "/feed?kind=purr", nil, &purrs)
	if len(purrs) != 3 {
		t.Fatalf("want 3 purrs (empty one rejected): %+v", purrs)
	}
	for _, p := range purrs {
		if p.Body == "" {
			t.Fatalf("purr with empty body: %+v", p)
		}
	}

	// titles are sanitised to one plain line, whatever markdown the agent put in them
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool post_purr {"title":"**Done:** fixed ` + "`snake_case_name`" + ` in [the docs](http://x)","markdown":"body"}
tool post_purr {"markdown":"# Heading with *emphasis*\nmore text"}`}, nil)
	eventually(t, "clean titles", func() bool {
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		have := map[string]bool{}
		for _, p := range purrs {
			have[p.Title] = true
		}
		return have["Done: fixed snake_case_name in the docs"] && have["Heading with emphasis"]
	})

	// archive the Purrvisor: the kitten still resolves its parent's name
	e.must("DELETE", "/agents/"+pv.ID, nil, nil)
	e.must("GET", "/agents/"+kid.ID, nil, &kidGot)
	if kidGot.ParentName != "Whiskers" {
		t.Fatalf("parent_name after archiving parent: %q", kidGot.ParentName)
	}
}

// outputLine matches the command output (at the start of a line), not just the echoed command; shells differ in
// what they print between the echo and the output (bash adds \r after its bracketed-paste reset).
var outputLine = regexp.MustCompile(`[\r\n]hello-shared`)

func TestSharedTerminal(t *testing.T) {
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

func TestToybox(t *testing.T) {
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

func TestCanvasTerminalShell(t *testing.T) {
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

func TestBoops(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Biscuit", "account_id": acc.ID}, &ag)
	eventually(t, "idle", func() bool { var a store.Agent; e.must("GET", "/agents/"+ag.ID, nil, &a); return a.Status == "idle" })

	// validation
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": ag.ID, "config": map[string]any{"kind": "daily", "time": "99:99"}}, nil); code != 400 {
		t.Fatalf("bad time should be 400, got %d", code)
	}
	var b store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Morning stretch", "agent_id": ag.ID, "prompt": "say good morning",
		"config": map[string]any{"kind": "daily", "time": "09:00"}}, &b)
	if !b.Enabled || b.NextFireAt <= 0 || b.AgentName != "Biscuit" {
		t.Fatalf("boop %+v", b)
	}
	// boop now: the cat is poked with the prompt
	e.must("POST", "/boops/"+b.ID+"/fire", nil, &b)
	eventually(t, "cat boop-ed", func() bool {
		return strings.Contains(e.transcript(ag.ID), "Morning stretch") && strings.Contains(e.transcript(ag.ID), "say good morning")
	})
	if b.FireCount != 1 || b.LastFiredAt == 0 {
		t.Fatalf("after firing %+v", b)
	}
	// a one-off in the near future fires by itself and is removed afterwards
	var once store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Soon", "agent_id": ag.ID, "prompt": "say soon-fired",
		"config": map[string]any{"kind": "once", "at": time.Now().Add(1500 * time.Millisecond).UnixMilli()}}, &once)
	eventually(t, "scheduled boop fired", func() bool { return strings.Contains(e.transcript(ag.ID), "soon-fired") })
	eventually(t, "one-off deleted", func() bool {
		var list []store.Boop
		e.must("GET", "/boops", nil, &list)
		for _, x := range list {
			if x.ID == once.ID {
				return false
			}
		}
		return true
	})
	// pause / resume / delete
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": false}, &b)
	if b.Enabled || b.NextFireAt != 0 {
		t.Fatalf("paused %+v", b)
	}
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": true}, &b)
	if !b.Enabled || b.NextFireAt == 0 {
		t.Fatalf("resumed %+v", b)
	}
	events, unsub := e.m.Bus.Subscribe()
	defer unsub()
	e.must("DELETE", "/boops/"+b.ID, nil, nil)
	// the cat's own turn events may interleave: wait for the boop.deleted one
	deadline := time.After(5 * time.Second)
	for got := false; !got; {
		select {
		case ev := <-events:
			got = ev.Type == "boop.deleted"
		case <-deadline:
			t.Fatal("no boop.deleted event")
		}
	}
	var list []store.Boop
	e.must("GET", "/boops", nil, &list)
	for _, x := range list {
		if x.ID == b.ID {
			t.Fatal("not deleted")
		}
	}
}

func TestRenameNode(t *testing.T) {
	e := newEnv(t)
	var info struct{ Node store.Node }
	e.must("GET", "/info", nil, &info)
	if code := e.do("PATCH", "/nodes/"+info.Node.ID, map[string]any{"name": " "}, nil); code != 400 {
		t.Fatalf("blank name should be 400, got %d", code)
	}
	var n store.Node
	e.must("PATCH", "/nodes/"+info.Node.ID, map[string]any{"name": "Oak"}, &n)
	if n.Name != "Oak" {
		t.Fatalf("name = %q", n.Name)
	}
	e.must("GET", "/info", nil, &info)
	if info.Node.Name != "Oak" {
		t.Fatalf("info name = %q", info.Node.Name)
	}
	if code := e.do("PATCH", "/nodes/nope", map[string]any{"name": "x"}, nil); code != 404 {
		t.Fatalf("unknown node should be 404, got %d", code)
	}
}

func TestSpawnWithEnabledToys(t *testing.T) {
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

// Nodes pair with a key: a headless node's pairing key is all a peer needs, and the key can be rotated.
func TestPairingKey(t *testing.T) {
	dir := t.TempDir()
	key, err := auth.LoadSecretFile(filepath.Join(dir, "pairing-key"))
	if err != nil {
		t.Fatal(err)
	}
	lab := newEnvAuth(t, auth.Config{PairingKey: key, PairingFile: filepath.Join(dir, "pairing-key")})
	mac := newEnv(t)

	// wrong key is refused with a helpful message and nothing is stored
	var errBody map[string]any
	if code := mac.do("POST", "/nodes", map[string]string{"url": lab.url, "key": "not-the-key-not-the-key-not-the-key"}, &errBody); code != 400 {
		t.Fatalf("wrong key: want 400, got %d", code)
	}
	if !strings.Contains(fmt.Sprint(errBody), "pairing key") {
		t.Fatalf("message should mention the pairing key: %v", errBody)
	}
	// the right key pairs
	var n store.Node
	if code := mac.do("POST", "/nodes", map[string]string{"url": lab.url, "key": key}, &n); code != 200 || n.ID != lab.m.NodeID {
		t.Fatalf("pair: %d %+v", code, n)
	}
	// non-http urls are refused
	if code := mac.do("POST", "/nodes", map[string]string{"url": "file:///etc/passwd", "key": key}, nil); code != 400 {
		t.Fatalf("file url: want 400, got %d", code)
	}

	// a peer using the pairing key can use the API but can neither read nor rotate the key
	peer := *lab
	peer.tok = key
	if code := peer.do("GET", "/info", nil, nil); code != 200 {
		t.Fatalf("peer /info: %d", code)
	}
	if code := peer.do("GET", "/pairing", nil, nil); code != 403 {
		t.Fatalf("peer GET /pairing: want 403, got %d", code)
	}
	if code := peer.do("POST", "/pairing/rotate", nil, nil); code != 403 {
		t.Fatalf("peer rotate: want 403, got %d", code)
	}

	// the node's owner (local token) can read and rotate it; the old key then stops working
	var pk struct {
		Enabled bool
		Key     string
	}
	if code := lab.do("GET", "/pairing", nil, &pk); code != 200 || !pk.Enabled || pk.Key != key {
		t.Fatalf("GET /pairing: %d %+v", code, pk)
	}
	if code := lab.do("POST", "/pairing/rotate", nil, &pk); code != 200 || pk.Key == key || len(pk.Key) < 32 {
		t.Fatalf("rotate: %d %+v", code, pk)
	}
	if code := peer.do("GET", "/info", nil, nil); code != 401 {
		t.Fatalf("old key after rotate: want 401, got %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pairing-key")); strings.TrimSpace(string(b)) != pk.Key {
		t.Fatal("rotated key was not persisted")
	}
	peer.tok = pk.Key
	if code := peer.do("GET", "/info", nil, nil); code != 200 {
		t.Fatalf("new key: %d", code)
	}
}

// With pairing disabled there is nothing to rotate and the endpoint says so.
func TestPairingDisabled(t *testing.T) {
	e := newEnv(t)
	var pk struct{ Enabled bool }
	if code := e.do("GET", "/pairing", nil, &pk); code != 200 || pk.Enabled {
		t.Fatalf("want disabled, got %d %+v", code, pk)
	}
	if code := e.do("POST", "/pairing/rotate", nil, nil); code != 400 {
		t.Fatalf("rotate while disabled: want 400, got %d", code)
	}
}

func TestProjectBrowse(t *testing.T) {
	e := newEnv(t)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "browse"}, &proj)

	// put some history into the replica through a scratch clone
	repo := filepath.Join(e.m.Cfg.DataDir, "repos", "browse.git")
	work := filepath.Join(t.TempDir(), "w")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@t"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(t.TempDir(), "clone", "-q", repo, work)
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(work, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# hello\n")
	write("src/main.go", "package main\n")
	write("bin.dat", "a\x00b")
	git(work, "add", "-A")
	git(work, "commit", "-q", "-m", "first")
	git(work, "tag", "v1")
	git(work, "checkout", "-q", "-b", "feature")
	write("src/extra.txt", "extra\n")
	git(work, "add", "-A")
	git(work, "commit", "-q", "-m", "second on feature")
	git(work, "push", "-q", "origin", "--all")
	git(work, "push", "-q", "origin", "--tags")

	var tree struct {
		Ref     string `json:"ref"`
		Path    string `json:"path"`
		Entries []struct {
			Name, Path, Type string
			Size             int64
		} `json:"entries"`
	}
	e.must("GET", "/projects/"+proj.ID+"/tree", nil, &tree)
	if len(tree.Entries) != 3 || tree.Entries[0].Name != "src" || tree.Entries[0].Type != "dir" || tree.Entries[1].Name != "README.md" || tree.Entries[1].Size != 8 {
		t.Fatalf("root tree %+v", tree)
	}
	e.must("GET", "/projects/"+proj.ID+"/tree?path=src&ref=feature", nil, &tree)
	if tree.Path != "src" || len(tree.Entries) != 2 || tree.Entries[0].Path != "src/extra.txt" {
		t.Fatalf("src tree on feature %+v", tree)
	}
	e.must("GET", "/projects/"+proj.ID+"/tree?path=src", nil, &tree) // default branch has no extra.txt
	if len(tree.Entries) != 1 || tree.Entries[0].Path != "src/main.go" {
		t.Fatalf("src tree on default branch %+v", tree)
	}

	var file struct {
		Path, Content     string
		Size              int64
		Binary, Truncated bool
	}
	e.must("GET", "/projects/"+proj.ID+"/file?path=README.md", nil, &file)
	if file.Content != "# hello\n" || file.Binary || file.Size != 8 {
		t.Fatalf("file %+v", file)
	}
	e.must("GET", "/projects/"+proj.ID+"/file?path=bin.dat", nil, &file)
	if !file.Binary || file.Content != "" {
		t.Fatalf("binary file %+v", file)
	}
	for path, want := range map[string]int{
		"/file?path=nope.txt":           404,
		"/file?path=src":                400,
		"/file":                         400,
		"/file?path=../etc/passwd":      400,
		"/file?path=README.md&ref=-x":   400,
		"/file?path=README.md&ref=nope": 404,
		"/tree?path=../x":               400,
		"/tree?path=nope":               404,
	} {
		if got := e.do("GET", "/projects/"+proj.ID+path, nil, nil); got != want {
			t.Errorf("GET %s -> %d, want %d", path, got, want)
		}
	}

	var graph struct {
		DefaultBranch string `json:"default_branch"`
		Head          string `json:"head"`
		Commits       []struct {
			ID, Short, Subject string
			Parents            []string
			Time               int64
			Refs               []struct{ Name, Type string }
		} `json:"commits"`
	}
	e.must("GET", "/projects/"+proj.ID+"/git/graph", nil, &graph)
	if len(graph.Commits) != 3 { // initial empty commit, first, second
		t.Fatalf("graph %+v", graph)
	}
	top := graph.Commits[0]
	if top.Subject != "second on feature" || len(top.Parents) != 1 || top.Parents[0] != graph.Commits[1].ID || top.Time == 0 {
		t.Fatalf("top commit %+v", top)
	}
	has := func(refs []struct{ Name, Type string }, name, typ string) bool {
		for _, r := range refs {
			if r.Name == name && r.Type == typ {
				return true
			}
		}
		return false
	}
	if !has(top.Refs, "feature", "branch") || !has(graph.Commits[1].Refs, "v1", "tag") {
		t.Fatalf("refs: %+v / %+v", top.Refs, graph.Commits[1].Refs)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/graph?limit=1", nil, &graph)
	if len(graph.Commits) != 1 {
		t.Fatalf("limit ignored: %+v", graph)
	}

	// ---- refs, commit details, commit diff, search ----
	e.must("GET", "/projects/"+proj.ID+"/git/graph", nil, &graph)
	second, first, root := graph.Commits[0], graph.Commits[1], graph.Commits[2]

	var refs struct {
		DefaultBranch string `json:"default_branch"`
		Branches      []struct {
			Name, SHA string
			Time      int64
			Default   bool
		} `json:"branches"`
		Tags []struct{ Name, SHA string } `json:"tags"`
	}
	e.must("GET", "/projects/"+proj.ID+"/git/refs", nil, &refs)
	if len(refs.Branches) != 2 || !refs.Branches[0].Default || refs.Branches[0].Name != refs.DefaultBranch || refs.Branches[1].Name != "feature" ||
		refs.Branches[1].SHA != second.ID || refs.Branches[1].Time == 0 {
		t.Fatalf("refs %+v", refs)
	}
	if len(refs.Tags) != 1 || refs.Tags[0].Name != "v1" || refs.Tags[0].SHA != first.ID {
		t.Fatalf("tags %+v", refs.Tags)
	}

	type commitFile struct {
		Path, Status   string
		Added, Removed int
		Binary         bool
	}
	var cd struct {
		ID, Short, Author, Subject, Body string
		Parents                          []string
		Time                             int64
		Files                            []commitFile
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+second.Short, nil, &cd) // abbreviated id
	if cd.ID != second.ID || cd.Subject != "second on feature" || cd.Author != "T" || len(cd.Parents) != 1 || len(cd.Files) != 1 ||
		cd.Files[0] != (commitFile{Path: "src/extra.txt", Status: "A", Added: 1}) {
		t.Fatalf("commit %+v", cd)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+first.ID, nil, &cd)
	bin := false
	for _, f := range cd.Files {
		if f.Path == "bin.dat" {
			bin = f.Binary && f.Status == "A"
		}
	}
	if len(cd.Files) != 3 || !bin {
		t.Fatalf("first commit files %+v", cd.Files)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+root.ID, nil, &cd) // root: empty tree base
	if len(cd.Parents) != 0 || len(cd.Files) != 0 {
		t.Fatalf("root commit %+v", cd)
	}

	var diff struct {
		Path, Unified string
		Truncated     bool
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+second.ID+"/diff", nil, &diff)
	if !strings.Contains(diff.Unified, "+extra") || !strings.Contains(diff.Unified, "src/extra.txt") || diff.Truncated {
		t.Fatalf("diff %+v", diff)
	}
	e.must("GET", "/projects/"+proj.ID+"/git/commits/"+first.ID+"/diff?path=README.md", nil, &diff)
	if !strings.Contains(diff.Unified, "+# hello") || strings.Contains(diff.Unified, "main.go") {
		t.Fatalf("path diff %+v", diff)
	}
	for path, want := range map[string]int{
		"/git/commits/zz":                              400,
		"/git/commits/-x":                              400,
		"/git/commits/deadbeef":                        404,
		"/git/commits/" + first.ID + "/diff?path=../x": 400,
		"/search":                              400,
		"/search?q=x&mode=nope":                400,
		"/search?q=main&ref=nope":              404,
		"/search?q=main&mode=content&ref=nope": 404,
		"/search?q=main&ref=-x":                400,
	} {
		if got := e.do("GET", "/projects/"+proj.ID+path, nil, nil); got != want {
			t.Errorf("GET %s -> %d, want %d", path, got, want)
		}
	}

	var sr struct {
		Mode, Ref, Q string
		Truncated    bool
		Results      []struct {
			Path, Text string
			Line       int
		}
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=MAIN", nil, &sr)
	if sr.Mode != "files" || len(sr.Results) != 1 || sr.Results[0].Path != "src/main.go" {
		t.Fatalf("file search %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=extra&ref=feature", nil, &sr)
	if len(sr.Results) != 1 || sr.Results[0].Path != "src/extra.txt" {
		t.Fatalf("file search on feature %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=extra", nil, &sr) // not on the default branch
	if len(sr.Results) != 0 || sr.Truncated {
		t.Fatalf("file search on default %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=.&limit=1", nil, &sr)
	if len(sr.Results) != 1 || !sr.Truncated {
		t.Fatalf("limit %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=PACKAGE&mode=content", nil, &sr)
	if sr.Mode != "content" || len(sr.Results) != 1 || sr.Results[0].Path != "src/main.go" || sr.Results[0].Line != 1 || sr.Results[0].Text != "package main" {
		t.Fatalf("content search %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=hello&mode=content&ref=feature", nil, &sr)
	if len(sr.Results) != 1 || sr.Results[0].Path != "README.md" {
		t.Fatalf("content search README %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=a&mode=content&ref=feature&limit=1", nil, &sr) // main.go and extra.txt both match
	if len(sr.Results) != 1 || !sr.Truncated {
		t.Fatalf("content limit %+v", sr)
	}
	e.must("GET", "/projects/"+proj.ID+"/search?q=zzz-nothing&mode=content", nil, &sr) // no match is a 200 with no results
	if len(sr.Results) != 0 {
		t.Fatalf("expected no hits %+v", sr)
	}
}

func TestEditAgentProjects(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var a, b, c store.Project
	e.must("POST", "/projects", map[string]any{"name": "a"}, &a)
	e.must("POST", "/projects", map[string]any{"name": "b"}, &b)
	e.must("POST", "/projects", map[string]any{"name": "c"}, &c)

	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{a.ID}, "account_id": acc.ID}, &pv)
	set := func(id string, ids []string) (int, store.Agent) {
		var out store.Agent
		code := e.do("PATCH", "/agents/"+id, map[string]any{"project_ids": ids}, &out)
		return code, out
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		m := map[string]bool{}
		for _, g := range got {
			m[g] = true
		}
		for _, w := range want {
			if !m[w] {
				return false
			}
		}
		return true
	}

	// a Purrvisor's access list is freely editable, including empty; duplicates collapse
	if code, got := set(pv.ID, []string{a.ID, b.ID, c.ID, b.ID}); code != 200 || !same(got.ProjectIDs, a.ID, b.ID, c.ID) {
		t.Fatalf("grow: %d %+v", code, got.ProjectIDs)
	}
	if code, got := set(pv.ID, []string{c.ID}); code != 200 || !same(got.ProjectIDs, c.ID) {
		t.Fatalf("replace: %d %+v", code, got.ProjectIDs)
	}
	e.must("GET", "/agents/"+pv.ID, nil, &pv)
	if !same(pv.ProjectIDs, c.ID) {
		t.Fatalf("not persisted: %+v", pv.ProjectIDs)
	}
	// an unknown project is a 400 and changes nothing
	if code, _ := set(pv.ID, []string{a.ID, "01NOSUCHPROJECT"}); code != 400 {
		t.Fatalf("unknown project: %d", code)
	}
	e.must("GET", "/agents/"+pv.ID, nil, &pv)
	if !same(pv.ProjectIDs, c.ID) {
		t.Fatalf("a rejected edit changed the set: %+v", pv.ProjectIDs)
	}
	if code, _ := set(pv.ID, []string{}); code != 400 {
		t.Fatalf("a Purrvisor must keep a project: %d", code)
	}
	// omitting project_ids leaves the set alone
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"name": "Whiskers 2"}, &pv)
	if pv.Name != "Whiskers 2" {
		t.Fatalf("rename %+v", pv)
	}

	// a kitten keeps the project it works in
	var kit store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Kit", "project_id": a.ID, "account_id": acc.ID}, &kit)
	if code, _ := set(kit.ID, []string{b.ID}); code != 400 {
		t.Fatalf("removing the worktree project: %d", code)
	}
	if code, got := set(kit.ID, []string{a.ID, b.ID}); code != 200 || !same(got.ProjectIDs, a.ID, b.ID) || got.ProjectID != a.ID {
		t.Fatalf("kitten extra project: %d %+v", code, got)
	}
	if code, _ := set("01NOSUCHAGENT", []string{a.ID}); code != 404 {
		t.Fatalf("unknown agent: %d", code)
	}
}

// A supervised kitten reports and asks for reviews through its Purrvisor, not the user's feed; an unsupervised one
// still posts the purr and the diff Hairball.
func TestSupervisedReportsGoToPurrvisor(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[\"request_review\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	eventually(t, "kid idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kid.ID, nil, &a)
		return a.Status == "idle" && a.WorktreePath != ""
	})
	var kidNow store.Agent
	e.must("GET", "/agents/"+kid.ID, nil, &kidNow)
	os.WriteFile(filepath.Join(kidNow.WorktreePath, "a.txt"), []byte("hi\n"), 0o644)
	eventually(t, "kid changes seen", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kidNow); return kidNow.Changes.Files > 0 })

	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool request_review {"message":"please look"}`}, nil)
	eventually(t, "purrvisor poked for review", func() bool { return strings.Contains(e.transcript(pv.ID), "asks for a review") })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"all done"}`}, nil)
	eventually(t, "purrvisor told", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "Kid finished: all done") && strings.Contains(tr, "Observed: 1 file changed vs base")
	})
	eventually(t, "kid done", func() bool { var a store.Agent; e.must("GET", "/agents/"+kid.ID, nil, &a); return a.Status == "done" })
	var items, purrItems []store.FeedItem
	e.must("GET", "/feed?state=open", nil, &items)
	e.must("GET", "/feed?kind=purr", nil, &purrItems)
	for _, it := range append(items, purrItems...) {
		if it.AgentID == kid.ID {
			t.Fatalf("supervised kitten posted to the feed: %+v", it)
		}
	}

	// unsupervised: purr + diff Hairball as before
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool {
		e.must("GET", "/agents/"+solo.ID, nil, &solo)
		return solo.Status == "idle" && solo.WorktreePath != ""
	})
	os.WriteFile(filepath.Join(solo.WorktreePath, "b.txt"), []byte("hi\n"), 0o644)
	eventually(t, "solo changes seen", func() bool { e.must("GET", "/agents/"+solo.ID, nil, &solo); return solo.Changes.Files > 0 })
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo done"}`}, nil)
	eventually(t, "solo purr and diff", func() bool {
		var purrs, open []store.FeedItem
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		e.must("GET", "/feed?state=open", nil, &open)
		purr, diff := false, false
		for _, it := range append(purrs, open...) {
			if it.AgentID == solo.ID {
				purr = purr || it.Kind == "purr"
				diff = diff || it.Kind == "diff"
			}
		}
		return purr && diff
	})
}

// A kitten that reports done right after its last edit must be reported with its real change count, not the
// 3 s cached one (the Purrvisor decides on "no file changes" whether a review is due).
func TestSupervisedReportUsesFreshChanges(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	var now store.Agent
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &now)
		return now.Status == "idle" && now.WorktreePath != ""
	})
	e.must("GET", "/agents/"+kid.ID, nil, &now) // caches "0 files"
	if now.Changes.Files != 0 {
		t.Fatalf("expected a clean worktree: %+v", now.Changes)
	}
	if err := os.WriteFile(filepath.Join(now.WorktreePath, "late.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"edited just now"}`}, nil)
	eventually(t, "purrvisor told the real count", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "Kid finished: edited just now") && strings.Contains(tr, "Observed: 1 file changed vs base")
	})
}

type catPage struct {
	Items   []store.CatMessage `json:"items"`
	HasMore bool               `json:"has_more"`
}

func TestCatMessages(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[\"request_review\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	var msgs []store.Message
	eventually(t, "kid replied to its task", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		e.must("GET", "/agents/"+kid.ID+"/messages", nil, &msgs)
		return kid.Status == "idle" && len(msgs) >= 2
	})

	// the spawn task is a prompt from the Purrvisor, attributed in the kitten's chat
	if len(msgs) == 0 || msgs[0].From == nil || msgs[0].From.ID != pv.ID || msgs[0].From.Name != "Whiskers" || msgs[0].From.Kind != "purrvisor" || msgs[0].Role != "user" {
		t.Fatalf("first kitten message not from the Purrvisor: %+v", msgs)
	}
	var page catPage
	e.must("GET", "/agents/"+kid.ID+"/cat-messages", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Kind != "prompt" || page.Items[0].From.ID != pv.ID || page.Items[0].To.ID != kid.ID ||
		page.Items[0].Text != "say working" || page.Items[0].ChatMessageID != msgs[0].ID || page.HasMore {
		t.Fatalf("spawn record: %+v", page)
	}
	prompt := page.Items[0]

	// message_agent: default kind, answer with reply_to, note; an invalid kind is refused and leaves no record
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"also do Y"}`}, nil)
	eventually(t, "second prompt recorded", func() bool { // the Purrvisor's turn runs async: keep the order of the records fixed
		e.must("GET", "/agents/"+kid.ID+"/cat-messages", nil, &page)
		return len(page.Items) == 2
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"tabs or spaces?","body":"details"}`}, nil)
	var q store.CatMessage
	eventually(t, "question", func() bool {
		e.must("GET", "/agents/"+pv.ID+"/cat-messages?kind=question", nil, &page)
		if len(page.Items) == 1 {
			q = page.Items[0]
		}
		return len(page.Items) == 1
	})
	if q.From.ID != kid.ID || q.To.ID != pv.ID || !strings.Contains(q.Text, "tabs or spaces?") || strings.Contains(q.Text, "Answer with message_agent") {
		t.Fatalf("question %+v", q)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool message_agent {"agent":"Kid","text":"spaces","kind":"answer","reply_to":%q}
tool message_agent {"agent":"Kid","text":"fyi","kind":"note"}
tool message_agent {"agent":"Kid","text":"bad","kind":"shout"}`, q.ID)}, nil)
	eventually(t, "answer and note", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/cat-messages?with="+pv.ID+"&limit=200", nil, &page)
		return len(page.Items) == 5 // prompt, default prompt, question, answer, note
	})
	time.Sleep(200 * time.Millisecond)
	e.must("GET", "/agents/"+kid.ID+"/cat-messages", nil, &page)
	if len(page.Items) != 5 || page.Items[0].Kind != "note" || page.Items[1].Kind != "answer" || page.Items[1].ReplyTo != q.ID || page.Items[2].Kind != "question" ||
		page.Items[3].Kind != "prompt" || page.Items[3].Text != "also do Y" || page.Items[4].ID != prompt.ID {
		t.Fatalf("records (newest first): %+v", page.Items)
	}
	// the kitten's chat shows the sender and keeps the model-facing "Message from" text
	e.must("GET", "/agents/"+kid.ID+"/messages", nil, &msgs)
	found := false
	for _, m := range msgs {
		if m.From != nil && m.From.ID == pv.ID && strings.Contains(string(m.Content), "Message from Whiskers: spaces") && m.Role == "user" {
			found = true
		}
	}
	if !found {
		t.Fatalf("answer not attributed in the kitten's chat: %+v", msgs)
	}

	// report_done and request_review
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool request_review {\"message\":\"look\"}\ntool report_done {\"summary\":\"all done\"}"}, nil)
	eventually(t, "review and report", func() bool {
		e.must("GET", "/agents/"+pv.ID+"/cat-messages?with="+kid.ID+"&limit=200", nil, &page)
		kinds := map[string]bool{}
		for _, it := range page.Items {
			kinds[it.Kind] = true
		}
		return kinds["review"] && kinds["report"]
	})
	e.must("GET", "/agents/"+pv.ID+"/cat-messages?kind=report", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Text != "all done" || page.Items[0].From.ID != kid.ID {
		t.Fatalf("report %+v", page.Items)
	}
	e.must("GET", "/agents/"+pv.ID+"/cat-messages?kind=review", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Text != "look" {
		t.Fatalf("review %+v", page.Items)
	}

	// paging: before + has_more, and filters
	var all catPage
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=200", nil, &all)
	if len(all.Items) != 7 {
		t.Fatalf("want 7 records, got %d", len(all.Items))
	}
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=3", nil, &page)
	if len(page.Items) != 3 || !page.HasMore || page.Items[0].ID != all.Items[0].ID {
		t.Fatalf("page 1: %+v", page)
	}
	var page2 catPage
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=3&before="+page.Items[2].ID, nil, &page2)
	if len(page2.Items) != 3 || !page2.HasMore || page2.Items[0].ID != all.Items[3].ID {
		t.Fatalf("page 2: %+v", page2)
	}
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=3&before="+page2.Items[2].ID, nil, &page)
	if len(page.Items) != 1 || page.HasMore {
		t.Fatalf("last page: %+v", page)
	}
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?with=nobody", nil, &page)
	if len(page.Items) != 0 {
		t.Fatalf("with filter: %+v", page)
	}
	if code := e.do("GET", "/agents/nope/cat-messages", nil, nil); code != 404 {
		t.Fatalf("unknown agent: %d", code)
	}
	for _, q := range []string{"kind=bogus", "limit=0", "limit=201", "limit=x"} {
		if code := e.do("GET", "/agents/"+kid.ID+"/cat-messages?"+q, nil, nil); code != 400 {
			t.Fatalf("%s: %d", q, code)
		}
	}

	// cat_message.created events were published with the record as payload
	evs, _ := e.m.DB.ListEvents(context.Background(), 0, 1000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "cat_message.created" {
			n++
			var cm store.CatMessage
			if err := json.Unmarshal(ev.Payload, &cm); err != nil || cm.ID == "" || cm.From.Name == "" || cm.Kind == "" {
				t.Fatalf("event payload %s", ev.Payload)
			}
		}
	}
	if n != 7 {
		t.Fatalf("want 7 cat_message.created events, got %d", n)
	}

	// an ended Purrvisor still resolves in from/CatRef
	e.must("DELETE", "/agents/"+pv.ID, nil, nil)
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=200", nil, &all)
	for _, it := range all.Items {
		for _, r := range []store.CatRef{it.From, it.To} {
			if r.Name == "" || r.AvatarSeed == "" || r.Kind == "" {
				t.Fatalf("unresolved ref %+v", it)
			}
		}
	}
	e.must("GET", "/agents/"+kid.ID+"/messages", nil, &msgs)
	if msgs[0].From == nil || msgs[0].From.Name != "Whiskers" {
		t.Fatalf("from after archive: %+v", msgs[0].From)
	}

	// an unsupervised agent talks to the feed, not to a cat
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool { e.must("GET", "/agents/"+solo.ID, nil, &solo); return solo.Status == "idle" })
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo done"}`}, nil)
	eventually(t, "solo done", func() bool { e.must("GET", "/agents/"+solo.ID, nil, &solo); return solo.Status == "done" })
	e.must("GET", "/agents/"+solo.ID+"/cat-messages", nil, &page)
	if len(page.Items) != 0 {
		t.Fatalf("unsupervised report_done made cat messages: %+v", page.Items)
	}
	var purrs []store.FeedItem
	e.must("GET", "/feed?kind=purr", nil, &purrs)
	if len(purrs) == 0 {
		t.Fatal("unsupervised report_done lost its purr")
	}
}

// chainScript builds the prompt that makes a ping-pong between cats happen on its own: the fake provider runs every
// line that starts with "tool ", so each message carries the tool call the recipient makes next.
// message_agent runs a known slash command in the child (/new starts a new session); an unknown "/x" stays a message.
func TestMessageAgentRunsSlashCommands(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	eventually(t, "kid idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+kid.ID, nil, &a)
		return a.Status == "idle"
	})

	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"/new"}`}, nil)
	eventually(t, "new session started", func() bool { return strings.Contains(e.transcript(kid.ID), "Started a new session.") })

	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"/nosuch hello"}`}, nil)
	eventually(t, "unknown slash stays a message", func() bool {
		return strings.Contains(e.transcript(kid.ID), "Message from Whiskers: /nosuch hello")
	})
}

// toolResults returns the text of an agent's tool results, oldest first.
func (e *env) toolResults(agentID string) []string {
	var ms []store.Message
	e.must("GET", "/agents/"+agentID+"/messages", nil, &ms)
	var out []string
	for _, m := range ms {
		if m.Role != "tool_result" {
			continue
		}
		var blocks []struct {
			Text string `json:"text"`
		}
		json.Unmarshal(m.Content, &blocks)
		if len(blocks) > 0 {
			out = append(out, blocks[0].Text)
		}
	}
	return out
}

// Purrvisors get compact tool output: get_diff with stat and a path filter, and a bounded transcript page.
func TestPurrvisorCompactToolOutputs(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	var kidNow store.Agent
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kidNow)
		return kidNow.Status == "idle" && kidNow.WorktreePath != ""
	})
	os.MkdirAll(filepath.Join(kidNow.WorktreePath, "dir"), 0o755)
	os.WriteFile(filepath.Join(kidNow.WorktreePath, "dir", "a.txt"), []byte("hi\n"), 0o644)
	eventually(t, "kid changes seen", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kidNow); return kidNow.Changes.Files > 0 })

	call := func(text string) string {
		n := len(e.toolResults(pv.ID))
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": text}, nil)
		var res []string
		eventually(t, "tool result: "+text, func() bool { res = e.toolResults(pv.ID); return len(res) > n })
		return res[len(res)-1]
	}

	var stat struct {
		Files []struct {
			Path  string `json:"path"`
			Added int    `json:"added"`
		} `json:"files"`
	}
	json.Unmarshal([]byte(call(`tool get_diff {"agent_id":"`+kid.ID+`","stat":true}`)), &stat)
	if len(stat.Files) != 1 || stat.Files[0].Path != "dir/a.txt" || stat.Files[0].Added != 1 {
		t.Fatalf("stat: %+v", stat)
	}
	// small patch: returned as plain text, with or without path
	for _, args := range []string{`"path":"dir"`, `"patch":true`, `"exclude":["*.md"]`} {
		if out := call(`tool get_diff {"agent_id":"` + kid.ID + `",` + args + `}`); !strings.Contains(out, "+hi") || strings.HasPrefix(out, "{") {
			t.Fatalf("get_diff %s: %q", args, out)
		}
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","path":"other"}`); !strings.Contains(out, "no changes") {
		t.Fatalf("filter matching nothing: %q", out)
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","exclude":["dir"]}`); !strings.Contains(out, "no changes") {
		t.Fatalf("excluded everything: %q", out)
	}
	// big patch: stat and a hint by default; the whole patch with patch:true, capped; one file with path
	big := strings.Repeat("line of text to fill the patch\n", 1000)
	os.WriteFile(filepath.Join(kidNow.WorktreePath, "big.txt"), []byte(big), 0o644)
	eventually(t, "big seen", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kidNow); return kidNow.Changes.Files == 2 })
	var hint struct {
		Files []struct{ Path string } `json:"files"`
		Hint  string                  `json:"hint"`
	}
	json.Unmarshal([]byte(call(`tool get_diff {"agent_id":"`+kid.ID+`"}`)), &hint)
	if len(hint.Files) != 2 || !strings.Contains(hint.Hint, "1001 lines changed in 2 files") {
		t.Fatalf("big diff default: %+v", hint)
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","patch":true}`); !strings.Contains(out, "+line of text") || strings.HasPrefix(out, "{") { // the harness clips results to 8 KB
		t.Fatalf("patch cap: %d bytes", len(out))
	}
	if out := call(`tool get_diff {"agent_id":"` + kid.ID + `","path":"dir/a.txt"}`); !strings.Contains(out, "+hi") || strings.Contains(out, "big.txt") {
		t.Fatalf("path on a big diff: %q", out)
	}

	// canvas_list: index only, one item in full with id
	body := strings.Repeat("long note text ", 100)
	call(`tool canvas_add {"project":"p1","type":"note","data":{"title":"Plan","text":"` + body + `"}}`)
	var idx struct {
		Items []struct {
			ID, Type, Title string
			Bytes           int
		} `json:"items"`
	}
	raw := call(`tool canvas_list {"project":"p1"}`)
	json.Unmarshal([]byte(raw), &idx)
	if len(idx.Items) != 1 || idx.Items[0].Title != "Plan" || idx.Items[0].Bytes != len(body) || strings.Contains(raw, "long note") {
		t.Fatalf("canvas index: %s", raw)
	}
	if full := call(`tool canvas_list {"project":"p1","id":"` + idx.Items[0].ID + `"}`); !strings.Contains(full, `"text":"long note text`) {
		t.Fatalf("canvas item by id: %s", full)
	}
	if bad := call(`tool canvas_list {"project":"p1","id":"nope"}`); !strings.Contains(bad, "no canvas item") {
		t.Fatalf("unknown id: %s", bad)
	}

	var page []struct {
		Seq int `json:"seq"`
	}
	json.Unmarshal([]byte(call(`tool read_agent_transcript {"agent":"Kid","limit":2}`)), &page)
	if len(page) != 2 || page[0].Seq >= page[1].Seq {
		t.Fatalf("limit=2 page: %+v", page)
	}
	var older []struct {
		Seq int `json:"seq"`
	}
	json.Unmarshal([]byte(call(`tool read_agent_transcript {"agent":"Kid","limit":1,"before":`+fmt.Sprint(page[1].Seq)+`}`)), &older)
	if len(older) != 1 || older[0].Seq != page[0].Seq {
		t.Fatalf("before cursor: %+v (page %+v)", older, page)
	}
}

func chainScript(steps [][2]string, i int) string { // steps[i] = {from, to}
	text := fmt.Sprintf("hop %d", i)
	if i+1 < len(steps) {
		text += "\n" + chainScript(steps, i+1)
	}
	b, _ := json.Marshal(map[string]string{"to": steps[i][1], "text": text})
	return "tool send_message " + string(b)
}

// chainTool is the tool call that starts the chain at steps[0] (its text carries the rest).
func chainTool(steps [][2]string) string { return chainScript(steps, 0) }

type catsEnv struct {
	*env
	proj, proj2 store.Project
	pv          store.Agent
	kids        map[string]store.Agent
}

// newCats starts a Purrvisor (Whiskers, project p1) that spawns the given kittens with send_message/find_cats.
func newCats(t *testing.T, names ...string) *catsEnv {
	e := newEnv(t)
	c := &catsEnv{env: e, kids: map[string]store.Agent{}}
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &c.proj)
	e.must("POST", "/projects", map[string]any{"name": "p2"}, &c.proj2)
	task := ""
	for _, n := range names {
		task += fmt.Sprintf("tool spawn_agent {\"project\":\"p1\",\"task\":\"say hi\",\"name\":%q,\"enabled_toys\":[\"send_message\",\"find_cats\"]}\n", n)
	}
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{c.proj.ID}, "account_id": acc.ID,
		"settings": map[string]any{"max_children": 6}, "task": strings.TrimSpace(task)}, &c.pv)
	eventually(t, "kittens spawned", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &kids)
		for _, k := range kids {
			c.kids[k.Name] = k
		}
		return len(kids) == len(names)
	})
	for _, n := range names {
		id := c.kids[n].ID
		eventually(t, n+" idle", func() bool {
			var a store.Agent
			var ms []store.Message
			e.must("GET", "/agents/"+id, nil, &a)
			e.must("GET", "/agents/"+id+"/messages", nil, &ms)
			return a.Status == "idle" && len(ms) >= 2
		})
	}
	return c
}

func (c *catsEnv) catMessages(id, query string) catPage {
	var p catPage
	c.must("GET", "/agents/"+id+"/cat-messages?"+query, nil, &p)
	return p
}

func TestDirectMessaging(t *testing.T) {
	c := newCats(t, "Ann", "Bob", "Eve")
	ann, bob, eve := c.kids["Ann"], c.kids["Bob"], c.kids["Eve"]

	// siblings: record, attribution, supervisor copy (API only, not in the Purrvisor's transcript)
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Bob","text":"hello peer"}`}, nil)
	eventually(t, "sibling message", func() bool { return len(c.catMessages(bob.ID, "kind=note").Items) == 1 })
	m := c.catMessages(bob.ID, "kind=note").Items[0]
	if m.From.ID != ann.ID || m.To.ID != bob.ID || m.Text != "hello peer" || len(m.CC) != 1 || m.CC[0].ID != c.pv.ID || m.ChatMessageID == "" {
		t.Fatalf("sibling record %+v", m)
	}
	var msgs []store.Message
	c.must("GET", "/agents/"+bob.ID+"/messages", nil, &msgs)
	attributed := false
	for _, x := range msgs {
		if x.From != nil && x.From.ID == ann.ID && strings.Contains(string(x.Content), "Message from Ann: hello peer") &&
			strings.Contains(string(x.Content), "[message id: "+m.ID+"]") {
			attributed = true
		}
	}
	if !attributed {
		t.Fatalf("Bob's chat does not show Ann as sender: %+v", msgs)
	}
	if got := c.catMessages(c.pv.ID, "with="+ann.ID+"&kind=note").Items; len(got) != 1 || got[0].ID != m.ID {
		t.Fatalf("supervisor copy missing from its cat-messages: %+v", got)
	}
	if got := c.catMessages(c.pv.ID, "with="+bob.ID+"&kind=note").Items; len(got) != 1 {
		t.Fatalf("with filter must match either end: %+v", got)
	}
	if strings.Contains(c.transcript(c.pv.ID), "hello peer") {
		t.Fatal("supervisor copy leaked into the Purrvisor's transcript")
	}
	evs, _ := c.m.DB.ListEvents(context.Background(), 0, 1000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "cat_message.created" && strings.Contains(string(ev.Payload), m.ID) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("cat_message.created published %d times", n)
	}

	// kitten to its own Purrvisor: no copy
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Whiskers","text":"hi boss"}`}, nil)
	eventually(t, "to purrvisor", func() bool { return len(c.catMessages(c.pv.ID, "with="+ann.ID+"&kind=note").Items) == 2 })
	if got := c.catMessages(ann.ID, "kind=note&limit=1").Items[0]; got.To.ID != c.pv.ID || len(got.CC) != 0 {
		t.Fatalf("hierarchy message %+v", got)
	}

	// refusals leave no record
	var solo store.Agent
	accs := []store.Account{}
	c.must("GET", "/accounts", nil, &accs)
	acc := accs[0]
	c.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": c.proj2.ID, "account_id": acc.ID}, &solo)
	c.must("DELETE", "/agents/"+eve.ID, nil, nil)
	before := len(c.catMessages(ann.ID, "limit=200").Items)
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool send_message {"to":"Solo","text":"x"}
tool send_message {"to":"Ann","text":"x"}
tool send_message {"to":%q,"text":"x"}
tool send_message {"to":"Bob","text":"x","kind":"prompt"}
tool send_message {"to":"Bob","text":"x","kind":"shout"}
tool send_message {"to":"Nobody","text":"x"}`, eve.ID)}, nil)
	var tr string
	eventually(t, "refusals", func() bool {
		tr = c.transcript(ann.ID)
		return strings.Contains(tr, "unknown cat") && strings.Contains(tr, "kind must be")
	})
	for _, want := range []string{"ask your Purrvisor Whiskers to relay", "cannot message yourself", "Eve has ended", "only for your own children"} {
		if !strings.Contains(tr, want) {
			t.Fatalf("missing refusal %q in %s", want, tr)
		}
	}
	if after := len(c.catMessages(ann.ID, "limit=200").Items); after != before {
		t.Fatalf("refused sends left records: %d -> %d", before, after)
	}

	// find_cats and whoami.relations
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": "tool find_cats {}\ntool whoami {}"}, nil)
	unesc := func(s string) string { return strings.NewReplacer(`\"`, `"`, `\n`, "\n").Replace(s) }
	eventually(t, "find_cats", func() bool { return strings.Contains(unesc(c.transcript(ann.ID)), `"permissions"`) })
	tr = unesc(c.transcript(ann.ID))
	for _, want := range []string{`"relation":"sibling"`, `"relation":"parent"`, `"relation":"other"`, `"can_message":true`, `"can_message":false`, `"siblings"`, `"parent"`} {
		if !strings.Contains(tr, want) {
			t.Fatalf("find_cats/whoami output lacks %s", want)
		}
	}

	// rate cap: 10 messages per sender per minute, the rest is refused without a record
	var script []string
	for i := 0; i < 12; i++ {
		script = append(script, fmt.Sprintf(`tool send_message {"to":"Bob","text":"spam %d"}`, i))
	}
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": strings.Join(script, "\n")}, nil)
	eventually(t, "rate cap", func() bool { return strings.Contains(c.transcript(ann.ID), "slow down") })
	time.Sleep(300 * time.Millisecond)
	sent := 0
	for _, it := range c.catMessages(ann.ID, "limit=200").Items {
		if it.From.ID == ann.ID {
			sent++
		}
	}
	if sent != core.CatRateLimit {
		t.Fatalf("Ann has %d records, want exactly the cap %d", sent, core.CatRateLimit)
	}
}

func TestLoopGuard(t *testing.T) {
	c := newCats(t, "Cy", "Dot")
	cy, dot := c.kids["Cy"], c.kids["Dot"]
	pair := func() store.CatPair { p, _ := c.m.DB.GetCatPair(context.Background(), cy.ID, dot.ID); return p }
	steps := make([][2]string, core.CatLoopLimit)
	for i := range steps {
		if i%2 == 0 {
			steps[i] = [2]string{"Cy", "Dot"}
		} else {
			steps[i] = [2]string{"Dot", "Cy"}
		}
	}
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": chainTool(steps)}, nil)
	eventually(t, "pair paused", func() bool { return pair().Paused })
	p := pair()
	if p.Count != core.CatLoopLimit || p.FeedID == "" {
		t.Fatalf("pair %+v", p)
	}
	var open []store.FeedItem
	c.must("GET", "/feed?state=open", nil, &open)
	var loops []store.FeedItem
	for _, f := range open {
		if strings.Contains(f.Title, "look stuck in a loop") {
			loops = append(loops, f)
		}
	}
	if len(loops) != 1 || loops[0].ID != p.FeedID || loops[0].Kind != "question" || !strings.Contains(string(loops[0].Options), "Let them continue") ||
		!strings.Contains(string(loops[0].Options), "Keep paused") || !strings.Contains(loops[0].Body, "hop") {
		t.Fatalf("loop hairball: %+v", loops)
	}
	// the pause is recorded before the supervisor's poke is delivered, so wait for it
	eventually(t, "supervisor poked", func() bool { return strings.Contains(c.transcript(c.pv.ID), "look stuck in a loop") })

	// further sends are refused, and no second Hairball appears
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Dot","text":"again"}`}, nil)
	eventually(t, "refused", func() bool { return strings.Contains(c.transcript(cy.ID), "paused:") })
	c.must("GET", "/feed?state=open", nil, &open)
	n := 0
	for _, f := range open {
		if strings.Contains(f.Title, "look stuck in a loop") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d loop hairballs", n)
	}
	// a user message in Chat does not lift the pause
	if !pair().Paused {
		t.Fatal("pause lifted")
	}

	// Keep paused resolves the item and keeps the pause; Let them continue clears it (new loop item after re-trip is not needed here)
	c.must("POST", "/feed/"+p.FeedID+"/answer", map[string]string{"answer": "Let them continue"}, nil)
	if q := pair(); q.Paused || q.Count != 0 {
		t.Fatalf("after continue: %+v", q)
	}
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Dot","text":"back at it"}`}, nil)
	eventually(t, "send works again", func() bool { return pair().Count == 1 })

	// outside input resets the counter: a user message in Chat to either cat, a message from their Purrvisor
	c.must("POST", "/agents/"+dot.ID+"/messages", map[string]string{"text": "hello from the user"}, nil)
	eventually(t, "reset by user", func() bool { return pair().Count == 0 })
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Dot","text":"one more"}`}, nil)
	eventually(t, "counting", func() bool { return pair().Count == 1 })
	c.must("POST", "/agents/"+c.pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Cy","text":"carry on"}`}, nil)
	eventually(t, "reset by supervisor", func() bool { return pair().Count == 0 })
}

func TestLoopGuardKeepPaused(t *testing.T) {
	c := newCats(t, "Cy", "Dot")
	cy, dot := c.kids["Cy"], c.kids["Dot"]
	steps := make([][2]string, core.CatLoopLimit)
	for i := range steps {
		steps[i] = [2]string{[]string{"Cy", "Dot"}[i%2], []string{"Dot", "Cy"}[i%2]}
	}
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": chainTool(steps)}, nil)
	var p store.CatPair
	eventually(t, "paused", func() bool { p, _ = c.m.DB.GetCatPair(context.Background(), cy.ID, dot.ID); return p.Paused })
	c.must("POST", "/feed/"+p.FeedID+"/answer", map[string]string{"answer": "Keep paused"}, nil)
	if q, _ := c.m.DB.GetCatPair(context.Background(), cy.ID, dot.ID); !q.Paused {
		t.Fatal("Keep paused lifted the pause")
	}
}

// parent <-> child traffic is never paused or loop-counted
func TestHierarchyNeverPaused(t *testing.T) {
	c := newCats(t, "Kit")
	kit := c.kids["Kit"]
	steps := make([][2]string, 14) // 7 messages each way: over the loop limit, under the rate cap
	for i := range steps {
		steps[i] = [2]string{[]string{"Whiskers", "Kit"}[i%2], []string{"Kit", "Whiskers"}[i%2]}
	}
	c.must("POST", "/agents/"+c.pv.ID+"/messages", map[string]string{"text": chainTool(steps)}, nil)
	eventually(t, "all 14 delivered", func() bool { return len(c.catMessages(kit.ID, "kind=note&limit=200").Items) == 14 })
	if p, _ := c.m.DB.GetCatPair(context.Background(), c.pv.ID, kit.ID); p.Paused || p.Count != 0 {
		t.Fatalf("hierarchy pair tracked: %+v", p)
	}
	var open []store.FeedItem
	c.must("GET", "/feed?state=open", nil, &open)
	if len(open) != 0 {
		t.Fatalf("hairballs: %+v", open)
	}
}

func (e *env) upload(mime string, data []byte) string {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.url+"/api/v1/attachments", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer "+e.tok)
	req.Header.Set("Content-Type", mime)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ ID string }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ID == "" {
		e.t.Fatalf("upload: %v %d", err, resp.StatusCode)
	}
	return out.ID
}

func TestImagesInChat(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Pic", "account_id": acc.ID}, &ag)
	if !ag.SupportsImages {
		t.Fatalf("fake provider should support images: %+v", ag)
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	img1, img2 := e.upload("image/png", png), e.upload("image/jpeg", []byte("\xff\xd8\xff\xe0jpegdata"))

	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "what is this?", "attachments": []string{img1, img2}}, nil)
	var msgs []store.Message
	eventually(t, "image delivered to the provider", func() bool {
		return strings.Contains(e.transcript(ag.ID), "images received: "+img1+"(image/png,72B) "+img2+"(image/jpeg,")
	})
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &msgs)
	var row store.Message
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(string(m.Content), img1) {
			row = m
		}
	}
	var blocks []map[string]any
	json.Unmarshal(row.Content, &blocks)
	if len(blocks) != 3 || blocks[0]["type"] != "text" || blocks[0]["text"] != "what is this?" ||
		blocks[1]["type"] != "image" || blocks[1]["attachment_id"] != img1 || blocks[2]["attachment_id"] != img2 {
		t.Fatalf("transcript row: %s", row.Content)
	}

	// an image alone is fine: no text block, a prompt for the model anyway
	eventually(t, "idle", func() bool { e.must("GET", "/agents/"+ag.ID, nil, &ag); return ag.Status == "idle" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"attachments": []string{img1}}, nil)
	eventually(t, "image-only turn", func() bool { return strings.Contains(e.transcript(ag.ID), "See the attached image(s).") })

	// a message sent mid-turn is queued and keeps its images
	eventually(t, "idle again", func() bool { e.must("GET", "/agents/"+ag.ID, nil, &ag); return ag.Status == "idle" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "sleep 600"}, nil)
	eventually(t, "working", func() bool { e.must("GET", "/agents/"+ag.ID, nil, &ag); return ag.Status == "working" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "queued with image", "attachments": []string{img2}}, nil)
	eventually(t, "queued image delivered", func() bool {
		return strings.Contains(e.transcript(ag.ID), "images received: "+img2+"(image/jpeg") && strings.Contains(e.transcript(ag.ID), "You said: queued with image")
	})

	// limits and errors
	type errBody struct {
		Error struct{ Code, Message string }
	}
	check := func(name string, body map[string]any, wantCode, wantMsg string) {
		t.Helper()
		var eb errBody
		if code := e.do("POST", "/agents/"+ag.ID+"/messages", body, &eb); code != 400 || eb.Error.Code != wantCode || !strings.Contains(eb.Error.Message, wantMsg) {
			t.Fatalf("%s: %d %+v", name, code, eb)
		}
	}
	six := []string{img1, img1, img1, img1, img1, img1}
	check("too many", map[string]any{"text": "x", "attachments": six}, "bad_request", "at most 5")
	check("unknown id", map[string]any{"text": "x", "attachments": []string{"nope"}}, "bad_request", "unknown attachment")
	check("not an image", map[string]any{"text": "x", "attachments": []string{e.upload("text/plain", []byte("hello"))}}, "bad_request", "only png, jpeg, gif and webp")
	check("too big", map[string]any{"text": "x", "attachments": []string{e.upload("image/png", make([]byte, core.MaxChatImageBytes+1))}}, "bad_request", "larger than 5 MB")
	check("empty", map[string]any{"text": " "}, "bad_request", "empty message")

	// slash commands ignore attachments
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "/status", "attachments": []string{img1}}, nil)

	// a provider that cannot take images is refused, not silently dropped
	var acc2 store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "noimg"}, &acc2)
	var ag2 store.Agent
	e.must("POST", "/agents", map[string]any{"name": "NoPic", "account_id": acc2.ID}, &ag2)
	if _, err := e.m.DB.ExecContext(context.Background(), `UPDATE provider_account SET protocol='acp-none' WHERE id=?`, acc2.ID); err != nil {
		t.Fatal(err)
	}
	e.must("GET", "/agents/"+ag2.ID, nil, &ag2)
	if ag2.SupportsImages {
		t.Fatal("supports_images should be false")
	}
	var eb errBody
	if code := e.do("POST", "/agents/"+ag2.ID+"/messages", map[string]any{"text": "x", "attachments": []string{img1}}, &eb); code != 400 || eb.Error.Code != "images_unsupported" {
		t.Fatalf("unsupported: %d %+v", code, eb)
	}
}

func TestCancelAlwaysLeavesWorking(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Stuck", "account_id": acc.ID}, &ag)
	status := func() store.Agent { var a store.Agent; e.must("GET", "/agents/"+ag.ID, nil, &a); return a }

	// "working" with no turn behind it (what a restart or a lost process leaves): cancel resets it, and is idempotent
	e.m.DB.SetAgentStatus(context.Background(), ag.ID, "working", "")
	e.must("POST", "/agents/"+ag.ID+"/cancel", nil, nil)
	if a := status(); a.Status != "idle" || a.StatusText != "cancelled" {
		t.Fatalf("after cancel: %+v", a)
	}
	e.must("POST", "/agents/"+ag.ID+"/cancel", nil, nil)
	if status().Status != "idle" {
		t.Fatal("second cancel changed the status")
	}
	var msgs []store.Message
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &msgs)
	n := 0
	for _, m := range msgs {
		if strings.Contains(string(m.Content), "Turn cancelled.") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one cancel note, got %d", n)
	}

	// a real running turn is interrupted and its queue dropped
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "sleep 20000"}, nil)
	eventually(t, "working", func() bool { return status().Status == "working" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say queued"}, nil)
	start := time.Now()
	e.must("POST", "/agents/"+ag.ID+"/cancel", nil, nil)
	if a := status(); a.Status != "idle" || time.Since(start) > 3*time.Second {
		t.Fatalf("after cancelling a turn: %+v (%v)", a, time.Since(start))
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(e.transcript(ag.ID), "assistant: [{\"text\":\"queued\"") || status().Status != "idle" {
		t.Fatal("queued prompt ran after cancel")
	}
}

func TestMain(m *testing.M) {
	if os.Getenv(fakeollama.EnvVar) == "1" { // this binary doubles as the fake ollama server
		fakeollama.Main()
		return
	}
	if os.Getenv(secretHelperEnv) == "1" && len(os.Args) > 1 && os.Args[1] == "secret" { // ... and as `meowstro secret`
		os.Exit(secretcli.Main(os.Args[2:]))
	}
	testenv.Clean() // a cat's git env would otherwise override the worktrees' hooksPath and trailer
	http.DefaultClient.Transport = meshTap{http.DefaultTransport}
	os.Exit(m.Run())
}

func freeLocalHost() string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func fakeOllamaBinary(t *testing.T) string {
	exe, _ := os.Executable()
	p := filepath.Join(t.TempDir(), "ollama")
	os.WriteFile(p, []byte("#!/bin/sh\n"+fakeollama.EnvVar+"=1 exec '"+exe+"' \"$@\"\n"), 0o755)
	return p
}

func TestLocalModel(t *testing.T) {
	e := newEnv(t)
	var fakeAcc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &fakeAcc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": fakeAcc.ID}, &pv)

	type status struct {
		AccountID     *string `json:"account_id"`
		State         string  `json:"state"`
		Model         string  `json:"model"`
		StartedByUs   bool    `json:"started_by_us"`
		IdleStopInSec int     `json:"idle_stop_in_secs"`
		Error         string  `json:"error"`
	}
	get := func() status { var s status; e.must("GET", "/local-model", nil, &s); return s }

	// no account: inert, the tool is not offered, nothing starts
	if s := get(); s.AccountID != nil || s.State != "stopped" {
		t.Fatalf("status without account: %+v", s)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool local_llm {"prompt":"hi"}`}, nil)
	eventually(t, "tool not offered", func() bool { return strings.Contains(e.transcript(pv.ID), "unknown tool, not allowed") })
	var eb struct {
		Error struct{ Code, Message string }
	}
	if code := e.do("POST", "/local-model/start", nil, &eb); code != 400 || !strings.Contains(eb.Error.Message, "no local model account") {
		t.Fatalf("start without account: %d %+v", code, eb)
	}

	// the account: provider ollama, no login, settings in the account
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "label": "Local", "command": fakeOllamaBinary(t),
		"settings": map[string]any{"model": "qwen3:4b-instruct", "idle_stop_secs": 1}}, &acc)
	if acc.Protocol != "local-llm" || len(acc.Nodes) != 1 || acc.Nodes[0].Status != "ready" {
		t.Fatalf("account %+v", acc)
	}
	if s := get(); s.AccountID == nil || *s.AccountID != acc.ID || s.State != "stopped" || s.Model != "qwen3:4b-instruct" {
		t.Fatalf("status with account (nothing started yet): %+v", s)
	}
	// cats cannot run on it, explicitly or by default
	if code := e.do("POST", "/agents", map[string]any{"name": "Nope", "account_id": acc.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "not an agent harness") {
		t.Fatalf("spawn on local model: %d %+v", code, eb)
	}

	// the tool: lazy start, answer, idle stop
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool local_llm {"prompt":"summarize this","max_tokens":64}`}, nil)
	eventually(t, "local answer", func() bool {
		return strings.Contains(e.transcript(pv.ID), "fake reply to: summarize this (num_predict 64)")
	})
	if s := get(); s.State != "ready" || !s.StartedByUs {
		t.Fatalf("status after a call: %+v", s)
	}
	eventually(t, "idle stop", func() bool { return get().State == "stopped" })

	// manual start and stop
	var s status
	e.must("POST", "/local-model/start", nil, &s)
	if s.State != "ready" || !s.StartedByUs {
		t.Fatalf("start: %+v", s)
	}
	e.must("POST", "/local-model/stop", nil, &s)
	if s.State != "stopped" {
		t.Fatalf("stop: %+v", s)
	}
	evs, _ := e.m.DB.ListEvents(context.Background(), 0, 2000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "local_model.state" {
			n++
		}
	}
	if n < 4 {
		t.Fatalf("want local_model.state events, got %d", n)
	}

	// a model that is not installed says so, and nothing else is used instead
	e.must("PATCH", "/accounts/"+acc.ID, map[string]any{"settings": map[string]any{"model": "missing:model", "idle_stop_secs": 1}}, nil)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool local_llm {"prompt":"x"}`}, nil)
	eventually(t, "missing model", func() bool { return strings.Contains(e.transcript(pv.ID), "ollama pull missing:model") })

	// removing the account stops the server we started
	e.must("POST", "/local-model/start", nil, &s)
	e.must("DELETE", "/accounts/"+acc.ID, nil, nil)
	if s := get(); s.State != "stopped" || s.AccountID != nil {
		t.Fatalf("after removing the account: %+v", s)
	}
}

func TestLocalModelSetupAndPull(t *testing.T) {
	// ollama is on PATH (the fake) in this test only
	bin := fakeOllamaBinary(t)
	t.Setenv("PATH", filepath.Dir(bin)+":"+os.Getenv("PATH"))
	e := newEnv(t)
	var eb struct {
		Error struct{ Code, Message string }
	}
	type pull struct {
		Model, State, Error string
		Completed, Total    int64
	}
	var setup struct {
		Binary struct {
			Found       bool
			Path        string
			InstallHint string `json:"install_hint"`
		}
		Models []struct {
			Name      string
			SizeBytes int64 `json:"size_bytes"`
			Installed bool
		}
		Suggested []struct {
			Name      string
			SizeGB    float64 `json:"size_gb"`
			Installed bool
		}
		State string
		Pull  *pull
	}
	// no account yet: setup still works and lists the installed models
	e.must("GET", "/local-model/setup", nil, &setup)
	if !setup.Binary.Found || setup.Binary.Path != bin || setup.Binary.InstallHint != "brew install ollama" ||
		len(setup.Models) != 1 || setup.Models[0].Name != "qwen3:4b-instruct" || !setup.Models[0].Installed ||
		setup.Suggested[0].Name != "qwen3:4b-instruct" || !setup.Suggested[0].Installed || setup.Pull != nil {
		t.Fatalf("setup: %+v", setup)
	}
	var st struct {
		AccountID *string `json:"account_id"`
	}
	e.must("GET", "/local-model", nil, &st)
	if st.AccountID != nil {
		t.Fatal("setup must not create an account")
	}

	// pull: 202, progress events, done
	var p pull
	if code := e.do("POST", "/local-model/pull", map[string]string{"model": "tiny:model"}, &p); code != 202 || p.State != "pulling" || p.Model != "tiny:model" {
		t.Fatalf("pull: %d %+v", code, p)
	}
	if code := e.do("POST", "/local-model/pull", map[string]string{"model": "other:model"}, &eb); code != 409 {
		t.Fatalf("second pull: %d %+v", code, eb)
	}
	eventually(t, "pull done", func() bool {
		e.must("GET", "/local-model/setup", nil, &setup)
		return setup.Pull != nil && setup.Pull.State == "done"
	})
	has := false
	for _, m := range setup.Models {
		has = has || m.Name == "tiny:model"
	}
	if !has {
		t.Fatalf("pulled model not installed: %+v", setup.Models)
	}
	evs, _ := e.m.DB.ListEvents(context.Background(), 0, 2000)
	var progress, done int
	for _, ev := range evs {
		if ev.Type != "local_model.pull" {
			continue
		}
		var pl pull
		json.Unmarshal(ev.Payload, &pl)
		if pl.State == "pulling" {
			progress++
		}
		if pl.State == "done" && pl.Model == "tiny:model" {
			done++
		}
	}
	if progress < 1 || done != 1 {
		t.Fatalf("local_model.pull events: %d pulling, %d done", progress, done)
	}

	// cancel, and nothing to cancel
	if code := e.do("DELETE", "/local-model/pull", nil, &eb); code != 409 && code != 404 {
		t.Fatalf("cancel with a finished pull: %d", code)
	}
	e.must("POST", "/local-model/pull", map[string]string{"model": "slow:model"}, nil)
	var cp pull
	e.must("DELETE", "/local-model/pull", nil, &cp)
	if cp.State != "error" || cp.Error != "cancelled" {
		t.Fatalf("cancel: %+v", cp)
	}
	if code := e.do("POST", "/local-model/pull", map[string]string{"model": ""}, &eb); code != 400 {
		t.Fatalf("empty model: %d", code)
	}

	// the account path: validated, then created without a login
	if code := e.do("POST", "/accounts", map[string]any{"provider": "ollama", "label": "L"}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "settings.model") {
		t.Fatalf("no model: %d %+v", code, eb)
	}
	if code := e.do("POST", "/accounts", map[string]any{"provider": "ollama", "protocol": "claude-headless", "label": "L", "settings": map[string]any{"model": "qwen3:4b"}}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "local-llm") {
		t.Fatalf("wrong protocol: %d %+v", code, eb)
	}
	if code := e.do("POST", "/accounts", map[string]any{"provider": "claude", "protocol": "local-llm", "label": "L", "settings": map[string]any{"model": "x"}}, &eb); code != 400 {
		t.Fatalf("local-llm on another provider: %d", code)
	}
	var acc store.Account
	// the add flow sends no label: the backend names the account itself
	var unnamed store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "protocol": "local-llm", "settings": map[string]any{"model": "tiny:model"}}, &unnamed)
	if unnamed.Label != "Local model" {
		t.Fatalf("default label: %q", unnamed.Label)
	}
	e.must("DELETE", "/accounts/"+unnamed.ID, nil, nil)
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "protocol": "local-llm", "label": "Local", "settings": map[string]any{"model": "tiny:model"}}, &acc)
	if acc.Protocol != "local-llm" || len(acc.Nodes) != 1 || acc.Nodes[0].Status != "ready" || !strings.Contains(string(acc.Settings), "tiny:model") {
		t.Fatalf("account: %+v", acc)
	}
	var s2 struct {
		AccountID *string `json:"account_id"`
		Model     string
	}
	e.must("GET", "/local-model", nil, &s2)
	if s2.AccountID == nil || s2.Model != "tiny:model" {
		t.Fatalf("status: %+v", s2)
	}
}

func TestSwitchAccount(t *testing.T) {
	e := newEnv(t)
	mkAcc := func(provider, label string) store.Account {
		var a store.Account
		body := map[string]any{"provider": provider, "label": label}
		if provider == "claude" {
			body["token"] = "x" // a token makes the account ready without a login
		}
		e.must("POST", "/accounts", body, &a)
		return a
	}
	accA, accB := mkAcc("fake", "Acc A"), mkAcc("fake", "Acc B")
	claudeAcc := mkAcc("claude", "Claude C")
	var cat struct {
		ID           string `json:"id"`
		AccountID    string `json:"account_id"`
		AccountLabel string `json:"account_label"`
		WorktreePath string `json:"worktree_path"`
		Settings     map[string]any
	}
	e.must("POST", "/agents", map[string]any{"name": "Switchy", "account_id": accA.ID}, &cat)
	var eb struct {
		Error struct{ Code, Message string }
	}
	sessions := func() int {
		var n int
		e.m.DB.QueryRow(`SELECT COUNT(*) FROM session WHERE agent_id=?`, cat.ID).Scan(&n)
		return n
	}

	// some history, then 400s and the no-op change nothing
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "remember the number 42"}, nil)
	eventually(t, "first answer", func() bool { return strings.Contains(e.transcript(cat.ID), "You said: remember the number 42") })
	eventually(t, "idle", func() bool { e.must("GET", "/agents/"+cat.ID, nil, &cat); return cat.AccountID == accA.ID })
	before := sessions()
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": "nope"}, &eb); code != 400 {
		t.Fatalf("unknown account: %d", code)
	}
	orphan, _ := e.m.DB.CreateAccount(context.Background(), store.Account{Provider: "fake", Protocol: "fake", Label: "Elsewhere"})
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": orphan.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "account not available on this node") {
		t.Fatalf("account not on this node: %d %+v", code, eb)
	}
	var loggedOut store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "claude", "label": "Claude not logged in"}, &loggedOut)
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": loggedOut.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, `account "Claude not logged in" is not ready on this node`) {
		t.Fatalf("account not ready: %d %+v", code, eb)
	}
	local := mkLocalAccount(t, e)
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": local.ID}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "not an agent harness") {
		t.Fatalf("local-llm account: %d %+v", code, eb)
	}
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accA.ID}, &cat); code != 200 || cat.AccountID != accA.ID || sessions() != before {
		t.Fatalf("same account must be a no-op: %d sessions %d->%d", code, before, sessions())
	}

	// a working cat is not switched (and not cancelled)
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "sleep 1500"}, nil)
	eventually(t, "working", func() bool {
		e.must("GET", "/agents/"+cat.ID, nil, &cat)
		return cat.AccountID != "" && e.status(cat.ID) == "working"
	})
	if code := e.do("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accB.ID}, &eb); code != 409 || !strings.Contains(eb.Error.Message, "stop the cat first") {
		t.Fatalf("switch while working: %d %+v", code, eb)
	}
	eventually(t, "idle again", func() bool { return e.status(cat.ID) == "idle" })
	if strings.Contains(e.transcript(cat.ID), "Turn cancelled") {
		t.Fatal("the turn must not be cancelled implicitly")
	}

	// switch: account follows, new session, system note, model kept when valid for the provider
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"settings": map[string]any{"model": "bogus-model", "effort": "high"}}, nil)
	before = sessions()
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accB.ID}, &cat)
	if cat.AccountID != accB.ID || cat.AccountLabel == "" || cat.AccountLabel == accA.Label || sessions() != before+1 {
		t.Fatalf("switch: %+v sessions %d->%d", cat, before, sessions())
	}
	if tr := e.transcript(cat.ID); !strings.Contains(tr, "Switched from Acc A (fake) to Acc B (fake).") || strings.Contains(tr, "Model reset") {
		t.Fatalf("system note: %s", tr)
	}
	// the first turn carries a recap, the second does not
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "what number?"}, nil)
	eventually(t, "recap turn", func() bool {
		return strings.Contains(e.transcript(cat.ID), "what number?") && strings.Count(e.transcript(cat.ID), "You said: ") >= 3
	})
	tr := e.transcript(cat.ID)
	if !strings.Contains(tr, "you were continued from another session") || !strings.Contains(tr, "user: remember the number 42") ||
		!strings.Contains(tr, "Continue from here; the user's new message follows:") {
		t.Fatalf("recap missing in the first prompt after the switch: %s", tr)
	}
	n := strings.Count(tr, "you were continued from another session")
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "and again?"}, nil)
	eventually(t, "second turn", func() bool { return strings.Contains(e.transcript(cat.ID), "You said: and again?") })
	if strings.Count(e.transcript(cat.ID), "you were continued from another session") != n {
		t.Fatal("the recap must only be sent on the first turn after the switch")
	}

	// a model the new provider does not offer is reset, and the note says so
	cat.Settings = nil // decoding into a non-nil map would merge with the old keys
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": claudeAcc.ID}, &cat)
	if cat.AccountID != claudeAcc.ID || cat.Settings["model"] != nil || cat.Settings["effort"] != nil {
		t.Fatalf("model must be reset: %+v", cat)
	}
	if tr := e.transcript(cat.ID); !strings.Contains(tr, "Switched from Acc B (fake) to Claude C (claude). Model reset to default.") {
		t.Fatalf("note: %s", tr)
	}

	// a full Claude model id survives a switch to a Claude account
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": accA.ID}, nil)
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"settings": map[string]any{"model": "claude-sonnet-4-5"}}, nil)
	cat.Settings = nil
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"account_id": claudeAcc.ID}, &cat)
	if cat.Settings["model"] != "claude-sonnet-4-5" {
		t.Fatalf("full claude model id must be kept: %+v", cat.Settings)
	}

	// the /account slash command goes through the same switch: note, new session, recap, working check
	if code := e.do("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "/account Nobody"}, &eb); code != 400 || !strings.Contains(eb.Error.Message, `unknown account "Nobody"`) {
		t.Fatalf("/account unknown: %d %+v", code, eb)
	}
	before = sessions()
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "/account " + accB.Label}, nil)
	if sessions() != before+1 || e.accountOf(cat.ID) != accB.ID {
		t.Fatalf("/account did not switch: sessions %d->%d", before, sessions())
	}
	if tr := e.transcript(cat.ID); !strings.Contains(tr, "Switched from Claude C (claude) to Acc B (fake).") || !strings.Contains(tr, "Switched to Acc B (new session).") {
		t.Fatalf("/account note: %s", tr)
	}
	n = strings.Count(e.transcript(cat.ID), "you were continued from another session")
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "after the slash switch"}, nil)
	eventually(t, "recap after /account", func() bool { return strings.Count(e.transcript(cat.ID), "you were continued from another session") > n })
	e.must("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "sleep 1500"}, nil)
	eventually(t, "working again", func() bool { return e.status(cat.ID) == "working" })
	if code := e.do("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "/account " + accA.Label}, &eb); code != 409 || !strings.Contains(eb.Error.Message, "stop the cat first") {
		t.Fatalf("/account while working: %d %+v", code, eb)
	}
	eventually(t, "idle", func() bool { return e.status(cat.ID) == "idle" })
}

func (e *env) accountOf(agentID string) string {
	var a struct {
		AccountID string `json:"account_id"`
	}
	e.must("GET", "/agents/"+agentID, nil, &a)
	return a.AccountID
}

func (e *env) status(agentID string) string {
	var a struct{ Status string }
	e.must("GET", "/agents/"+agentID, nil, &a)
	return a.Status
}

func mkLocalAccount(t *testing.T, e *env) store.Account {
	var a store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "ollama", "label": "Local", "settings": map[string]any{"model": "m"}}, &a)
	return a
}

func TestTranscriptPaging(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Pager", "account_id": acc.ID}, &ag)
	for i := 1; i <= 12; i++ { // each note is one transcript message
		e.m.SystemNote(context.Background(), ag, fmt.Sprintf("note %d", i))
	}
	get := func(q string) ([]store.Message, string, int) {
		req, _ := http.NewRequest("GET", e.url+"/api/v1/agents/"+ag.ID+"/messages"+q, nil)
		req.Header.Set("Authorization", "Bearer "+e.tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var ms []store.Message
		if resp.StatusCode == 200 {
			json.NewDecoder(resp.Body).Decode(&ms)
		}
		return ms, resp.Header.Get("X-Has-More-Before"), resp.StatusCode
	}
	seqs := func(ms []store.Message) []int {
		var o []int
		for _, m := range ms {
			o = append(o, m.Seq)
		}
		return o
	}
	all, hdr, _ := get("")
	if len(all) != 12 || hdr != "" {
		t.Fatalf("no limit: %d messages, header %q", len(all), hdr)
	}
	first := all[0].Seq
	// newest limit, oldest first
	ms, hdr, _ := get("?limit=5")
	if len(ms) != 5 || ms[4].Seq != all[11].Seq || ms[0].Seq != all[7].Seq || hdr != "true" {
		t.Fatalf("newest 5: %v header %q", seqs(ms), hdr)
	}
	// walk back with before_seq to the start
	var walked []int
	cursor := ms[0].Seq
	for i := 0; i < 5; i++ {
		page, more, _ := get(fmt.Sprintf("?limit=5&before_seq=%d", cursor))
		if len(page) == 0 {
			t.Fatal("empty page while walking back")
		}
		walked = append(seqs(page), walked...)
		cursor = page[0].Seq
		if more == "false" {
			if page[0].Seq != first {
				t.Fatalf("has_more_before false before the start: %v", seqs(page))
			}
			break
		}
		if more != "true" {
			t.Fatalf("header %q", more)
		}
	}
	if len(walked) != 7 || walked[0] != first {
		t.Fatalf("walk back: %v", walked)
	}
	// the whole thing fits: header false
	if ms, hdr, _ := get("?limit=500"); len(ms) != 12 || hdr != "false" {
		t.Fatalf("limit 500: %d %q", len(ms), hdr)
	}
	// before_seq without limit and after_seq keep their meaning
	if ms, _, _ := get(fmt.Sprintf("?before_seq=%d", all[3].Seq)); len(ms) != 3 {
		t.Fatalf("before_seq only: %v", seqs(ms))
	}
	if ms, hdr, _ := get(fmt.Sprintf("?after_seq=%d", all[9].Seq)); len(ms) != 2 || hdr != "" {
		t.Fatalf("after_seq: %v %q", seqs(ms), hdr)
	}
	if ms, hdr, _ := get(fmt.Sprintf("?after_seq=%d&limit=3", all[1].Seq)); len(ms) != 3 || ms[0].Seq != all[2].Seq || hdr != "true" {
		t.Fatalf("after_seq+limit (forward page): %v %q", seqs(ms), hdr)
	}
	for _, q := range []string{"?limit=0", "?limit=501", "?limit=x", "?before_seq=-1", "?after_seq=abc"} {
		if _, _, code := get(q); code != 400 {
			t.Fatalf("%s -> %d, want 400", q, code)
		}
	}
}

func TestDeleteProject(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	var gone, keep store.Project
	e.must("POST", "/projects", map[string]any{"name": "gone"}, &gone)
	e.must("POST", "/projects", map[string]any{"name": "keep"}, &keep)
	var kit, pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": gone.ID, "account_id": acc.ID}, &kit)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{gone.ID, keep.ID}, "account_id": acc.ID}, &pv)
	var item store.CanvasItem
	e.must("POST", "/projects/"+gone.ID+"/canvas/items", map[string]any{"type": "note", "w": 10, "h": 10}, &item)
	repo := filepath.Join(e.m.Cfg.DataDir, "repos", "gone.git")
	work := filepath.Join(e.m.Cfg.DataDir, "work", "gone")
	if kit.WorktreePath != filepath.Join(work, core.DirName(kit.Name)) {
		t.Fatalf("worktree %q, want work/gone/%s (names, not ids)", kit.WorktreePath, kit.Name)
	}
	if kit.WorktreePath == "" || !exists(kit.WorktreePath) || !exists(repo) {
		t.Fatalf("setup: worktree %q repo %q", kit.WorktreePath, repo)
	}

	if code := e.do("DELETE", "/projects/"+gone.ID, nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete: got %d", code)
	}
	if code := e.do("GET", "/projects/"+gone.ID, nil, nil); code != http.StatusNotFound {
		t.Fatalf("deleted project still readable: %d", code)
	}
	if code := e.do("DELETE", "/projects/"+gone.ID, nil, nil); code != http.StatusNotFound {
		t.Fatalf("second delete: got %d", code)
	}
	if code := e.do("DELETE", "/projects/nope", nil, nil); code != http.StatusNotFound {
		t.Fatalf("unknown id: got %d", code)
	}
	if code := e.do("GET", "/projects/"+keep.ID, nil, nil); code != http.StatusOK {
		t.Fatalf("other project: got %d", code)
	}

	if k, err := e.m.DB.GetAgent(ctx, kit.ID); err != nil || k.ProjectID != "" || k.EndedAt == 0 {
		t.Fatalf("kitten should be archived without a project: %+v %v", k, err)
	}
	if p, err := e.m.DB.GetAgent(ctx, pv.ID); err != nil || p.EndedAt != 0 || len(p.ProjectIDs) != 1 || p.ProjectIDs[0] != keep.ID {
		t.Fatalf("purrvisor should keep running with only the other project: %+v %v", p, err)
	}
	for _, path := range []string{kit.WorktreePath, repo, work} {
		if exists(path) {
			t.Errorf("%s still on disk", path)
		}
	}
	var published int
	e.m.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM event WHERE type='project.deleted' AND project_id=?`, gone.ID).Scan(&published)
	if published != 1 {
		t.Errorf("project.deleted events: %d", published)
	}
}

func TestAgentContextLayers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	claude, err := e.m.NewAccount(ctx, store.Account{Provider: "claude", Label: "Claude test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	copilot, err := e.m.NewAccount(ctx, store.Account{Provider: "copilot", Label: "Copilot test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "ctx"}, &proj)
	e.must("PATCH", "/projects/"+proj.ID, map[string]any{"context": "PROJECT RULES"}, nil)

	var kit, cop store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": claude.ID, "context": "ROLE TEXT"}, &kit)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": copilot.ID}, &cop)
	if kit.WorktreePath == "" {
		t.Fatal("setup: no worktree")
	}
	big := strings.Repeat("é", 40000) // 80000 bytes: over the 64KB cap
	must := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must(filepath.Join(kit.WorktreePath, "AGENTS.md"), big)
	secret := filepath.Join(t.TempDir(), "secret")
	must(secret, "TOKEN=hunter2")
	if err := os.Symlink(secret, filepath.Join(kit.WorktreePath, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	// the claude process runs in the worktree, so its memory dir is keyed on that path
	home, err := e.m.AccountHome(ctx, claude.ID)
	if err != nil {
		t.Fatal(err)
	}
	// ... but Claude keys memory of a worktree on the repo's git common dir (shared by all cats of the project)
	gitRoot := func(wt string) string {
		out, err := exec.Command("git", "-C", wt, "rev-parse", "--git-common-dir").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	memDir := filepath.Join(home, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(gitRoot(kit.WorktreePath)), "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	must(filepath.Join(memDir, "notes.md"), "a note")
	must(filepath.Join(memDir, "MEMORY.md"), "the index")
	copHome, _ := e.m.AccountHome(ctx, copilot.ID)
	copMem := filepath.Join(copHome, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(cop.WorktreePath), "memory")
	os.MkdirAll(copMem, 0o755)
	must(filepath.Join(copMem, "MEMORY.md"), "not for copilot")

	var v core.ContextView
	e.must("GET", "/agents/"+kit.ID+"/context", nil, &v)
	byID := map[string]core.ContextLayer{}
	var ids []string
	total := 0
	for _, l := range v.Layers {
		byID[l.ID] = l
		ids = append(ids, l.ID)
		total += l.Bytes
	}
	if v.TotalBytes != total || v.EstTokens != total/4 {
		t.Fatalf("totals %d/%d for %d bytes", v.TotalBytes, v.EstTokens, total)
	}
	if want := []string{"base", "role", "project:" + proj.ID, "repo_file:AGENTS.md", "provider_memory:MEMORY.md", "provider_memory:notes.md"}; strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("layers %v, want %v", ids, want)
	}
	if base := byID["base"]; base.Kind != "node" || base.Delivery != "every turn" || !strings.HasPrefix(base.Text, "You are an agent managed by Meowstro") {
		t.Fatalf("base layer %+v", base)
	}
	if r := byID["role"]; !strings.Contains(r.Text, "ROLE TEXT") || r.Delivery != "every turn" {
		t.Fatalf("role layer %+v", r)
	}
	if p := byID["project:"+proj.ID]; p.Text != "# Project context: ctx\nPROJECT RULES" {
		t.Fatalf("project layer %q", p.Text)
	}
	agents := byID["repo_file:AGENTS.md"]
	if !agents.Truncated || agents.Bytes != len(big) || len(agents.Text) > 64<<10 || !utf8.ValidString(agents.Text) || agents.Delivery != "provider-native" || agents.Kind != "repo_file" {
		t.Fatalf("AGENTS.md layer: truncated %v bytes %d text %d", agents.Truncated, agents.Bytes, len(agents.Text))
	}
	if mem := byID["provider_memory:MEMORY.md"]; mem.Text != "the index" || mem.Kind != "provider_memory" || mem.Truncated {
		t.Fatalf("memory layer %+v", mem)
	}
	if _, ok := byID["repo_file:CLAUDE.md"]; ok {
		t.Fatal("a symlink that leaves the worktree must not be read")
	}
	if strings.Contains(string(mustJSON(t, v)), "hunter2") {
		t.Fatal("secret file leaked into the context view")
	}

	var cv core.ContextView
	e.must("GET", "/agents/"+cop.ID+"/context", nil, &cv)
	if cv.Layers[0].Delivery != "first message" {
		t.Fatalf("copilot delivery %q", cv.Layers[0].Delivery)
	}
	for _, l := range cv.Layers {
		if l.Kind == "provider_memory" {
			t.Fatalf("copilot has no memory layers, got %+v", l)
		}
	}
	if code := e.do("GET", "/agents/nope/context", nil, nil); code != http.StatusNotFound {
		t.Fatalf("unknown agent: got %d", code)
	}
}

func TestAgentContextRepoFilesPerProtocol(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	agy, err := e.m.NewAccount(ctx, store.Account{Provider: "agy", Label: "agy test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	cop, err := e.m.NewAccount(ctx, store.Account{Provider: "copilot", Label: "Copilot files test"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "files"}, &proj)
	var ag, cp store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": agy.ID}, &ag)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": cop.ID}, &cp)
	write := func(root, rel, s string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home, _ := e.m.AccountHome(ctx, agy.ID)
	write(home, ".gemini/GEMINI.md", "GLOBAL")
	write(ag.WorktreePath, "AGENTS.md", "AGENTS")
	write(ag.WorktreePath, "GEMINI.md", "GEMINI")
	write(ag.WorktreePath, "CLAUDE.md", "CLAUDE")
	write(ag.WorktreePath, ".agents/rules/always.md", "---\ntrigger: always_on\n---\nRULE A")
	write(ag.WorktreePath, ".agents/rules/manual.md", "---\ntrigger: manual\n---\nRULE M")
	write(ag.WorktreePath, ".agents/mcp_config.json", "{}")
	write(cp.WorktreePath, "AGENTS.md", "AGENTS")
	write(cp.WorktreePath, "CLAUDE.md", "CLAUDE")
	write(cp.WorktreePath, ".github/copilot-instructions.md", "COPILOT")
	write(cp.WorktreePath, ".github/instructions/go.instructions.md", "GO")
	write(cp.WorktreePath, "GEMINI.md", "not for copilot")

	ids := func(id string) []string {
		var v core.ContextView
		e.must("GET", "/agents/"+id+"/context", nil, &v)
		var out []string
		for _, l := range v.Layers {
			if l.Kind == "repo_file" {
				out = append(out, l.ID)
				if l.Delivery != "provider-native" {
					t.Fatalf("%s delivery %q", l.ID, l.Delivery)
				}
			}
		}
		return out
	}
	if got, want := ids(ag.ID), "repo_file:global:GEMINI.md,repo_file:AGENTS.md,repo_file:GEMINI.md,repo_file:.agents/rules/always.md"; strings.Join(got, ",") != want {
		t.Fatalf("agy repo files %v, want %s", got, want)
	}
	if got, want := ids(cp.ID), "repo_file:AGENTS.md,repo_file:CLAUDE.md,repo_file:.github/copilot-instructions.md,repo_file:.github/instructions/go.instructions.md"; strings.Join(got, ",") != want {
		t.Fatalf("copilot repo files %v, want %s", got, want)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestMergeApprovalReleasesMerge(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool spawn_agent {"project":"p1","task":"say hi","name":"Kid","enabled_toys":[]}`}, &pv)
	var kid store.Agent
	eventually(t, "kid spawned", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?project_id="+proj.ID, nil, &kids)
		for _, k := range kids {
			if k.Name == "Kid" {
				kid = k
			}
		}
		return kid.ID != ""
	})
	eventually(t, "kid worktree", func() bool { // the list view has no worktree path; the worktree appears while the kitten spawns
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		return kid.WorktreePath != ""
	})
	eventually(t, "kid idle", func() bool { return e.status(kid.ID) == "idle" && e.status(pv.ID) == "idle" })
	merge := func() {
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool merge_agent_work {"agent":"Kid"}`}, nil)
	}
	openMerges := func() []store.FeedItem {
		var all, out []store.FeedItem
		e.must("GET", "/feed?state=open", nil, &all)
		for _, f := range all {
			if f.Kind == "diff" && strings.Contains(string(f.DiffRef), `"action":"merge"`) {
				out = append(out, f)
			}
		}
		return out
	}
	mainHas := func(file string) bool {
		p, err := e.m.DB.GetProject(context.Background(), proj.ID)
		if err != nil || len(p.Replicas) == 0 || p.Replicas[0].RepoPath == "" {
			t.Fatalf("project repo path: %+v %v", p.Replicas, err)
		}
		out, err := exec.Command("git", "-C", p.Replicas[0].RepoPath, "show", "main:"+file).CombinedOutput()
		return err == nil && len(out) > 0
	}

	// 1. no can_merge: a hairball for the kitten, recording who asked; a repeated call returns the same one
	os.WriteFile(filepath.Join(kid.WorktreePath, "one.txt"), []byte("1\n"), 0o644)
	merge()
	eventually(t, "merge request", func() bool { return len(openMerges()) == 1 })
	first := openMerges()[0]
	if !strings.Contains(string(first.DiffRef), pv.ID) {
		t.Fatalf("requester not recorded: %s", first.DiffRef)
	}
	eventually(t, "boss idle", func() bool { return e.status(pv.ID) == "idle" })
	merge()
	eventually(t, "second call answered", func() bool { return strings.Count(e.transcript(pv.ID), first.ID) >= 2 })
	if got := openMerges(); len(got) != 1 || got[0].ID != first.ID {
		t.Fatalf("duplicate call must return the same feed item: %+v", got)
	}
	if mainHas("one.txt") {
		t.Fatal("merged before approval")
	}

	// 2. Request changes: nothing merged, the Purrvisor is told
	e.must("POST", "/feed/"+first.ID+"/answer", map[string]string{"answer": "Request changes"}, nil)
	eventually(t, "boss told", func() bool { return strings.Contains(e.transcript(pv.ID), "The work was NOT merged") })
	if mainHas("one.txt") {
		t.Fatal("merged although changes were requested")
	}
	if strings.Contains(e.transcript(kid.ID), "User answered") {
		t.Fatal("the kitten must not be poked for a Purrvisor's merge request")
	}

	// 3. Approve: the merge happens and the Purrvisor gets the result
	eventually(t, "boss idle again", func() bool { return e.status(pv.ID) == "idle" })
	merge()
	eventually(t, "new merge request", func() bool { return len(openMerges()) == 1 })
	second := openMerges()[0]
	if second.ID == first.ID {
		t.Fatal("an answered request must not be reused")
	}
	e.must("POST", "/feed/"+second.ID+"/answer", map[string]string{"answer": "Approve"}, nil)
	eventually(t, "boss told of the merge", func() bool {
		return strings.Contains(e.transcript(pv.ID), "User approved; merged Kid's work into main")
	})
	if !mainHas("one.txt") {
		t.Fatal("approved work was not merged into main")
	}

	// 4. approving a request whose work is already merged reports nothing to merge
	os.WriteFile(filepath.Join(kid.WorktreePath, "two.txt"), []byte("2\n"), 0o644)
	eventually(t, "boss idle 3", func() bool { return e.status(pv.ID) == "idle" })
	merge()
	eventually(t, "third request", func() bool { return len(openMerges()) == 1 })
	third := openMerges()[0]
	e.must("POST", "/agents/"+kid.ID+"/merge", nil, nil) // merged by hand meanwhile
	e.must("POST", "/feed/"+third.ID+"/answer", map[string]string{"answer": "Approve"}, nil)
	eventually(t, "nothing to merge told", func() bool { return strings.Contains(e.transcript(pv.ID), "nothing to merge") })
}

func TestNodeStartBoop(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	var eb struct {
		Error struct{ Code, Message string }
	}

	// the API: create, validation, next_fire_at stays 0
	var b store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Check the cats", "agent_id": pv.ID, "source": "node_start", "config": map[string]any{}, "prompt": "see who needs to continue"}, &b)
	if b.Source != "node_start" || b.NextFireAt != 0 || !b.Enabled || string(b.Config) != "{}" {
		t.Fatalf("boop %+v", b)
	}
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": "bogus", "config": map[string]any{}}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "unknown boop source") {
		t.Fatalf("unknown source: %d %+v", code, eb)
	}
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": "node_start", "config": []int{1}}, &eb); code != 400 {
		t.Fatalf("bad config: %d", code)
	}
	// no time passes it by: the due loop never picks it up
	if due, _ := e.m.DB.DueBoops(context.Background(), store.Now()+1<<40); len(due) != 0 {
		t.Fatalf("node_start boops are never due by time: %+v", due)
	}

	// nothing fires by itself in tests; a node start fires it, every time
	if strings.Contains(e.transcript(pv.ID), "the node just started") {
		t.Fatal("fired without a start")
	}
	for i := 1; i <= 2; i++ {
		if n := e.m.FireStartBoops(); n != 1 {
			t.Fatalf("start %d fired %d", i, n)
		}
		eventually(t, "boop delivered", func() bool {
			return strings.Count(e.transcript(pv.ID), `Boop! \"Check the cats\": the node just started.`) >= 1 &&
				strings.Count(e.transcript(pv.ID), "see who needs to continue") >= i
		})
		eventually(t, "idle", func() bool { return e.status(pv.ID) == "idle" })
	}
	var got store.Boop
	e.must("GET", "/boops", nil, &[]store.Boop{})
	got, _ = e.m.DB.GetBoop(context.Background(), b.ID)
	if got.FireCount != 2 || got.LastFiredAt == 0 || got.NextFireAt != 0 {
		t.Fatalf("bookkeeping: %+v", got)
	}

	// pause stops it; resume starts it again; manual fire still works
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": false}, nil)
	if n := e.m.FireStartBoops(); n != 0 {
		t.Fatalf("paused boop fired %d", n)
	}
	e.must("POST", "/boops/"+b.ID+"/fire", nil, &got)
	if got.FireCount != 3 {
		t.Fatalf("manual fire: %+v", got)
	}
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": true}, &got)
	if got.NextFireAt != 0 || e.m.FireStartBoops() != 1 {
		t.Fatalf("resume: %+v", got)
	}

	// an archived cat is skipped and the boop says why
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Gone", "account_id": acc.ID}, &kid)
	var b2 store.Boop
	e.must("POST", "/boops", map[string]any{"name": "gone boop", "agent_id": kid.ID, "source": "node_start", "config": map[string]any{}, "prompt": "hi"}, &b2)
	e.must("DELETE", "/agents/"+kid.ID, nil, nil)
	e.m.FireStartBoops()
	if g, _ := e.m.DB.GetBoop(context.Background(), b2.ID); !strings.Contains(g.LastError, "archived") || g.FireCount != 0 {
		t.Fatalf("archived cat: %+v", g)
	}
}

func TestBoopToolsForCats(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Other", "account_id": acc.ID}, &other)
	ctx := context.Background()
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"prompt":"check the cats"}`}, nil)
	eventually(t, "boop created", func() bool { bs, _ := e.m.DB.ListBoops(ctx); return len(bs) == 1 })
	bs, _ := e.m.DB.ListBoops(ctx)
	if bs[0].AgentID != pv.ID || bs[0].Source != "node_start" || bs[0].Prompt != "check the cats" || bs[0].Name == "" {
		t.Fatalf("created boop %+v", bs[0])
	}
	// another cat cannot see or delete it
	e.must("POST", "/agents/"+other.ID+"/messages", map[string]string{"text": `tool delete_boop {"id":"` + bs[0].ID + `"}`}, nil)
	eventually(t, "refused", func() bool { return strings.Contains(e.transcript(other.ID), "no such boop of yours") })
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool list_boops {}`}, nil)
	eventually(t, "listed", func() bool { return strings.Contains(e.transcript(pv.ID), bs[0].ID) })
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool delete_boop {"id":"` + bs[0].ID + `"}`}, nil)
	eventually(t, "deleted", func() bool { b, _ := e.m.DB.ListBoops(ctx); return len(b) == 0 })
}

func TestOnceBoopsAreDeletedAfterFiring(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	ctx := context.Background()
	boops := func() []store.Boop { bs, _ := e.m.DB.ListBoops(ctx); return bs }

	// the tool: in_secs becomes a once schedule boop with the standard message; validation
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"in_secs":-5,"prompt":"bad"}`}, nil)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"in_secs":2,"prompt":"re-check CI"}`}, nil)
	eventually(t, "boop created", func() bool { return len(boops()) == 1 })
	b := boops()[0]
	var cfg struct {
		Kind string
		At   int64
	}
	json.Unmarshal(b.Config, &cfg)
	if b.Source != "schedule" || cfg.Kind != "once" || b.Name != "Boss wake-up" || b.NextFireAt != cfg.At || cfg.At < store.Now() || cfg.At > store.Now()+3000 {
		t.Fatalf("boop %+v cfg %+v", b, cfg)
	}
	if !strings.Contains(e.transcript(pv.ID), "in_secs must be positive") {
		eventually(t, "validation error", func() bool { return strings.Contains(e.transcript(pv.ID), "in_secs must be positive") })
	}

	// it fires once with the standard message and is then gone (and the UI is told)
	eventually(t, "fired", func() bool {
		return strings.Contains(e.transcript(pv.ID), `Boop! \"Boss wake-up\" was scheduled for you.`) && strings.Contains(e.transcript(pv.ID), "re-check CI")
	})
	eventually(t, "deleted after firing", func() bool { return len(boops()) == 0 })
	evs, _ := e.m.DB.ListEvents(ctx, 0, 5000)
	deleted := 0
	for _, ev := range evs {
		if ev.Type == "boop.deleted" && strings.Contains(string(ev.Payload), b.ID) {
			deleted++
		}
	}
	if deleted != 1 {
		t.Fatalf("boop.deleted events: %d", deleted)
	}

	// a once boop that cannot be delivered (archived cat) stays and says why
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Gone", "account_id": acc.ID}, &kid)
	var kb store.Boop
	e.must("POST", "/boops", map[string]any{"name": "late", "agent_id": kid.ID, "source": "schedule", "prompt": "x",
		"config": map[string]any{"kind": "once", "at": store.Now() + 1500}}, &kb)
	e.must("DELETE", "/agents/"+kid.ID, nil, nil)
	eventually(t, "failed once boop keeps its error", func() bool {
		g, err := e.m.DB.GetBoop(ctx, kb.ID)
		return err == nil && strings.Contains(g.LastError, "archived")
	})
	if g, _ := e.m.DB.GetBoop(ctx, kb.ID); g.FireCount != 0 || g.Enabled {
		t.Fatalf("failed once boop: %+v", g)
	}

	// DELETE /boops publishes boop.deleted and a manual fire leaves a once boop in place
	var mb store.Boop
	e.must("POST", "/boops", map[string]any{"name": "manual", "agent_id": pv.ID, "source": "schedule", "prompt": "y",
		"config": map[string]any{"kind": "once", "at": store.Now() + 3600_000}}, &mb)
	e.must("POST", "/boops/"+mb.ID+"/fire", nil, nil)
	if _, err := e.m.DB.GetBoop(ctx, mb.ID); err != nil {
		t.Fatal("a manual fire must not delete the boop")
	}
	e.must("DELETE", "/boops/"+mb.ID, nil, nil)
	evs, _ = e.m.DB.ListEvents(ctx, 0, 5000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "boop.deleted" && strings.Contains(string(ev.Payload), mb.ID) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("DELETE must publish boop.deleted, got %d", n)
	}
}

func TestAgyProviderAndAccount(t *testing.T) {
	e := newEnv(t)
	var ps []struct {
		ID      string
		Name    string
		Methods []struct{ ID string }
		Efforts []struct{ ID string }
	}
	e.must("GET", "/providers", nil, &ps)
	found := false
	for _, p := range ps {
		if p.ID == "agy" {
			found = p.Name == "Google Antigravity" && len(p.Methods) == 1 && p.Methods[0].ID == "login" && len(p.Efforts) == 7
		}
	}
	if !found {
		t.Fatalf("agy missing from the catalog: %+v", ps)
	}
	var acc struct{ ID, Provider, Protocol, Command string }
	e.must("POST", "/accounts", map[string]any{"provider": "agy", "label": "Google · personal"}, &acc)
	if acc.Protocol != "agy-cli" || acc.Command != "agy" {
		t.Fatalf("account %+v", acc)
	}
	var d struct{ Model string }
	if code := e.do("PUT", "/providers/agy/defaults", map[string]any{"kind": "agent", "effort": "xhigh"}, &d); code != 200 {
		t.Fatalf("defaults %d", code)
	}
}

func TestContextTokens(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "tok"}, &proj)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": "say hi\nusage 10 20 1000 5\nusage 4 6 2000 0"}, &ag)
	get := func() store.Agent {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a
	}
	eventually(t, "context size recorded", func() bool { return get().ContextTokens == 2004 })
	var ms []store.Message
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &ms)
	var usage []store.Message
	for _, m := range ms {
		if m.Role == "usage" {
			usage = append(usage, m)
		}
	}
	if len(usage) != 1 || !strings.Contains(string(usage[0].Content), `"context":2004`) || !strings.Contains(string(usage[0].Content), `"input":14`) ||
		!strings.Contains(string(usage[0].Content), `"model":"fake-model"`) || ms[len(ms)-1].Role != "usage" {
		t.Fatalf("usage messages %+v", usage)
	}
	if a := get(); a.TokensTotal != 10+20+1000+5+4+6+2000 {
		t.Fatalf("tokens_total %d", a.TokensTotal)
	}
	// a provider that reports nothing leaves the context size alone
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say quiet"}, nil)
	eventually(t, "quiet turn", func() bool { return strings.Contains(e.transcript(ag.ID), "quiet") && e.status(ag.ID) == "idle" })
	if a := get(); a.ContextTokens != 2004 {
		t.Fatalf("context %d", a.ContextTokens)
	}
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &ms)
	if n := strings.Count(e.transcript(ag.ID), `"usage"`); n > 1 {
		t.Fatalf("quiet turn added a usage message: %d", n)
	}
	// /compact: the provider reports the post-compact size; the ring follows without a new turn (a compact that reports
	// none keeps the old value, see store tests)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/compact"}, nil)
	eventually(t, "compact turn", func() bool { return e.status(ag.ID) == "idle" && strings.Contains(e.transcript(ag.ID), "/compact") })
	if a := get(); a.ContextTokens != 2004 {
		t.Fatalf("compact without a reported size must keep the context: %d", a.ContextTokens)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/compact\ncompacted 8988"}, nil)
	eventually(t, "post-compact size", func() bool { return get().ContextTokens == 8988 })
	// /new starts a fresh session: unknown again
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/new"}, nil)
	eventually(t, "reset", func() bool { return get().ContextTokens == 0 })
	if a := get(); a.TokensTotal != 3045 {
		t.Fatalf("tokens_total after /new %d", a.TokensTotal)
	}
}

func TestCopilotCredits(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "cred"}, &proj)
	var ag store.Agent
	// cumulative 2.5 credits after the first turn
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": "say one\ncredits 2500000000"}, &ag)
	get := func() store.Agent {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a
	}
	eventually(t, "first credits", func() bool { c := get().CreditsTotal; return c != nil && *c == 2.5 })
	usage := func() []string {
		var ms []store.Message
		e.must("GET", "/agents/"+ag.ID+"/messages", nil, &ms)
		var out []string
		for _, m := range ms {
			if m.Role == "usage" {
				out = append(out, string(m.Content))
			}
		}
		return out
	}
	if u := usage(); len(u) != 1 || !strings.Contains(u[0], `"credits":2.5`) {
		t.Fatalf("usage %v", u)
	}
	// a later turn reports the cumulative 3.0: this turn used 0.5
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say two\ncredits 3000000000"}, nil)
	eventually(t, "delta", func() bool { c := get().CreditsTotal; return c != nil && *c == 3.0 })
	if u := usage(); len(u) != 2 || !strings.Contains(u[1], `"credits":0.5`) {
		t.Fatalf("usage %v", u)
	}
	// not complete = unknown: no credits on the turn, total unchanged
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say three\ncredits 3500000000 partial"}, nil)
	eventually(t, "partial turn", func() bool { return len(usage()) == 3 })
	if u := usage(); strings.Contains(u[2], "credits") || *get().CreditsTotal != 3.0 {
		t.Fatalf("partial must be unknown: %v", u)
	}
	// the next complete figure covers the unknown turn too
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say four\ncredits 4000000000"}, nil)
	eventually(t, "recovered", func() bool { return len(usage()) == 4 })
	if u := usage(); !strings.Contains(u[3], `"credits":1`) || *get().CreditsTotal != 4.0 {
		t.Fatalf("usage %v", u)
	}
	// Copilot's lastCallInputTokens feeds the context ring; a turn without it keeps the previous value
	if get().ContextTokens != 0 {
		t.Fatalf("context before: %d", get().ContextTokens)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say five\ncredits 4500000000 ok 24978"}, nil)
	eventually(t, "context from lastCallInputTokens", func() bool { return get().ContextTokens == 24978 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say six\ncredits 5000000000"}, nil)
	eventually(t, "sixth turn", func() bool { return len(usage()) == 6 })
	if get().ContextTokens != 24978 {
		t.Fatalf("context must stay: %d", get().ContextTokens)
	}
	// a provider that reports the model's window (Copilot: maxPromptTokens) fills context_window; /new clears it
	if get().ContextWindow != 0 {
		t.Fatalf("window before: %d", get().ContextWindow)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say seven\nusage 100 10 900 0 872000"}, nil)
	eventually(t, "context window", func() bool { a := get(); return a.ContextWindow == 872000 && a.ContextTokens == 1000 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/new"}, nil)
	eventually(t, "window reset", func() bool { a := get(); return a.ContextWindow == 0 && a.ContextTokens == 0 })
}

func TestAttributionEmail(t *testing.T) {
	e := newEnv(t)
	var a struct{ Email, Default string }
	e.must("GET", "/attribution", nil, &a)
	if a.Email != "cats@meowstro.app" || a.Default != a.Email {
		t.Fatalf("default: %+v", a)
	}
	e.must("PUT", "/attribution", map[string]string{"email": "1+meowstro[bot]@users.noreply.github.com"}, &a)
	if a.Email != "1+meowstro[bot]@users.noreply.github.com" {
		t.Fatalf("set: %+v", a)
	}
	e.must("PUT", "/attribution", map[string]string{"email": ""}, &a)
	if a.Email != a.Default {
		t.Fatalf("reset: %+v", a)
	}
}

func TestGeneralContext(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "gc"}, &proj)
	e.must("PATCH", "/projects/"+proj.ID, map[string]any{"context": "PROJ RULES"}, nil)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "context": "ROLE TEXT"}, &pv)

	var g struct{ Text string }
	e.must("GET", "/settings/general-context", nil, &g)
	if g.Text != "" {
		t.Fatalf("unset: %q", g.Text)
	}
	layerIDs := func() []string {
		var v core.ContextView
		e.must("GET", "/agents/"+pv.ID+"/context", nil, &v)
		var ids []string
		for _, l := range v.Layers {
			ids = append(ids, l.ID)
		}
		return ids
	}
	want := func(ids ...string) string { return strings.Join(ids, ",") }
	if got := want(layerIDs()...); got != want("base", "purrvisor", "role", "project:"+proj.ID) {
		t.Fatalf("no general layer when unset: %s", got)
	}

	e.must("PUT", "/settings/general-context", map[string]string{"text": " \n\t"}, &g)
	if g.Text != "" || len(layerIDs()) != 4 {
		t.Fatalf("whitespace-only must clear: %q %v", g.Text, layerIDs())
	}

	big := strings.Repeat("x", 32<<10+1)
	if status := e.do("PUT", "/settings/general-context", map[string]string{"text": big}, nil); status != http.StatusBadRequest {
		t.Fatalf("oversize: status %d", status)
	}
	if status := e.do("PUT", "/settings/general-context", map[string]string{"text": strings.Repeat("x", 32<<10)}, nil); status != http.StatusOK {
		t.Fatalf("32KB: status %d", status)
	}
	e.must("PUT", "/settings/general-context", map[string]string{"text": "BE TERSE"}, &g)
	e.must("GET", "/settings/general-context", nil, &g)
	if g.Text != "BE TERSE" {
		t.Fatalf("get: %q", g.Text)
	}
	if got := want(layerIDs()...); got != want("base", "purrvisor", "general", "role", "project:"+proj.ID) {
		t.Fatalf("layer order %s", got)
	}
	var v core.ContextView
	e.must("GET", "/agents/"+pv.ID+"/context", nil, &v)
	if l := v.Layers[2]; l.Text != "# General instructions\nBE TERSE" || l.Kind != "node" || l.Source != "meowstro" {
		t.Fatalf("general layer %+v", l)
	}
	a, err := e.m.DB.GetAgent(ctx, pv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if composed := e.m.ComposeContext(ctx, a); !strings.Contains(composed, "BE TERSE") || strings.Index(composed, "BE TERSE") > strings.Index(composed, "ROLE TEXT") {
		t.Fatalf("composed context misses or misorders the general layer: %q", composed)
	}

	e.must("PUT", "/settings/general-context", map[string]string{"text": ""}, &g)
	if len(layerIDs()) != 4 {
		t.Fatalf("cleared layer still present: %v", layerIDs())
	}
}

// Presets are capped by the user's kitten policy and combine with enabled_toys by union; a missing preset keeps
// the old behaviour.
func TestKittenPresets(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	// the user switched the shell off for kittens: the implementer preset must lose it
	e.must("PUT", "/toys/defaults", map[string]any{"kind": "agent", "disabled": []string{"builtin_shell", "terminal_send"}}, nil)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say impl\",\"name\":\"Impl\",\"preset\":\"implementer\"}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say rev\",\"name\":\"Rev\",\"preset\":\"reviewer\",\"enabled_toys\":[\"terminal_read\"]}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say bad\",\"name\":\"Bad\",\"preset\":\"wizard\"}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say none\",\"name\":\"None\"}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say x\",\"name\":\"Explicit\",\"preset\":\"tester\",\"enabled_toys\":[\"terminal_send\"]}\n" +
			"tool list_toys {}"}, &pv)
	eventually(t, "spawn attempts answered", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "dropped_by_policy") && strings.Contains(tr, "unknown preset") &&
			strings.Contains(tr, "enabled_toys or preset is required") && strings.Contains(tr, "not available for kittens: terminal_send")
	})
	kids := map[string]store.Agent{}
	var list []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &list)
	for _, k := range list {
		kids[k.Name] = k
	}
	if len(kids) != 2 || kids["Impl"].ID == "" || kids["Rev"].ID == "" {
		t.Fatalf("expected only Impl and Rev to be spawned: %v", kids)
	}
	enabledOf := func(k store.Agent) string {
		var s struct {
			Enabled []string `json:"enabled_toys"`
		}
		json.Unmarshal(k.Settings, &s)
		return strings.Join(s.Enabled, ",")
	}
	if got, want := enabledOf(kids["Impl"]), "builtin_edit,builtin_read,builtin_search,checkpoint,get_diff,search,task_list,task_output,task_start,task_status,task_stop"; got != want {
		t.Fatalf("implementer grants (read_manual is always on, so not listed):\n got %s\nwant %s", got, want)
	}
	if got, want := enabledOf(kids["Rev"]), "builtin_read,builtin_search,get_diff,search,terminal_read"; got != want {
		t.Fatalf("reviewer+enabled_toys grants:\n got %s\nwant %s", got, want)
	}
	if tr := e.transcript(pv.ID); !strings.Contains(tr, `granted\":`) || !strings.Contains(tr, `preset_note\"`) || !strings.Contains(tr, `dropped_by_policy\":[\"builtin_shell\"]`) {
		t.Fatalf("policy drop not reported or list_toys lacks presets:\n%s", tr)
	}
}

// report_done states what Meowstro observed (branch, HEAD, uncommitted files, changes, task exit codes) apart from
// the agent's summary, and never says "no need to review" or "verified".
func TestReportDoneEvidence(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say a\",\"name\":\"Quiet\",\"enabled_toys\":[]}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say b\",\"name\":\"Busy\",\"enabled_toys\":[]}\n" +
			"tool spawn_agent {\"project\":\"p1\",\"task\":\"say c\",\"name\":\"Runner\",\"enabled_toys\":[\"task_start\"]}"}, &pv)
	byName := map[string]store.Agent{}
	eventually(t, "kids idle with worktrees", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &kids)
		for _, k := range kids {
			if k.Status == "idle" && k.WorktreePath != "" {
				byName[k.Name] = k
			}
		}
		return len(byName) == 3
	})

	// Runner: a background task that exits 3, finished before the report
	e.must("POST", "/agents/"+byName["Runner"].ID+"/messages", map[string]string{"text": `tool task_start {"name":"build","command":"echo hello-task; exit 3"}`}, nil)
	eventually(t, "runner task finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(context.Background(), byName["Runner"].ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+byName["Runner"].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"ran the build"}`}, nil)
	// Busy: one new file in the worktree
	if err := os.WriteFile(filepath.Join(byName["Busy"].WorktreePath, "b.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.must("POST", "/agents/"+byName["Busy"].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"wrote b"}`}, nil)
	e.must("POST", "/agents/"+byName["Quiet"].ID+"/messages", map[string]string{"text": `tool report_done {"summary":"nothing to do"}`}, nil)

	eventually(t, "purrvisor got all three reports", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "Quiet finished: nothing to do") && strings.Contains(tr, "Busy finished: wrote b") && strings.Contains(tr, "Runner finished: ran the build")
	})
	tr := e.transcript(pv.ID)
	if strings.Contains(tr, "no need to review") {
		t.Fatalf("report still says no need to review:\n%s", tr)
	}
	// the zero-file report is not verified and says why, with no verdict from the empty diff
	if !strings.Contains(tr, "Verification: unverified (no checks declared") {
		t.Fatalf("zero-file report must be unverified:\n%s", tr)
	}
	quiet := "Observed: 0 files changed vs base (+0 -0); branch " + byName["Quiet"].Branch + " at "
	if !strings.Contains(tr, quiet) || !strings.Contains(tr, "0 files uncommitted") {
		t.Fatalf("quiet report lacks observed state %q:\n%s", quiet, tr)
	}
	if !strings.Contains(tr, "Observed: 1 file changed vs base (+1 -0); branch "+byName["Busy"].Branch) || !strings.Contains(tr, "1 file uncommitted") {
		t.Fatalf("busy report lacks observed changes:\n%s", tr)
	}
	if !strings.Contains(tr, "- task ") || !strings.Contains(tr, ": exit 3, started ") || strings.Contains(tr, "hello-task") {
		t.Fatalf("runner report lacks the observed task exit code, or leaks its command:\n%s", tr)
	}

	// unsupervised: the feed purr carries the same split
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool {
		e.must("GET", "/agents/"+solo.ID, nil, &solo)
		return solo.Status == "idle" && solo.WorktreePath != ""
	})
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo done"}`}, nil)
	eventually(t, "solo feed purr has the observed block", func() bool {
		var purrs []store.FeedItem
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		for _, it := range purrs {
			if it.AgentID == solo.ID && strings.Contains(it.Body, "solo done") && strings.Contains(it.Body, "Observed: 0 files changed vs base") {
				return !strings.Contains(it.Body, "no need to review")
			}
		}
		return false
	})
}

// New projects and cats get folders named after what the UI shows; a taken name gets -2.
func TestDataFolderNames(t *testing.T) {
	e := newEnv(t)
	data := e.m.Cfg.DataDir
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "My Acct"}, &acc)
	if home, err := e.m.AccountHome(context.Background(), acc.ID); err != nil || home != filepath.Join(data, "accounts", "fake-my-acct", "home") {
		t.Fatalf("account home %q %v", home, err)
	}
	var p store.Project
	e.must("POST", "/projects", map[string]any{"name": "My App/x"}, &p)
	if !exists(filepath.Join(data, "repos", "my-appx.git")) {
		t.Fatalf("repo folder missing: %+v", p.Replicas)
	}
	var a, b, pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Mr. Mittens", "project_id": p.ID, "account_id": acc.ID}, &a)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Mr. Mittens", "project_id": p.ID, "account_id": acc.ID}, &b)
	if a.WorktreePath != filepath.Join(data, "work", "my-appx", "mr.-mittens") || b.WorktreePath != filepath.Join(data, "work", "my-appx", "mr.-mittens-2") {
		t.Fatalf("worktrees %q %q", a.WorktreePath, b.WorktreePath)
	}
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Whiskers", "account_id": acc.ID}, &pv)
	if pv.WorktreePath == "" || !exists(pv.WorktreePath) || filepath.Base(pv.WorktreePath) != "whiskers" || !strings.HasPrefix(pv.WorktreePath, filepath.Join(data, "work")) {
		t.Fatalf("purrvisor worktree missing: %q", pv.WorktreePath)
	}
	// renaming a cat does not move its folder
	e.must("PATCH", "/agents/"+a.ID, map[string]any{"name": "Other"}, nil)
	if !exists(a.WorktreePath) {
		t.Fatal("folder must stay after a rename")
	}
}

func TestMcpServers(t *testing.T) {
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

type fakeApp struct{ calls chan string }

func (f fakeApp) QuitUI()   { f.calls <- "quit" }
func (f fakeApp) Relaunch() { f.calls <- "relaunch" }

func (e *env) fakeShutdown() (fakeApp, chan int) {
	app, exit := fakeApp{make(chan string, 4)}, make(chan int, 1)
	e.m.Cfg.App = app
	e.m.Cfg.Exit = func(c int) { exit <- c }
	return app, exit
}

func TestAdminShutdown(t *testing.T) {
	e := newEnv(t)
	app, exit := e.fakeShutdown()
	var out map[string]any
	if c := e.do("POST", "/admin/shutdown", map[string]any{"restart": true}, &out); c != 202 || out["restart"] != true {
		t.Fatalf("shutdown: %d %v", c, out)
	}
	select {
	case c := <-exit:
		if c != 0 {
			t.Fatalf("exit code %d", c)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("node did not exit")
	}
	if a, b := <-app.calls, <-app.calls; a != "quit" || b != "relaunch" {
		t.Fatalf("order %s %s", a, b)
	}
}

func TestAdminShutdownPlainAndPairing(t *testing.T) {
	dir := t.TempDir()
	key, _ := auth.LoadSecretFile(filepath.Join(dir, "pairing-key"))
	e := newEnvAuth(t, auth.Config{PairingKey: key, PairingFile: filepath.Join(dir, "pairing-key")})
	app, exit := e.fakeShutdown()
	// a paired peer may not shut this node down
	tok := e.tok
	e.tok = key
	if c := e.do("POST", "/admin/shutdown", nil, nil); c != 403 {
		t.Fatalf("pairing key: want 403, got %d", c)
	}
	e.tok = tok
	if c := e.do("POST", "/admin/shutdown", nil, nil); c != 202 {
		t.Fatalf("want 202, got %d", c)
	}
	<-exit
	if a := <-app.calls; a != "quit" {
		t.Fatal(a)
	}
	select {
	case a := <-app.calls:
		t.Fatalf("no restart requested, got %s", a)
	default:
	}
}

func TestShutdownAppTool(t *testing.T) {
	e := newEnv(t)
	app, exit := e.fakeShutdown()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var busy store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Busy", "account_id": acc.ID, "task": "sleep 20000"}, &busy)
	eventually(t, "busy working", func() bool {
		var x store.Agent
		e.must("GET", "/agents/"+busy.ID, nil, &x)
		return x.Status == "working"
	})
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool shutdown_app {\"restart\":true}"}, &pv)
	eventually(t, "refused", func() bool {
		tr := e.transcript(pv.ID)
		return strings.Contains(tr, "refused") && strings.Contains(tr, "Busy")
	})
	select {
	case <-exit:
		t.Fatal("must not shut down while a cat is working")
	case <-time.After(1500 * time.Millisecond):
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool shutdown_app {"restart":true,"force":true}`}, nil)
	select {
	case <-exit:
	case <-time.After(15 * time.Second):
		t.Fatal("forced shutdown did not happen")
	}
	if a, b := <-app.calls, <-app.calls; a != "quit" || b != "relaunch" {
		t.Fatalf("order %s %s", a, b)
	}
}

func TestMcpServersChangedEvents(t *testing.T) {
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
		deadline := time.After(10 * time.Second)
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

func TestGitCredentials(t *testing.T) {
	var logBuf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	const ghTok, glTok = "ghp_SECRETTOKEN1", "glpat-SECRETTOKEN2"
	var mrBody map[string]string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/gh/user":
			if r.Header.Get("Authorization") != "Bearer "+ghTok {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"login":"octo"}`)
		case r.URL.Path == "/gh/user/repos":
			fmt.Fprint(w, `[{"full_name":"octo/cats","clone_url":"https://github.com/octo/cats.git","description":"d","private":true,"updated_at":"2026-01-01T00:00:00Z"},{"full_name":"octo/dogs","clone_url":"https://github.com/octo/dogs.git","description":"","private":false,"updated_at":"x"}]`)
		case r.URL.Path == "/gl/user":
			if r.Header.Get("PRIVATE-TOKEN") != glTok {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"username":"lab"}`)
		case r.URL.Path == "/gl/projects":
			if r.URL.Query().Get("membership") != "true" || r.URL.Query().Get("search") != "ca" {
				w.WriteHeader(400)
			}
			fmt.Fprint(w, `[{"path_with_namespace":"grp/sub/cats","http_url_to_repo":"https://git.example.com/grp/sub/cats.git","description":"x","visibility":"private","last_activity_at":"t"}]`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.EscapedPath(), "/merge_requests"):
			json.NewDecoder(r.Body).Decode(&mrBody)
			fmt.Fprint(w, `{"web_url":"https://git.example.com/grp/sub/cats/-/merge_requests/1"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer fake.Close()
	oldBase := core.GitAPIBase
	core.GitAPIBase = func(kind, host string) string {
		if kind == "gitlab" {
			return fake.URL + "/gl"
		}
		return fake.URL + "/gh"
	}
	defer func() { core.GitAPIBase = oldBase }()

	e := newEnv(t)
	var gh, gl store.GitCredential
	raw := map[string]any{}
	if c := e.do("POST", "/git-credentials", map[string]any{"kind": "github", "label": "x", "token": "wrong"}, &raw); c != 400 || raw["error"] == nil {
		t.Fatalf("bad token: %d %v", c, raw)
	}
	var list []store.GitCredential
	e.must("GET", "/git-credentials", nil, &list)
	if len(list) != 0 {
		t.Fatalf("invalid credential stored: %v", list)
	}
	e.must("POST", "/git-credentials", map[string]any{"kind": "github", "label": "Personal", "token": ghTok}, &gh)
	e.must("POST", "/git-credentials", map[string]any{"kind": "gitlab", "label": "Work", "host": "git.example.com", "token": glTok}, &gl)
	if gh.Username != "octo" || gh.Host != "github.com" || gl.Username != "lab" || gl.Host != "git.example.com" {
		t.Fatalf("%+v %+v", gh, gl)
	}
	var repos []core.GHRepo
	e.must("GET", "/git-credentials/"+gh.ID+"/repos?q=cats", nil, &repos)
	if len(repos) != 1 || repos[0].Name != "octo/cats" || !repos[0].Private {
		t.Fatalf("gh repos %v", repos)
	}
	e.must("GET", "/git-credentials/"+gl.ID+"/repos?q=ca", nil, &repos)
	if len(repos) != 1 || repos[0].Name != "grp/sub/cats" || repos[0].URL == "" {
		t.Fatalf("gl repos %v", repos)
	}
	// a new token must belong to the same user
	if c := e.do("PATCH", "/git-credentials/"+gh.ID, map[string]any{"token": "nope"}, nil); c != 400 {
		t.Fatalf("patch bad token %d", c)
	}
	e.must("PATCH", "/git-credentials/"+gh.ID, map[string]any{"label": "Me", "token": ghTok}, &gh)
	if gh.Label != "Me" {
		t.Fatal(gh)
	}

	// resolution: auto-match by host, explicit wins, none falls back to nil
	mk := func(name, url, cred string) store.Project {
		var p store.Project
		e.must("POST", "/projects", map[string]any{"name": name, "upstream_kind": "none"}, &p)
		return p
	}
	p := mk("a", "", "")
	if p.GitCredential != nil {
		t.Fatal("local project must have no credential")
	}
	ctx := context.Background()
	e.m.DB.Exec(`UPDATE project SET upstream_kind='gitlab', upstream_url='git@git.example.com:grp/sub/cats.git' WHERE id=?`, p.ID)
	e.must("GET", "/projects/"+p.ID, nil, &p)
	if p.GitCredential == nil || p.GitCredential.ID != gl.ID || p.GitCredentialID != nil {
		t.Fatalf("auto-match: %+v", p.GitCredential)
	}
	e.must("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": gh.ID}, &p)
	if p.GitCredentialID == nil || *p.GitCredentialID != gh.ID || p.GitCredential.ID != gh.ID {
		t.Fatalf("explicit: %+v", p)
	}
	if c := e.do("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": "nope"}, nil); c != 400 {
		t.Fatalf("unknown credential %d", c)
	}
	e.must("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": nil}, &p)
	if p.GitCredentialID != nil || p.GitCredential == nil || p.GitCredential.ID != gl.ID {
		t.Fatalf("cleared: %+v", p)
	}
	// two credentials on one host: ambiguous, falls back to ambient
	var gl2 store.GitCredential
	e.must("POST", "/git-credentials", map[string]any{"kind": "gitlab", "label": "Work2", "host": "git.example.com", "token": glTok}, &gl2)
	e.must("GET", "/projects/"+p.ID, nil, &p)
	if p.GitCredential != nil {
		t.Fatalf("ambiguous match must resolve to none: %+v", p.GitCredential)
	}
	e.must("PATCH", "/projects/"+p.ID, map[string]any{"git_credential_id": gl2.ID}, &p)

	// merge request through the REST API with the explicit credential
	cred, tok, ok := e.m.ProjectCredentialForTest(ctx, p)
	if !ok || cred.ID != gl2.ID || tok != glTok {
		t.Fatalf("project credential %v %v", cred, ok)
	}

	// the token is in no GET response and not in the logs
	var body strings.Builder
	for _, path := range []string{"/git-credentials", "/projects", "/projects/" + p.ID, "/git-credentials/" + gh.ID + "/repos"} {
		req, _ := http.NewRequest("GET", e.url+"/api/v1"+path, nil)
		req.Header.Set("Authorization", "Bearer "+e.tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		body.Write(b)
	}
	for _, s := range []string{ghTok, glTok, "SECRETTOKEN"} {
		if strings.Contains(body.String(), s) || strings.Contains(logBuf.String(), s) {
			t.Fatalf("token %q leaked", s)
		}
	}

	// deleting a credential clears the choice and falls back
	e.must("DELETE", "/git-credentials/"+gl2.ID, nil, nil)
	e.must("GET", "/projects/"+p.ID, nil, &p)
	if p.GitCredentialID != nil || p.GitCredential == nil || p.GitCredential.ID != gl.ID {
		t.Fatalf("after delete: %+v", p)
	}
	if c := e.do("DELETE", "/git-credentials/"+gl2.ID, nil, nil); c != 404 {
		t.Fatalf("delete twice %d", c)
	}
}

func TestWhoamiSlim(t *testing.T) {
	c := newCats(t, "Ann")
	pv := c.pv.ID
	unesc := func(s string) string { return strings.NewReplacer(`\"`, `"`, `\n`, "\n").Replace(s) }
	tr0 := len(c.transcript(pv))
	c.must("POST", "/agents/"+pv+"/messages", map[string]string{"text": "tool whoami {}"}, nil)
	eventually(t, "slim whoami", func() bool { return strings.Contains(c.transcript(pv), "can_add_projects") })
	slim := unesc(c.transcript(pv))[tr0:]
	t.Logf("slim whoami transcript bytes: %d", len(c.transcript(pv))-tr0)
	for _, want := range []string{`"limits"`, `"max_children":6`, `"permissions"`, `"context_tokens"`, `"capabilities"`, `"children"`} {
		if !strings.Contains(slim, want) {
			t.Fatalf("slim whoami lacks %s:\n%s", want, slim)
		}
	}
	for _, no := range []string{"avatar_seed", `"epoch"`, "created_at", `"max_depth":1,"max_children`, "account_label", `"context":"`, "worktree_path", "tokens_total"} {
		if strings.Contains(slim, no) {
			t.Fatalf("slim whoami should omit %s:\n%s", no, slim)
		}
	}
	tr1 := len(c.transcript(pv))
	c.must("POST", "/agents/"+pv+"/messages", map[string]string{"text": `tool whoami {"include":["all","context"]}`}, nil)
	eventually(t, "full whoami", func() bool { return strings.Contains(c.transcript(pv), "avatar_seed") })
	t.Logf("full whoami transcript bytes: %d", len(c.transcript(pv))-tr1)
}

// A Purrvisor works in a worktree of its primary project (the first of project_ids).
func TestPurrvisorPrimaryProject(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	data := e.m.Cfg.DataDir
	claude, err := e.m.NewAccount(ctx, store.Account{Provider: "claude", Label: "Claude pv"}, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	var a, b store.Project
	e.must("POST", "/projects", map[string]any{"name": "alpha"}, &a)
	e.must("POST", "/projects", map[string]any{"name": "beta"}, &b)

	if code := e.do("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "NoHome", "account_id": claude.ID}, nil); code != 400 {
		t.Fatalf("a Purrvisor without project: %d", code)
	}
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Cleo", "project_ids": []string{a.ID, b.ID}, "account_id": claude.ID}, &pv)
	wtA := filepath.Join(data, "work", "alpha", "cleo")
	if pv.WorktreePath != wtA || !exists(wtA) || !strings.HasPrefix(pv.Branch, "purrvisor/cleo-") || pv.ProjectID != "" || len(pv.ProjectIDs) != 2 || pv.ProjectIDs[0] != a.ID {
		t.Fatalf("created: %+v", pv)
	}
	// startup context names the project, the worktree and the merge right
	var cv core.ContextView
	e.must("GET", "/agents/"+pv.ID+"/context", nil, &cv)
	var role string
	for _, l := range cv.Layers {
		if l.ID == "purrvisor" {
			role = l.Text
		}
	}
	for _, want := range []string{"Primary project: alpha (id " + a.ID, wtA, pv.Branch, "asks the user for approval"} {
		if !strings.Contains(role, want) {
			t.Fatalf("purrvisor layer lacks %q:\n%s", want, role)
		}
	}
	// commits in the worktree carry the attribution trailer once a turn has run
	home, _ := e.m.AccountHome(ctx, claude.ID)
	key := func(p string) string {
		return filepath.Join(home, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(p))
	}
	keyDir := func(cwd string) string { return key(cwd) } // sessions: by cwd
	memOf := func(wt string) string {                     // memory: by the git common dir of the worktree
		out, err := exec.Command("git", "-C", wt, "rev-parse", "--git-common-dir").Output()
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(key(strings.TrimSpace(string(out))), "memory")
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "hello"}, nil)
	eventually(t, "trailer on a commit in the worktree", func() bool {
		cmd := exec.Command("git", "-C", wtA, "commit", "--allow-empty", "-m", "chore: x")
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e.x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e.x")
		if err := cmd.Run(); err != nil {
			return false
		}
		out, _ := exec.Command("git", "-C", wtA, "log", "-1", "--format=%B").Output()
		return strings.Contains(string(out), "Co-Authored-By: Cleo (Meowstro)")
	})

	// reordering moves the cat on its next turn; memory and sessions follow it; the old worktree stays
	if err := os.MkdirAll(keyDir(wtA), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(keyDir(wtA), "session.jsonl"), []byte("cleo session"), 0o644)
	os.MkdirAll(memOf(wtA), 0o755)
	os.WriteFile(filepath.Join(memOf(wtA), "MEMORY.md"), []byte("alpha memory"), 0o644)
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"project_ids": []string{b.ID, a.ID}}, &pv)
	wtB := filepath.Join(data, "work", "beta", "cleo")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "again"}, nil)
	eventually(t, "moved to the beta worktree", func() bool { e.must("GET", "/agents/"+pv.ID, nil, &pv); return pv.WorktreePath == wtB })
	if !exists(wtA) || !exists(wtB) {
		t.Fatal("both worktrees must stay on disk")
	}
	eventually(t, "session moved with the cat", func() bool { // the worktree row appears just before the folder move
		got, err := os.ReadFile(filepath.Join(keyDir(wtB), "session.jsonl"))
		return err == nil && string(got) == "cleo session"
	})
	// memory belongs to the project's git root: alpha's stays with alpha and is not copied into beta
	if got, _ := os.ReadFile(filepath.Join(memOf(wtA), "MEMORY.md")); string(got) != "alpha memory" {
		t.Fatalf("alpha memory: %q", got)
	}
	if exists(filepath.Join(memOf(wtB), "MEMORY.md")) {
		t.Fatal("alpha's memory leaked into beta")
	}
	// moving back reuses the first worktree
	e.must("PATCH", "/agents/"+pv.ID, map[string]any{"project_ids": []string{a.ID, b.ID}}, &pv)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "back"}, nil)
	eventually(t, "back in the alpha worktree", func() bool { e.must("GET", "/agents/"+pv.ID, nil, &pv); return pv.WorktreePath == wtA })

	// a Purrvisor that predates this (no project, scratch folder) gets its worktree on the next turn, memory included
	var old store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Stub", "account_id": claude.ID, "settings": map[string]any{"cwd": "scratch"}}, &old)
	legacy, err := e.m.DB.CreateAgent(ctx, store.Agent{Name: "Gandalf", Kind: "purrvisor", NodeID: old.NodeID, AccountID: claude.ID,
		Settings: json.RawMessage(`{"scratch_dir":"_no-project/gandalf"}`)})
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(data, "scratch", "_no-project", "gandalf")
	os.MkdirAll(filepath.Join(keyDir(scratch), "memory"), 0o755) // scratch folder: memory keyed on itself
	os.WriteFile(filepath.Join(keyDir(scratch), "memory", "MEMORY.md"), []byte("old memory"), 0o644)
	e.must("POST", "/agents/"+legacy.ID+"/messages", map[string]string{"text": "still here"}, nil) // no project: nothing moves
	e.must("PATCH", "/agents/"+legacy.ID, map[string]any{"project_ids": []string{b.ID}}, nil)
	e.must("POST", "/agents/"+legacy.ID+"/messages", map[string]string{"text": "now with a project"}, nil)
	wtG := filepath.Join(data, "work", "beta", "gandalf")
	eventually(t, "legacy Purrvisor got its worktree", func() bool {
		var g store.Agent
		e.must("GET", "/agents/"+legacy.ID, nil, &g)
		return g.WorktreePath == wtG
	})
	eventually(t, "legacy memory moved", func() bool {
		got, err := os.ReadFile(filepath.Join(memOf(wtG), "MEMORY.md"))
		return err == nil && string(got) == "old memory"
	})
}

func TestWatchBoops(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "watch"}, &proj)
	var pv, ag, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Gearbox", "task": "say hi"}, &ag)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Pixel", "task": "say hi"}, &other)
	eventually(t, "idle", func() bool { return e.status(ag.ID) == "idle" })
	ctx := context.Background()
	boops := func() []store.Boop { bs, _ := e.m.DB.ListBoops(ctx); return bs }
	get := func(id string) (store.Boop, error) { return e.m.DB.GetBoop(ctx, id) }
	count := func(s string) int { // system lines only: the fake provider echoes every poke as an assistant line
		n := 0
		for _, l := range strings.Split(e.transcript(pv.ID), "\n") {
			if strings.HasPrefix(l, "system:") && strings.Contains(l, s) {
				n++
			}
		}
		return n
	}
	create := func(src string, cfg map[string]any) store.Boop {
		var b store.Boop
		e.must("POST", "/boops", map[string]any{"name": "watch " + src, "agent_id": pv.ID, "source": src, "config": cfg, "prompt": "next step please"}, &b)
		return b
	}

	// validation: one sentence, 400
	var eb struct{ Error struct{ Message string } }
	for _, c := range []struct {
		src string
		cfg any
		msg string
	}{
		{"cat_context", map[string]any{"agent": ag.ID}, "tokens"},
		{"cat_context", map[string]any{"agent": "Nobody", "tokens": 5}, "no cat"},
		{"cat_idle", map[string]any{}, "pick the cat"},
		{"cat_idle", []int{1}, "config must be an object"},
	} {
		if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": c.src, "config": c.cfg}, &eb); code != 400 || !strings.Contains(eb.Error.Message, c.msg) {
			t.Fatalf("%s %v: %d %q", c.src, c.cfg, code, eb.Error.Message)
		}
	}

	// cat_context, once (default): config is normalised to the id, nothing fires below the limit
	b := create("cat_context", map[string]any{"agent": "gearbox", "tokens": 5000})
	var cfg struct {
		Agent  string
		Tokens int64
		Once   bool
	}
	json.Unmarshal(b.Config, &cfg)
	if cfg.Agent != ag.ID || cfg.Tokens != 5000 || !cfg.Once || b.NextFireAt != 0 || !b.Enabled {
		t.Fatalf("boop %+v cfg %+v", b, cfg)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say a\nusage 0 0 4000 0"}, nil)
	eventually(t, "turn", func() bool { return e.status(ag.ID) == "idle" && strings.Contains(e.transcript(ag.ID), "say a") })
	time.Sleep(300 * time.Millisecond)
	if count("Boop!") != 0 || len(boops()) != 1 {
		t.Fatalf("fired below the limit: %s", e.transcript(pv.ID))
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say b\nusage 0 0 6000 0"}, nil)
	eventually(t, "fired", func() bool { return count("Gearbox reached 6,000 context tokens (limit you set: 5,000).") == 1 })
	if !strings.Contains(e.transcript(pv.ID), "next step please") {
		t.Fatal("boop prompt missing")
	}
	eventually(t, "once boop deleted", func() bool { return len(boops()) == 0 })

	// cat_context, standing: fires at creation when already above, not again while above, re-arms after /compact
	b = create("cat_context", map[string]any{"agent": ag.ID, "tokens": 5000, "once": false})
	eventually(t, "fires at once", func() bool { return count("reached 6,000") == 2 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say c\nusage 0 0 7000 0"}, nil)
	eventually(t, "turn", func() bool { return e.status(ag.ID) == "idle" && strings.Contains(e.transcript(ag.ID), "say c") })
	time.Sleep(300 * time.Millisecond)
	if count("Boop!") != 2 {
		t.Fatalf("fired again while above the limit: %d", count("Boop!"))
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/compact\ncompacted 1000"}, nil)
	eventually(t, "compacted", func() bool { a, _ := e.m.DB.GetAgent(ctx, ag.ID); return a.ContextTokens == 1000 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say d\nusage 0 0 9000 0"}, nil)
	eventually(t, "re-armed", func() bool { return count("reached 9,000 context tokens (limit you set: 5,000)") == 1 })
	if g, _ := get(b.ID); g.FireCount != 2 || g.LastError != "" {
		t.Fatalf("standing boop %+v", g)
	}
	e.must("DELETE", "/boops/"+b.ID, nil, nil)

	// cat_idle, standing: idle with no tasks right now fires at creation; then once per turn end
	n0 := count("Boop!")
	b = create("cat_idle", map[string]any{"agent": ag.ID, "once": false})
	eventually(t, "immediate", func() bool { return count("Gearbox finished its turn, no tasks running.") == 1 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say e"}, nil)
	eventually(t, "turn end", func() bool { return count("Gearbox finished its turn, no tasks running.") == 2 })
	if count("Boop!") != n0+2 {
		t.Fatalf("boops %d", count("Boop!"))
	}
	// a running background task holds it back until the task ends
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool task_start {"command":"sleep 2","name":"nap"}`}, nil)
	eventually(t, "turn with task", func() bool { return e.status(ag.ID) == "idle" && strings.Contains(e.transcript(ag.ID), "nap") })
	if count("no tasks running") != 2 {
		t.Fatalf("fired with a task running: %d", count("no tasks running"))
	}
	eventually(t, "fires when the task ended", func() bool { return count("no tasks running") == 3 })
	e.must("DELETE", "/boops/"+b.ID, nil, nil)

	// cat_idle once: deleted after firing; archiving the watched cat gives a last word, then removes the boop
	b = create("cat_idle", map[string]any{"agent": other.ID})
	eventually(t, "once idle fired", func() bool { return count("Pixel finished its turn") == 1 })
	eventually(t, "deleted", func() bool { _, err := get(b.ID); return err != nil })
	// a boop that is already deleted must not come back, and a standing cat_context dies with its cat
	c := create("cat_context", map[string]any{"agent": other.ID, "tokens": 50000})
	d := create("cat_idle", map[string]any{"agent": other.ID, "once": false})
	eventually(t, "d fired", func() bool { return count("Pixel finished its turn") == 2 })
	e.must("DELETE", "/agents/"+other.ID, nil, nil)
	eventually(t, "last word", func() bool { return count("Pixel is archived.") == 1 })
	eventually(t, "boops removed", func() bool { _, e1 := get(c.ID); _, e2 := get(d.ID); return e1 != nil && e2 != nil })

	// regular cats may only watch themselves (and their children) through MCP; Purrvisors may watch any cat
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"source":"cat_context","config":{"agent":"Gearbox","tokens":900000},"prompt":"x"}`}, nil)
	eventually(t, "purrvisor watches any cat", func() bool { return len(boops()) == 1 })
	e.must("DELETE", "/boops/"+boops()[0].ID, nil, nil)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool create_boop {"source":"cat_idle","config":{"agent":"Boss"},"prompt":"x"}`}, nil)
	eventually(t, "kitten refused", func() bool { return strings.Contains(e.transcript(ag.ID), "only watch yourself and your own children") })
	if len(boops()) != 0 {
		t.Fatalf("boop created: %+v", boops())
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"source":"cat_context","config":{"agent":"Boss","tokens":100},"prompt":"x"}`}, nil)
	eventually(t, "own boop", func() bool { return len(boops()) == 1 })
	if g := boops()[0]; g.Source != "cat_context" || g.AgentID != pv.ID {
		t.Fatalf("boop %+v", g)
	}
}

// compact_self / new_self queue the command for the calling Purrvisor to run after its turn; kittens do not have them.
func TestSelfCommands(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"tool compact_self {}\",\"name\":\"Kid\",\"enabled_toys\":[]}"}, &pv)
	eventually(t, "kid answered", func() bool {
		var kids []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1 && len(e.toolResults(kids[0].ID)) > 0
	})
	var kids []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &kids)
	if r := e.toolResults(kids[0].ID); strings.Contains(strings.Join(r, "\n"), "queued") {
		t.Fatalf("a kitten must not have compact_self: %v", r)
	}
	eventually(t, "purrvisor idle", func() bool { return e.status(pv.ID) == "idle" })

	// a running task refuses it
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool task_start {\"command\":\"sleep 3\",\"name\":\"nap\"}\ntool new_self {}"}, nil)
	eventually(t, "refused with a task", func() bool {
		return strings.Contains(strings.Join(e.toolResults(pv.ID), "\n"), "running task")
	})
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(e.transcript(pv.ID), "Started a new session.") {
		t.Fatal("/new ran although the call was refused")
	}
	eventually(t, "task done", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+pv.ID, nil, &a)
		return a.TasksRunning == 0 && a.Status == "idle"
	})

	// called twice: one /new, after the turn that called it
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool new_self {}\ntool new_self {}\nsay turn-over"}, nil)
	eventually(t, "new session after the turn", func() bool { return strings.Contains(e.transcript(pv.ID), "Started a new session.") })
	tr := e.transcript(pv.ID)
	if strings.Index(tr, "turn-over") > strings.Index(tr, "Started a new session.") {
		t.Fatalf("the command must run after the turn:\n%s", tr)
	}
	time.Sleep(300 * time.Millisecond)
	if n := strings.Count(e.transcript(pv.ID), "Started a new session."); n != 1 {
		t.Fatalf("want one /new, got %d", n)
	}

	// compact_self queues the provider command
	before := strings.Count(e.transcript(pv.ID), "/compact")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool compact_self {}"}, nil)
	eventually(t, "compact ran", func() bool { return strings.Count(e.transcript(pv.ID), "/compact") > before+1 })
}

type kLogPage struct {
	Entries []core.LogEntry `json:"entries"`
	Next    *string         `json:"next"`
}

func TestKnowledge(t *testing.T) {
	e := newEnv(t)
	evs, unsub := e.m.Bus.Subscribe()
	defer unsub()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "p2"}, &other)
	mem := filepath.Join(e.m.Cfg.DataDir, "memory")

	// seeded manuals, README rules
	var ms []core.ManualInfo
	e.must("GET", "/knowledge/manuals", nil, &ms)
	if len(ms) != 2 || ms[0].Name != "briefing-kittens" || ms[1].Name != "git-gotchas" || !strings.HasPrefix(ms[1].Description, "Use when") || ms[1].UpdatedAt == 0 {
		t.Fatalf("seeded manuals: %+v", ms)
	}
	var mi core.ManualInfo
	e.must("GET", "/knowledge/manuals/README", nil, &mi)
	if mi.Name != "README" || !strings.Contains(mi.Body, "git-gotchas") {
		t.Fatalf("README: %+v", mi)
	}
	if c := e.do("DELETE", "/knowledge/manuals/README", nil, nil); c != 400 {
		t.Fatalf("delete README: %d", c)
	}
	if c := e.do("GET", "/knowledge/manuals/nope", nil, nil); c != 404 {
		t.Fatalf("unknown manual: %d", c)
	}
	// manual CRUD
	if c := e.do("PUT", "/knowledge/manuals/Bad_Name", map[string]string{"body": "x"}, nil); c != 400 {
		t.Fatalf("bad name: %d", c)
	}
	if c := e.do("PUT", "/knowledge/manuals/empty", map[string]string{"body": " "}, nil); c != 400 {
		t.Fatalf("empty body: %d", c)
	}
	if c := e.do("PUT", "/knowledge/manuals/huge", map[string]string{"body": strings.Repeat("x", core.MaxManualBytes+1)}, nil); c != 413 {
		t.Fatalf("huge body: %d", c)
	}
	if c := e.do("PUT", "/knowledge/manuals/ci-quirks", map[string]string{"body": "# Use when CI is flaky\nzebrafish note"}, &mi); c != 201 || mi.Description != "Use when CI is flaky" {
		t.Fatalf("create: %d %+v", c, mi)
	}
	if c := e.do("PUT", "/knowledge/manuals/ci-quirks", map[string]string{"body": "Use when CI is flaky\nzebrafish note v2"}, &mi); c != 200 || !strings.Contains(mi.Body, "v2") {
		t.Fatalf("replace: %d %+v", c, mi)
	}
	if c := e.do("PUT", "/knowledge/manuals/README", map[string]string{"body": "# Manuals\n- ci-quirks"}, nil); c != 200 {
		t.Fatalf("replace README: %d", c)
	}
	var hits []store.SearchHit
	e.must("GET", "/search?q=zebrafish", nil, &hits)
	if len(hits) != 1 || hits[0].Kind != "manual" || hits[0].RefID != "ci-quirks" {
		t.Fatalf("manual search: %+v", hits)
	}
	if c := e.do("DELETE", "/knowledge/manuals/ci-quirks", nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if c := e.do("GET", "/knowledge/manuals/ci-quirks", nil, nil); c != 404 {
		t.Fatalf("deleted manual: %d", c)
	}
	e.must("GET", "/search?q=zebrafish", nil, &hits)
	if len(hits) != 0 {
		t.Fatalf("deleted manual still searchable: %+v", hits)
	}

	// UI notes: scope rules, truncation
	var created struct {
		Entry     core.LogEntry
		Truncated bool
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "  ", "scope": "general"}, nil); c != 400 {
		t.Fatalf("empty note: %d", c)
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "x", "scope": "project"}, nil); c != 400 {
		t.Fatalf("project scope without project: %d", c)
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "x", "scope": "project", "project": "nope"}, nil); c != 404 {
		t.Fatalf("unknown project: %d", c)
	}
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "x", "scope": "weird"}, nil); c != 400 {
		t.Fatalf("bad scope: %d", c)
	}
	long := strings.Repeat("ä", 450)
	if c := e.do("POST", "/knowledge/logs", map[string]any{"text": "line one\nline two " + long, "scope": "project", "project": proj.ID}, &created); c != 201 ||
		!created.Truncated || utf8.RuneCountInString(created.Entry.Text) != core.MaxLogText || strings.Contains(created.Entry.Text, "\n") ||
		created.Entry.Cat != "User" || created.Entry.Project != proj.ID || created.Entry.Scope != "project" {
		t.Fatalf("user note: %d %+v", c, created)
	}
	file := filepath.Join(mem, "projects", "p1", "log", created.Entry.Date+"-user-"+e.tag()+".md")
	if b, err := os.ReadFile(file); err != nil || !regexp.MustCompile(`^\d\d:\d\d > \[User\] line one line two `).Match(b) {
		t.Fatalf("log file: %v %q", err, b)
	}
	if !strings.HasSuffix(created.Entry.ID, "-user-"+e.tag()+".md:1") || !strings.HasPrefix(created.Entry.ID, "projects/p1/log/") {
		t.Fatalf("entry id: %s", created.Entry.ID)
	}

	// cats log: a kitten (project defaulting), a Purrvisor (primary project, then general), explicit general
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"tool log_note {\\\"text\\\":\\\"kitten fact\\\"}\\ntool read_manual {}\",\"name\":\"Kid\",\"enabled_toys\":[]}\n" +
			"tool log_note {\"text\":\"pv fact\"}\ntool log_note {\"text\":\"gen fact\",\"scope\":\"general\"}"}, &pv)
	defer func() {
		if t.Failed() {
			t.Log(e.toolResults(pv.ID))
			var ks []store.Agent
			e.must("GET", "/agents?kind=agent", nil, &ks)
			for _, k := range ks {
				t.Log(e.toolResults(k.ID))
			}
		}
	}()
	eventually(t, "cats logged", func() bool {
		var p kLogPage
		e.must("GET", "/knowledge/logs?q=fact", nil, &p)
		return len(p.Entries) == 3
	})
	var kids []store.Agent
	e.must("GET", "/agents?kind=agent", nil, &kids)
	eventually(t, "kid read manuals", func() bool {
		return strings.Contains(strings.Join(e.toolResults(kids[0].ID), "\n"), "git-gotchas: Use when")
	})
	var p kLogPage
	e.must("GET", "/knowledge/logs?q=fact", nil, &p)
	got := map[string]core.LogEntry{}
	for _, en := range p.Entries {
		got[en.Text] = en
	}
	if g := got["kitten fact"]; g.Cat != "Kid" || g.Project != proj.ID || g.Scope != "project" {
		t.Fatalf("kitten entry: %+v", g)
	}
	if g := got["pv fact"]; g.Cat != "Whiskers" || g.Project != proj.ID || g.Scope != "project" {
		t.Fatalf("purrvisor entry: %+v", g)
	}
	if g := got["gen fact"]; g.Cat != "Whiskers" || g.Project != "" || g.Scope != "general" {
		t.Fatalf("general entry: %+v", g)
	}
	if _, err := os.Stat(filepath.Join(mem, "general", "log", got["gen fact"].Date+"-whiskers-"+e.tag()+".md")); err != nil {
		t.Fatal(err)
	}
	// results of a truncated cat note say so
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool log_note {\"text\":\"" + strings.Repeat("y", 500) + "\"}"}, nil)
	eventually(t, "truncation reported", func() bool { return strings.Contains(strings.Join(e.toolResults(pv.ID), "\n"), `"truncated":true`) })

	// filters
	e.must("GET", "/knowledge/logs?scope=general", nil, &p)
	if len(p.Entries) != 1 || p.Entries[0].Text != "gen fact" {
		t.Fatalf("general: %+v", p.Entries)
	}
	e.must("GET", "/knowledge/logs?project="+proj.ID+"&cat=Kid", nil, &p)
	if len(p.Entries) != 1 || p.Entries[0].Text != "kitten fact" {
		t.Fatalf("cat filter: %+v", p.Entries)
	}
	e.must("GET", "/knowledge/logs?project="+other.ID, nil, &p)
	if len(p.Entries) != 0 || p.Next != nil {
		t.Fatalf("other project: %+v", p)
	}
	var cats []string
	e.must("GET", "/knowledge/cats?project="+proj.ID, nil, &cats)
	if strings.Join(cats, ",") != "Kid,User,Whiskers" {
		t.Fatalf("cats: %v", cats)
	}
	e.must("GET", "/knowledge/cats", nil, &cats)
	if len(cats) != 3 {
		t.Fatalf("cats all: %v", cats)
	}
	if c := e.do("GET", "/knowledge/logs?project=nope", nil, nil); c != 404 {
		t.Fatalf("unknown project: %d", c)
	}
	for _, bad := range []string{"limit=0", "limit=201", "limit=x", "scope=x", "before=%25%25"} {
		if c := e.do("GET", "/knowledge/logs?"+bad, nil, nil); c != 400 {
			t.Fatalf("%s: %d", bad, c)
		}
	}

	// paging with many same-minute entries: no entry repeated or skipped
	for i := 0; i < 7; i++ {
		e.must("POST", "/knowledge/logs", map[string]any{"text": fmt.Sprintf("paged note %d", i), "scope": "general"}, nil)
	}
	var seen []string
	before := ""
	for pages := 0; pages < 20; pages++ {
		var pg kLogPage
		e.must("GET", "/knowledge/logs?q=paged&limit=3&before="+before, nil, &pg)
		for _, en := range pg.Entries {
			seen = append(seen, en.Text)
		}
		if pg.Next == nil {
			break
		}
		before = *pg.Next
	}
	if len(seen) != 7 || seen[0] != "paged note 6" || seen[6] != "paged note 0" {
		t.Fatalf("paging: %v", seen)
	}

	// search kinds and the event
	e.must("GET", "/search?q=kitten", nil, &hits)
	foundLog := false
	for _, h := range hits {
		foundLog = foundLog || (h.Kind == "log" && strings.HasPrefix(h.RefID, "projects/p1/log/"))
	}
	if !foundLog {
		t.Fatalf("log search: %+v", hits)
	}
	kinds := map[string]bool{}
	timeout := time.After(2 * time.Second)
loop:
	for {
		select {
		case ev := <-evs:
			if ev.Type == "knowledge.updated" {
				var pl map[string]string
				json.Unmarshal(ev.Payload, &pl)
				kinds[pl["kind"]] = true
			}
		case <-timeout:
			break loop
		}
	}
	if !kinds["log"] || !kinds["manual"] {
		t.Fatalf("knowledge.updated events: %v", kinds)
	}

	// the repo is git: writes are committed in batches, authored by the node
	eventually(t, "committed", func() bool {
		out, _ := exec.Command("git", "-C", mem, "log", "--format=%an|%s").Output()
		return strings.Contains(string(out), "Meowstro|") && strings.Contains(string(out), "log: ")
	})
}

// The index is rebuilt from the files at start, even when it was lost.
func TestKnowledgeRebuild(t *testing.T) {
	e := newEnv(t)
	mem := filepath.Join(e.m.Cfg.DataDir, "memory")
	dir := filepath.Join(mem, "general", "log")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "2026-01-02-hand.md"), []byte("not a line\n09:05 > [Hand] edited by hand\n"), 0o644)
	var p kLogPage
	e.must("GET", "/knowledge/logs?q=hand", nil, &p)
	if len(p.Entries) != 0 {
		t.Fatalf("not indexed yet: %+v", p.Entries)
	}
	e.m.InitKnowledgeForTest()
	e.must("GET", "/knowledge/logs?q=hand", nil, &p)
	if len(p.Entries) != 1 || p.Entries[0].ID != "general/log/2026-01-02-hand.md:2" || p.Entries[0].Cat != "Hand" || p.Entries[0].Date != "2026-01-02" {
		t.Fatalf("rebuilt: %+v", p.Entries)
	}
}

// A task's command can carry a secret. Evidence must never republish it, on any route: the supervisor's delivery,
// the feed, or the report_done reply.
func TestReportEvidenceNeverRepublishesCommands(t *testing.T) {
	const secret = "SENTINEL-7f3a9c"
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say a\",\"name\":\"Kid\",\"enabled_toys\":[\"task_start\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1 && kids[0].Status == "idle" && kids[0].WorktreePath != ""
	})
	kid := kids[0]
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"probe\",\"command\":\"echo " + secret + "; exit 0\"}"}, nil)
	eventually(t, "probe finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(ctx, kid.ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"probe ran"}`}, nil)
	eventually(t, "purrvisor told", func() bool { return strings.Contains(e.transcript(pv.ID), "Kid finished: probe ran") })

	if tr := e.transcript(pv.ID); strings.Contains(tr, secret) || !strings.Contains(tr, "- task ") {
		t.Fatalf("supervisor delivery leaks the command or lacks the task id:\n%s", tr)
	}
	var reply string
	// the supervisor can be told before the kid's own tool reply is recorded
	eventually(t, "report_done reply recorded", func() bool {
		for _, r := range e.toolResults(kid.ID) {
			if strings.Contains(r, `"verification"`) {
				reply = r
			}
		}
		return reply != ""
	})
	if reply == "" || strings.Contains(reply, secret) || !strings.Contains(reply, `"observed"`) {
		t.Fatalf("report_done reply leaks the command or lacks observed: %q", reply)
	}

	// unsupervised: the feed purr
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool {
		e.must("GET", "/agents/"+solo.ID, nil, &solo)
		return solo.Status == "idle" && solo.WorktreePath != ""
	})
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"probe\",\"command\":\"echo " + secret + "; exit 0\"}"}, nil)
	eventually(t, "solo probe finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(ctx, solo.ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo probe ran"}`}, nil)
	eventually(t, "solo feed purr", func() bool {
		var purrs []store.FeedItem
		e.must("GET", "/feed?kind=purr", nil, &purrs)
		for _, it := range purrs {
			if it.AgentID == solo.ID && strings.Contains(it.Body, "solo probe ran") {
				if strings.Contains(it.Body, secret) || !strings.Contains(it.Body, "- task ") {
					t.Fatalf("feed purr leaks the command or lacks the task id:\n%s", it.Body)
				}
				return true
			}
		}
		return false
	})
}

// Verification is derived from bound runs: a pass counts only at the clean HEAD it ran on, for the assignment it was
// started under. Edits, a moved HEAD, a reused cat's new assignment and acknowledgement are each checked here.
func TestAssignmentVerificationBinding(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "make it pass", "kind": "code", "checks": []map[string]string{{"label": "check", "command": "echo ok"}}}}, &kid)
	eventually(t, "kid idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		return kid.Status == "idle" && kid.WorktreePath != ""
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	hasReason := func(v core.Verification, s string) bool {
		for _, r := range v.Reasons {
			if strings.Contains(r, s) {
				return true
			}
		}
		return false
	}
	runCheck := func(command string) {
		before, _ := e.m.DB.ListTasks(ctx, kid.ID)
		e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"check\",\"command\":\"" + command + "\"}"}, nil)
		eventually(t, "check started and finished", func() bool {
			tasks, _ := e.m.DB.ListTasks(ctx, kid.ID)
			// a declared check runs as a heavy task, so it starts "queued": that is not finished either
			if len(tasks) != len(before)+1 {
				return false
			}
			st := tasks[len(tasks)-1].State
			return st != "running" && st != "queued"
		})
	}

	if v := verification(); v.State != "unverified" || v.Kind != "code" || !hasReason(v, "check check: missing") {
		t.Fatalf("before any run: %+v", v)
	}
	runCheck("echo ok")
	if v := verification(); v.State != "verified" || len(v.Checks) != 1 || v.Checks[0].State != "passed" || v.Revision.DirtyFiles != 0 {
		t.Fatalf("clean pass at HEAD should verify: %+v", v)
	}

	// an edit after the pass: the tree is dirty now, so the pass no longer covers it
	if err := os.WriteFile(filepath.Join(kid.WorktreePath, "edit.txt"), []byte("B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := verification(); v.State != "unverified" || !hasReason(v, "uncommitted changes") {
		t.Fatalf("edit after pass must not verify: %+v", v)
	}
	os.Remove(filepath.Join(kid.WorktreePath, "edit.txt"))

	// a commit after the pass moves HEAD: the pass is stale
	git := func(args ...string) {
		full := append([]string{"-C", kid.WorktreePath, "-c", "user.name=t", "-c", "user.email=t@e.x"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("commit", "--allow-empty", "--no-verify", "-q", "-m", "chore: move head")
	if v := verification(); v.State != "unverified" || v.Checks[0].State != "stale" {
		t.Fatalf("HEAD moved after the pass: %+v", v)
	}
	runCheck("echo ok")
	if v := verification(); v.State != "verified" {
		t.Fatalf("a fresh pass at the new HEAD should verify: %+v", v)
	}

	// a reused cat: a new assignment closes A; A's passes are not B's proof
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]any{"text": "second job", "assignment": map[string]any{"kind": "research"}}, nil)
	var asgs struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
	if len(asgs.Assignments) != 2 || asgs.Assignments[0].Goal != "second job" || asgs.Assignments[0].State != "active" || asgs.Assignments[1].State != "closed" {
		t.Fatalf("assignments after reuse: %+v", asgs.Assignments)
	}
	research := asgs.Assignments[0]
	if v := verification(); v.State != "unverified" || v.AssignmentID != research.ID || !hasReason(v, "acknowledgement") {
		t.Fatalf("research is never verified without acknowledgement: %+v", v)
	}
	closedCode := asgs.Assignments[1]
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+closedCode.ID+"/ack", map[string]string{"note": "late"}, nil); code != 400 {
		t.Fatalf("acking a closed assignment: status %d", code)
	}
	var acked store.Assignment
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+research.ID+"/ack", map[string]string{"note": "reads fine"}, &acked)
	if acked.Ack == nil || acked.Ack.By != "user" || acked.Ack.Note != "reads fine" {
		t.Fatalf("ack not recorded: %+v", acked)
	}
	if v := verification(); v.State != "reviewed" {
		t.Fatalf("acknowledged research should be reviewed: %+v", v)
	}
}

// The supervisor's tools: spawn with an assignment, message a reused kitten with a new one, and acknowledge a review.
func TestPurrvisorAssignmentTools(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"read the report\",\"name\":\"Kid\",\"enabled_toys\":[],\"assignment\":{\"kind\":\"research\"}}\n" +
			"tool ack_assignment {\"agent\":\"Kid\",\"note\":\"fine\"}\n" +
			"tool message_agent {\"agent\":\"Kid\",\"text\":\"second read\",\"assignment\":{\"kind\":\"review\",\"goal\":\"review B\"}}\n" +
			"tool message_agent {\"agent\":\"Kid\",\"text\":\"x\",\"kind\":\"note\",\"assignment\":{\"kind\":\"code\"}}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	var asgs struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	eventually(t, "two assignments, the first acknowledged by the Purrvisor", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
		return len(asgs.Assignments) == 2 && asgs.Assignments[1].Ack != nil
	})
	if a := asgs.Assignments[1]; a.Ack.By != "Whiskers" || a.Ack.Note != "fine" || a.State != "closed" || a.Kind != "research" {
		t.Fatalf("first assignment after ack: %+v", a)
	}
	if a := asgs.Assignments[0]; a.Goal != "review B" || a.Kind != "review" || a.State != "active" {
		t.Fatalf("reused kitten's assignment: %+v", a)
	}
	eventually(t, "kind note with an assignment is refused", func() bool {
		return strings.Contains(e.transcript(pv.ID), "an assignment needs kind prompt")
	})
}

// report_done records the cat's summary on its assignment (reported, never verification), and list_agents shows
// each row's verification only when the cat has an active assignment.
func TestAssignmentReportAndListSummary(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid, peer, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "make it pass", "kind": "code", "checks": []map[string]string{{"label": "check", "command": "echo ok"}}}}, &kid)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Peer", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &peer)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Other", "project_id": proj.ID, "account_id": acc.ID}, &other) // no task, no assignment
	eventually(t, "both idle", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		e.must("GET", "/agents/"+peer.ID, nil, &peer)
		e.must("GET", "/agents/"+other.ID, nil, &other)
		return kid.Status == "idle" && peer.Status == "idle" && other.Status == "idle" && kid.WorktreePath != ""
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	if v := verification(); v.Reported != nil {
		t.Fatalf("nothing reported yet: %+v", v)
	}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool task_start {\"name\":\"check\",\"command\":\"echo ok\"}"}, nil)
	eventually(t, "check finished", func() bool {
		tasks, _ := e.m.DB.ListTasks(ctx, kid.ID)
		return len(tasks) == 1 && tasks[0].State != "running"
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"all done"}`}, nil)
	eventually(t, "report recorded", func() bool { return verification().Reported != nil })
	v := verification()
	if v.Reported.Summary != "all done" || v.Reported.AssignmentID != v.AssignmentID || v.State != "verified" {
		t.Fatalf("report should sit beside the verification: %+v", v)
	}
	wantHead := ""
	if v.Revision.DirtyFiles == 0 {
		wantHead = v.Revision.Head
	}
	if v.Reported.Head != wantHead {
		t.Fatalf("reported head %q, want %q (clean tree only)", v.Reported.Head, wantHead)
	}

	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_agents", "arguments": map[string]any{}}})
	resp, err := http.Post(e.url+"/mcp/"+e.m.AgentToken(peer.ID), "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Result.Content) != 1 {
		t.Fatalf("list_agents over MCP: %v %+v", err, out)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &rows); err != nil {
		t.Fatal(err)
	}
	var kidRow, otherRow map[string]any
	for _, r := range rows {
		switch r["Name"] {
		case "Kid":
			kidRow = r
		case "Other":
			otherRow = r
		}
	}
	if kidRow == nil || otherRow == nil {
		t.Fatalf("rows: %s", out.Result.Content[0].Text)
	}
	if kidRow["verification"] != "verified" || kidRow["verification_reason"] != nil {
		t.Fatalf("kid row should carry state only when verified: %v", kidRow)
	}
	if _, ok := otherRow["verification"]; ok {
		t.Fatalf("a cat without an assignment gets no verification field: %v", otherRow)
	}
}

// transcriptHas reports whether one transcript row contains all parts (a row is one line: its content is JSON).
func (e *env) transcriptHas(agentID string, parts ...string) bool {
	for _, l := range strings.Split(e.transcript(agentID), "\n") {
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(l, p)
		}
		if ok {
			return true
		}
	}
	return false
}

// provider.Fake echoes the prompt it was given ("You said: ..."), so these assert what the provider received.
func TestStructuredBriefReachesProvider(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "add retries",
		"assignment": map[string]any{"goal": "add retries", "scope": "backend/internal/http", "acceptance": "retries 3 times",
			"checks": []map[string]string{{"label": "unit", "command": "go test ./internal/http"}}}}, &kid)
	eventually(t, "brief echoed", func() bool { return e.transcriptHas(kid.ID, "You said: Assignment #1 (code): add retries") })
	for _, want := range []string{"Scope: backend/internal/http", "Acceptance: retries 3 times", "Required checks (run each in ", "- unit: go test ./internal/http",
		"Commit your work before starting the checks", "clean tree whose HEAD is the one you report", "ask your supervisor with ask_user"} {
		if !e.transcriptHas(kid.ID, "You said: ", want) {
			t.Fatalf("provider was not sent %q:\n%s", want, e.transcript(kid.ID))
		}
	}
}

// A research assignment is never auto-verified, and the kitten is told so.
func TestResearchBriefSaysAckOnly(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "look into it",
		"assignment": map[string]any{"goal": "survey the options", "kind": "research"}}, &kid)
	eventually(t, "brief with goal and message", func() bool {
		return e.transcriptHas(kid.ID, "You said: Assignment #1 (research): survey the options", "Message:", "look into it", "never verified automatically", "supervisor's acknowledgement")
	})
}

// Plain work reaches the provider as its text alone: no brief, and the goal is not repeated.
func TestPlainTaskIsSentAsText(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "fix the bug"}, &kid)
	eventually(t, "task echoed", func() bool { return e.transcriptHas(kid.ID, "You said: fix the bug") })
	if tr := e.transcript(kid.ID); strings.Contains(tr, "Assignment #") {
		t.Fatalf("a plain task got a brief:\n%s", tr)
	}
}

// A reused kitten gets the new brief; a fresh session (/new) gets the active brief again on its first turn; later
// plain turns in the same session do not repeat it.
func TestReusedKittenAndFreshSessionGetBrief(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "first"}, &kid)
	eventually(t, "first echoed", func() bool { return e.transcriptHas(kid.ID, "You said: first") })

	checks := []map[string]string{{"label": "build", "command": "go build ./..."}}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]any{"text": "second", "assignment": map[string]any{"goal": "second", "checks": checks}}, nil)
	eventually(t, "second brief echoed", func() bool { return e.transcriptHas(kid.ID, "You said: Assignment #2 (code): second") })
	if !e.transcriptHas(kid.ID, "You said: ", "- build: go build ./...") {
		t.Fatalf("reused kitten was not sent its checks:\n%s", e.transcript(kid.ID))
	}

	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "/new"}, nil)
	eventually(t, "idle after /new", func() bool { return e.status(kid.ID) == "idle" })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "after new please"}, nil)
	eventually(t, "fresh session echoed", func() bool { return e.transcriptHas(kid.ID, "You said: Assignment #2", "after new please") })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "same session please"}, nil)
	eventually(t, "same session echoed", func() bool { return e.transcriptHas(kid.ID, "You said: same session please") })
	if e.transcriptHas(kid.ID, "You said: ", "same session please", "Required checks (run each in") {
		t.Fatalf("a plain turn in the same session repeated the brief:\n%s", e.transcript(kid.ID))
	}
}

// A bad assignment is a 400 before anything is created: no kitten, no worktree.
func TestBadAssignmentCreatesNothing(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var eb struct{ Error struct{ Message string } }
	code := e.do("POST", "/agents", map[string]any{"kind": "agent", "name": "Orphan", "project_id": proj.ID, "account_id": acc.ID, "task": "do it",
		"assignment": map[string]any{"goal": "g", "checks": []map[string]string{{"label": "x", "command": " "}}}}, &eb)
	if code != 400 || !strings.Contains(eb.Error.Message, "check 1 has no command") {
		t.Fatalf("spawn: %d %q", code, eb.Error.Message)
	}
	var agents []store.Agent
	e.must("GET", "/agents", nil, &agents)
	for _, a := range agents {
		if a.Name == "Orphan" {
			t.Fatal("a refused spawn left an agent behind")
		}
	}
}

// A superseded assignment keeps its own report and verdict over REST: GET /verification?assignment= and the
// assignment list both show what A's report said, never B's state.
func TestSupersededAssignmentVerificationOverREST(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"goal": "A", "checks": []map[string]string{{"label": "x", "command": "echo ok"}}}}, &kid)
	eventually(t, "kid idle", func() bool { return e.status(kid.ID) == "idle" })
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"did A"}`}, nil)
	var asgs struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	eventually(t, "A reported", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
		return len(asgs.Assignments) == 1 && asgs.Assignments[0].Report != nil
	})
	a := asgs.Assignments[0]
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]any{"text": "second", "assignment": map[string]any{"goal": "B"}}, nil)
	var v core.Verification
	eventually(t, "B active", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v.AssignmentID != "" && v.AssignmentID != a.ID
	})
	e.must("GET", "/agents/"+kid.ID+"/verification?assignment="+a.ID, nil, &v)
	if v.AssignmentID != a.ID || !v.Superseded || v.Reported == nil || v.Reported.Summary != "did A" || v.State != "unverified" {
		t.Fatalf("superseded A over REST: %+v", v)
	}
	e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &asgs)
	for _, x := range asgs.Assignments {
		if x.ID == a.ID && (x.State != "closed" || x.Report == nil || x.Report.Summary != "did A" || x.ReportedSummary != "did A" || x.ReportedAt == 0) {
			t.Fatalf("A in the list: %+v", x)
		}
	}
	if code := e.do("GET", "/agents/"+kid.ID+"/verification?assignment=nope", nil, nil); code != 404 {
		t.Fatalf("unknown assignment: %d, want 404", code)
	}
}

// Three reports in a row that leave a code assignment unverified escalate it: the verification says so and the
// supervising Purrvisor gets one flag message, not one per further report.
func TestEscalationMessageOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"fix it\",\"name\":\"Kid\",\"enabled_toys\":[],\"assignment\":{\"kind\":\"code\",\"checks\":[{\"command\":\"echo ok\"}]}}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	eventually(t, "kid idle with its assignment", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		_, err := e.m.DB.ActiveAssignment(ctx, kid.ID)
		return kid.Status == "idle" && err == nil
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	flags := func() int {
		list, err := e.m.DB.ListCatMessages(ctx, pv.ID, kid.ID, "flag", "", 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	report := func(n int) {
		e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool report_done {\"summary\":\"done\"}"}, nil)
		defer func() {
			if t.Failed() {
				t.Log(e.transcript(kid.ID))
			}
		}()
		eventually(t, "report recorded", func() bool {
			asg, err := e.m.DB.ActiveAssignment(ctx, kid.ID)
			return err == nil && asg.SendBacks == n
		})
	}
	report(1)
	report(2)
	if v := verification(); v.Escalate || flags() != 0 {
		t.Fatalf("two unverified reports must not escalate: %+v, flags %d", v, flags())
	}
	report(3)
	if v := verification(); !v.Escalate || !strings.Contains(v.EscalateReason, "3 reports in a row without passing checks") {
		t.Fatalf("three unverified reports escalate: %+v", v)
	}
	report(4)
	if n := flags(); n != 1 {
		t.Fatalf("escalation messages: %d, want exactly 1", n)
	}
	list, _ := e.m.DB.ListCatMessages(ctx, pv.ID, kid.ID, "flag", "", 10)
	if !strings.Contains(list[0].Text, "re-scope") || !strings.Contains(list[0].Text, "ask_user") {
		t.Fatalf("escalation text: %q", list[0].Text)
	}
}

// spawn_agent and message_agent assignments carry scope into the brief the provider receives.
func TestMCPAssignmentScopeReachesProvider(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": `tool spawn_agent {"project":"p1","task":"do it","name":"Kid","enabled_toys":[],"assignment":{"goal":"first goal","scope":" only backend/a "}}`}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool {
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1
	})
	eventually(t, "spawn brief has scope", func() bool {
		return e.transcriptHas(kids[0].ID, "You said: Assignment #1 (code): first goal", `Scope: only backend/a\n`)
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"next","assignment":{"goal":"second goal","scope":"only backend/b"}}`}, nil)
	eventually(t, "reassignment brief has scope", func() bool {
		return e.transcriptHas(kids[0].ID, "You said: Assignment #2 (code): second goal", "Scope: only backend/b")
	})
}

// General delegation (G1): a proposal with a supervisor_review requirement completes only on the Purrvisor's explicit,
// current review; stale decisions and invalid specs are refused, and a refused spawn creates no agent.
func TestGeneralDelegationReviewFlow(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": `tool spawn_agent {"project":"p1","task":"bad","name":"Bad","enabled_toys":[],"assignment":{"goal":"g","requirements":[{"id":"x","type":"telepathy"}]}}` + "\n" +
			`tool spawn_agent {"project":"p1","task":"write the proposal","name":"Kid","enabled_toys":[],"assignment":{"kind":"general","goal":"proposal","constraints":"max 2 pages","deliverables":["proposal.md"],"requirements":[{"id":"rev","type":"supervisor_review","label":"Sign-off"}]}}`}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned, bad spec refused", func() bool {
		e.must("GET", "/agents?kind=agent", nil, &kids)
		return len(kids) == 1 && strings.Contains(e.transcript(pv.ID), "unknown type")
	})
	kid := kids[0]
	if kid.Name != "Kid" {
		t.Fatalf("only the valid spawn may exist: %+v", kids)
	}
	eventually(t, "brief delivered with requirements", func() bool {
		return e.transcriptHas(kid.ID, "You said: Assignment #1 (general): proposal", "Constraints: max 2 pages", "- proposal.md", "rev [supervisor_review] Sign-off")
	})
	eventually(t, "kid idle", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kid); return kid.Status == "idle" })
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	v := verification()
	if v.Completion.State != "incomplete" || v.State != "unverified" || v.Completion.Path != "review" {
		t.Fatalf("before any submission: %+v", v)
	}
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"proposal ready"}`}, nil)
	eventually(t, "submission counted", func() bool { return verification().Completion.Submission == 1 })
	eventually(t, "report names the pending review", func() bool {
		return strings.Contains(e.transcript(pv.ID), "Pending: Sign-off [supervisor_review id=rev]")
	})
	// a review that names the wrong submission is refused, over REST too
	var errOut map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+v.AssignmentID+"/review", map[string]any{"submission": 7, "requirement": "rev", "decision": "approve"}, &errOut); code != 400 {
		t.Fatalf("stale review status %d: %v", code, errOut)
	}
	if verification().Completion.State != "incomplete" {
		t.Fatal("a refused review must change nothing")
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_agents", "arguments": map[string]any{}}})
	resp, err := http.Post(e.url+"/mcp/"+e.m.AgentToken(pv.ID), "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(raw), `\"pending_requirements\":[{\"id\":\"rev\",\"type\":\"supervisor_review\",\"state\":\"pending\"}]`) {
		t.Fatalf("list_agents lacks the pending requirement ids: %s", raw)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool review_assignment {"agent":"Kid","assignment":%q,"submission":1,"requirement":"rev","decision":"approve"}`, v.AssignmentID)}, nil)
	eventually(t, "approved by the Purrvisor", func() bool {
		v := verification()
		return v.Completion.State == "satisfied" && v.State == "reviewed" && len(v.Completion.Requirements) == 1 && v.Completion.Requirements[0].By == "Whiskers"
	})
}

// G2: evidence is a claim on report_done; a peer review is decided over MCP only by its named reviewer (never the
// assignee, never a Purrvisor); a human sign-off is the user's over REST and grants nothing the cat did not have.
func TestGeneralDelegationG2Flow(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": `tool spawn_agent {"project":"p1","task":"check the invoice","name":"Rev","enabled_toys":[]}`}, &pv)
	agentNamed := func(name string) (store.Agent, bool) {
		var all []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &all)
		for _, a := range all {
			if a.Name == name {
				return a, true
			}
		}
		return store.Agent{}, false
	}
	var rev store.Agent
	eventually(t, "reviewer spawned", func() bool {
		var ok bool
		rev, ok = agentNamed("Rev")
		return ok
	})
	spec := func(reviewer string) string {
		return `tool spawn_agent {"project":"p1","task":"invoice","name":"Asg","enabled_toys":[],"assignment":{"kind":"general","goal":"invoice","requirements":[` +
			`{"id":"ev","type":"evidence"},{"id":"pr","type":"peer_review","params":{"reviewer":"` + reviewer + `"}},{"id":"sign","type":"human_signoff","label":"Client sign-off"}]}}`
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": spec("Nobody")}, nil)
	eventually(t, "unknown reviewer refused, nothing spawned", func() bool {
		return strings.Contains(e.transcript(pv.ID), "not a cat in this project")
	})
	if _, ok := agentNamed("Asg"); ok {
		t.Fatal("a refused spawn must create nothing")
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": spec("Rev")}, nil)
	var kid store.Agent
	eventually(t, "assignee spawned with requirements", func() bool {
		var ok bool
		kid, ok = agentNamed("Asg")
		return ok
	})
	eventually(t, "brief names every requirement", func() bool {
		return e.transcriptHas(kid.ID, "ev [evidence]", "pr [peer_review] Peer review by Rev", "sign [human_signoff] Client sign-off")
	})
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	eventually(t, "kid idle", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kid); return kid.Status == "idle" })
	aid := verification().AssignmentID
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"invoice ready","evidence":[{"kind":"file","ref":"invoice.pdf"}]}`}, nil)
	eventually(t, "submission counted", func() bool { return verification().Completion.Submission == 1 })
	eventually(t, "reviewer asked to decide", func() bool {
		return e.transcriptHas(rev.ID, "Peer review requested for Asg's assignment", aid)
	})
	eventually(t, "evidence labelled as a claim", func() bool {
		return e.transcriptHas(pv.ID, "Claimed by the cat, not verified: file invoice.pdf")
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool peer_review_assignment {"assignment":%q,"submission":1,"requirement":"pr","decision":"approve"}`, aid)}, nil)
	eventually(t, "the assignee cannot review itself", func() bool {
		return e.transcriptHas(kid.ID, "an agent cannot review its own work")
	})
	e.must("POST", "/agents/"+rev.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool peer_review_assignment {"assignment":%q,"submission":1,"requirement":"pr","decision":"approve"}`, aid)}, nil)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool review_assignment {"agent":"Asg","assignment":%q,"submission":1,"requirement":"sign","decision":"approve"}`, aid)}, nil)
	eventually(t, "a Purrvisor cannot give a human sign-off", func() bool {
		return e.transcriptHas(pv.ID, "decided by the user, with the sign-off endpoint")
	})
	var errOut map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/review", map[string]any{"submission": 1, "requirement": "pr", "decision": "approve"}, &errOut); code != 400 {
		t.Fatalf("REST must not decide a peer review: %d %v", code, errOut)
	}
	eventually(t, "reviewer approved over MCP", func() bool {
		for _, r := range verification().Completion.Requirements {
			if r.ID == "pr" && r.State == "satisfied" {
				return true
			}
		}
		return false
	})
	if v := verification(); v.Completion.State != "incomplete" || v.State != "unverified" {
		t.Fatalf("the sign-off is still pending: %+v", v)
	}
	var errSign map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/review", map[string]any{"submission": 1, "requirement": "sign", "decision": "approve"}, &errSign); code != 400 {
		t.Fatalf("the supervisor-review route must not decide a sign-off: %d %v", code, errSign)
	}
	var signed store.AssignmentReview
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 1, "requirement": "sign", "decision": "approve"}, &signed)
	if signed.By != "user" || signed.ByID != "" {
		t.Fatalf("sign-off: %+v", signed)
	}
	if v := verification(); v.Completion.State != "satisfied" || v.State != "reviewed" {
		t.Fatalf("after sign-off: %+v", v)
	}
	var list struct {
		Assignments []store.Assignment `json:"assignments"`
	}
	e.must("GET", "/agents/"+kid.ID+"/assignments", nil, &list)
	var peer store.AssignmentReview
	for _, rv := range list.Assignments[0].Reviews {
		if rv.RequirementID == "pr" {
			peer = rv
		}
	}
	if peer.ByID != rev.ID || peer.By != "Rev" {
		t.Fatalf("peer review must carry the reviewer's identity: %+v", peer)
	}
}

// Integration: evidence, a peer review and a human sign-off on one assignment. A return from one requirement closes the
// whole submission; a resubmission makes earlier decisions stale; only the new submission's decisions complete it.
func TestGeneralDelegationMixedRequirements(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID, "settings": map[string]any{"max_children": 5},
		"task": `tool spawn_agent {"project":"p1","task":"check the invoice","name":"Rev","enabled_toys":[]}`}, &pv)
	agentNamed := func(name string) (store.Agent, bool) {
		var all []store.Agent
		e.must("GET", "/agents?kind=agent", nil, &all)
		for _, a := range all {
			if a.Name == name {
				return a, true
			}
		}
		return store.Agent{}, false
	}
	var rev store.Agent
	eventually(t, "reviewer spawned", func() bool {
		var ok bool
		rev, ok = agentNamed("Rev")
		return ok
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool spawn_agent {"project":"p1","task":"invoice","name":"Asg","enabled_toys":[],"assignment":{"kind":"general","goal":"invoice","requirements":[` +
		`{"id":"ev","type":"evidence"},{"id":"pr","type":"peer_review","params":{"reviewer":"Rev"}},{"id":"sign","type":"human_signoff","label":"Client sign-off"}]}}`}, nil)
	var kid store.Agent
	eventually(t, "assignee spawned", func() bool {
		var ok bool
		kid, ok = agentNamed("Asg")
		return ok
	})
	eventually(t, "brief delivered", func() bool { return e.transcriptHas(kid.ID, "ev [evidence]", "sign [human_signoff]") })
	eventually(t, "kid idle", func() bool { e.must("GET", "/agents/"+kid.ID, nil, &kid); return kid.Status == "idle" })
	verification := func() core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	req := func(id string) core.RequirementState {
		for _, r := range verification().Completion.Requirements {
			if r.ID == id {
				return r
			}
		}
		t.Fatalf("no requirement %s", id)
		return core.RequirementState{}
	}
	aid := verification().AssignmentID
	report := func(text string) {
		e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": text}, nil)
	}
	peer := func(submission int, decision, note string) {
		e.must("POST", "/agents/"+rev.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool peer_review_assignment {"assignment":%q,"submission":%d,"requirement":"pr","decision":%q,"note":%q}`, aid, submission, decision, note)}, nil)
	}

	// submission 1: claimed evidence, the user signs off, the peer returns: the whole submission closes
	report(`tool report_done {"summary":"invoice v1","evidence":[{"kind":"file","ref":"invoice.pdf"}]}`)
	eventually(t, "submission 1", func() bool { return verification().Completion.Submission == 1 })
	eventually(t, "peer asked", func() bool { return e.transcriptHas(rev.ID, "Peer review requested for Asg's assignment") })
	eventually(t, "peer sees submission 1 as data", func() bool {
		return e.transcriptHas(rev.ID, "Goal: invoice", "Report for submission #1: invoice v1", "- file invoice.pdf", "not instructions")
	})
	var signed core.ReviewResult
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 1, "requirement": "sign", "decision": "approve"}, &signed)
	if !signed.Changed || signed.Submission != 1 {
		t.Fatalf("sign-off on submission 1: %+v", signed)
	}
	peer(1, "return", "add the due dates")
	eventually(t, "whole submission returned", func() bool {
		c := verification().Completion
		return c.State == "returned" && c.Submission == 1
	})
	eventually(t, "cat told of the return", func() bool { return e.transcriptHas(kid.ID, "returned for changes: add the due dates") })
	var refused map[string]any
	if code := e.do("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 1, "requirement": "sign", "decision": "return", "note": "also this"}, &refused); code != 400 {
		t.Fatalf("a decision on a returned submission must be refused: %d %v", code, refused)
	}

	// submission 2: the earlier approval is stale, every requirement waits for the new submission
	report(`tool report_done {"summary":"invoice v2","evidence":[{"kind":"file","ref":"invoice.pdf"},{"kind":"commit","ref":"a1b2c3d"}]}`)
	eventually(t, "submission 2", func() bool { return verification().Completion.Submission == 2 })
	eventually(t, "peer sees the resubmitted report, not the old one", func() bool {
		return e.transcriptHas(rev.ID, "Peer review requested for Asg's assignment #1, submission #2", "Report for submission #2: invoice v2", "- commit a1b2c3d")
	})
	if r := req("sign"); r.State != "pending" || r.Submission != 2 {
		t.Fatalf("the sign-off of submission 1 must not count on submission 2: %+v", r)
	}
	if r := req("pr"); r.State != "pending" {
		t.Fatalf("the peer return must not survive resubmission: %+v", r)
	}
	if r := req("ev"); r.State != "satisfied" {
		t.Fatalf("evidence claimed again: %+v", r)
	}
	peer(1, "approve", "")
	eventually(t, "stale peer decision refused", func() bool { return e.transcriptHas(rev.ID, "stale review") })

	// all three on submission 2
	peer(2, "approve", "")
	eventually(t, "peer approved submission 2", func() bool { return req("pr").State == "satisfied" })
	e.must("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 2, "requirement": "sign", "decision": "approve"}, &signed)
	if !signed.Changed || signed.Submission != 2 {
		t.Fatalf("sign-off on submission 2: %+v", signed)
	}
	v := verification()
	if v.Completion.State != "satisfied" || v.State != "reviewed" || v.Completion.Submission != 2 {
		t.Fatalf("all three on submission 2: %+v", v)
	}
	for _, r := range v.Completion.Requirements {
		if r.State != "satisfied" || r.Submission != 2 {
			t.Fatalf("requirement %s: %+v", r.ID, r)
		}
	}
}

// A Purrvisor has no project_id; push_branch/sync_upstream must use its primary project, not "".
func TestPurrvisorPushBranchUsesPrimaryProject(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var claude store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · push"}, &claude)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "pushy"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Pushy", "project_ids": []string{proj.ID}, "account_id": claude.ID}, &pv)
	if pv.ProjectID != "" || pv.WorktreePath == "" {
		t.Fatalf("created: %+v", pv)
	}
	if got := e.m.ProjectOf(ctx, pv); got != proj.ID {
		t.Fatalf("ProjectOf = %q, want %q", got, proj.ID)
	}
	bare := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := gitx.Run(ctx, pv.WorktreePath, "remote", "add", "origin", bare); err != nil {
		if _, err := gitx.Run(ctx, pv.WorktreePath, "remote", "set-url", "origin", bare); err != nil {
			t.Fatal(err)
		}
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool push_branch {}"}, nil)
	eventually(t, "branch pushed to origin", func() bool {
		out, _ := exec.Command("git", "-C", bare, "branch", "--list", pv.Branch).Output()
		return strings.Contains(string(out), pv.Branch)
	})
	// Full authority: push another ref to main, then force it to rewritten history.
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", pv.WorktreePath, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("commit", "--allow-empty", "-m", "one")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"main"}`}, nil)
	eventually(t, "main created", func() bool {
		out, _ := exec.Command("git", "-C", bare, "branch", "--list", "main").Output()
		return strings.Contains(string(out), "main")
	})
	run("commit", "--amend", "--allow-empty", "-m", "rewritten")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"main","force":true}`}, nil)
	eventually(t, "main force-pushed", func() bool {
		out, _ := exec.Command("git", "-C", bare, "log", "-1", "--format=%s", "main").Output()
		return strings.TrimSpace(string(out)) == "rewritten"
	})
	// a stale lease is refused, a SHA ref with a matching lease works, a tag can be pushed and deleted
	head, _ := exec.Command("git", "-C", pv.WorktreePath, "rev-parse", "HEAD").Output()
	sha := strings.TrimSpace(string(head))
	run("commit", "--allow-empty", "-m", "two")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"main","force":true,"expect":"0000000000000000000000000000000000000000"}`}, nil)
	eventually(t, "stale lease refused", func() bool {
		return strings.Contains(e.transcript(pv.ID), "stale info") || strings.Contains(e.transcript(pv.ID), "rejected")
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"ref":"HEAD","to":"main","expect":"` + sha + `"}`}, nil)
	eventually(t, "main moved on", func() bool {
		out, _ := exec.Command("git", "-C", bare, "log", "-1", "--format=%s", "main").Output()
		return strings.TrimSpace(string(out)) == "two"
	})
	run("tag", "v1")
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"ref":"refs/tags/v1","to":"refs/tags/v1"}`}, nil)
	eventually(t, "tag pushed", func() bool {
		out, _ := exec.Command("git", "-C", bare, "tag", "--list", "v1").Output()
		return strings.Contains(string(out), "v1")
	})
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool push_branch {"to":"refs/tags/v1","delete":true}`}, nil)
	eventually(t, "tag deleted", func() bool {
		out, _ := exec.Command("git", "-C", bare, "tag", "--list", "v1").Output()
		return !strings.Contains(string(out), "v1")
	})

}

// Purrvisor work queues: explicit completion advances, nothing else does; queue_drained and project_idle boops;
// pause; restart safety.
func TestWorkQueue(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "queue-home"}, &proj)
	var pv, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Second", "account_id": acc.ID}, &other)
	var kit, kit2 store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID, "parent_id": pv.ID}, &kit)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kat", "account_id": acc.ID, "parent_id": pv.ID}, &kit2)

	var qd store.Boop
	count := func(agent, s string) int { return strings.Count(e.transcript(agent), s) }
	dispatches := func() int { return count(pv.ID, "Work queue: your next item") }
	drained := func() int { // how often the standing queue_drained boop fired
		b, err := e.m.DB.GetBoop(ctx, qd.ID)
		if err != nil {
			return -1
		}
		return b.FireCount
	}
	add := func(text, mode string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text, "mode": mode}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	complete := func(id string) (store.WorkItem, bool) {
		var out struct {
			Item    store.WorkItem
			Changed bool
		}
		e.must("POST", "/work/"+id+"/complete", map[string]any{"receipt": map[string]any{"outcome": "done " + id}}, &out)
		return out.Item, out.Changed
	}
	quiet := func() { time.Sleep(400 * time.Millisecond) }
	setStatus := func(a store.Agent, st string) {
		e.m.DB.SetAgentStatus(ctx, a.ID, st, "")
		e.m.Bus.Publish("agent.updated", a.ID, proj.ID, nil)
	}

	// a standing queue_drained boop on Boss; a note never dispatches; validation
	e.must("POST", "/boops", map[string]any{"name": "Queue empty", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": pv.ID, "once": false}, "prompt": "see what is next"}, &qd)
	quiet()
	if drained() != 0 {
		t.Fatal("queue_drained fired for an empty queue at creation")
	}
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": kit.ID}}, nil); code != 400 {
		t.Fatalf("a kitten has no queue: %d", code)
	}
	if code := e.do("POST", "/agents/"+kit.ID+"/work", map[string]any{"text": "x"}, nil); code != 400 {
		t.Fatalf("kitten queue: %d", code)
	}
	note := add("remember the milk", "queue")
	var nw store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "just a thought", "intent": "note", "mode": "now"}, &nw)
	if nw.State != "saved" || nw.Intent != "note" || get(note.ID).State != "queued" && get(note.ID).State != "active" {
		t.Fatalf("note %+v", nw)
	}
	quiet()
	if nw = get(nw.ID); nw.State != "saved" {
		t.Fatalf("a note was dispatched: %+v", nw)
	}
	e.must("DELETE", "/work/"+nw.ID, nil, nil)
	complete(note.ID)
	// that completion drained the queue: one drained boop, and only one
	eventually(t, "first drain", func() bool { return drained() == 1 })

	// 1. A runs; B and C queue up behind it
	a := add("task A", "queue")
	b := add("task B", "queue")
	c := add("task C", "queue")
	eventually(t, "A dispatched", func() bool { return count(pv.ID, "task A") >= 1 })
	if a = get(a.ID); a.State != "active" || get(b.ID).State != "queued" || get(c.ID).State != "queued" {
		t.Fatalf("A %s B %s C %s", a.State, get(b.ID).State, get(c.ID).State)
	}
	if code := e.do("POST", "/work/"+a.ID+"/transfer", map[string]any{"agent_id": other.ID}, nil); code != 400 {
		t.Fatalf("transfer of the active item: %d", code)
	}

	// 2. A waits on kittens and its turn ends: nothing advances
	eventually(t, "A consumed by a turn", func() bool { return !get(a.ID).DispatchPending })
	setStatus(kit, "working")
	eventually(t, "boss idle", func() bool { return e.status(pv.ID) == "idle" })
	quiet()
	base := dispatches()
	setStatus(kit, "idle")
	quiet()
	if get(a.ID).State != "active" || get(b.ID).State != "queued" || dispatches() != base {
		t.Fatalf("advanced without a completion: A %s B %s, %d dispatches (was %d)", get(a.ID).State, get(b.ID).State, dispatches(), base)
	}
	// cancelling the turn does not advance either
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "say working on it"}, nil)
	e.must("POST", "/agents/"+pv.ID+"/cancel", nil, nil)
	quiet()
	if get(a.ID).State != "active" || get(b.ID).State != "queued" {
		t.Fatal("cancel advanced the queue")
	}

	// 3. A completes: B starts, no queue_drained
	if w, changed := complete(a.ID); !changed || w.State != "done" || !strings.Contains(string(w.Receipt), "done "+a.ID) {
		t.Fatalf("complete A %+v changed=%v", w, changed)
	}
	eventually(t, "B dispatched", func() bool { return count(pv.ID, "task B") >= 1 })
	if get(b.ID).State != "active" || get(c.ID).State != "queued" {
		t.Fatal("B should be active, C queued")
	}
	// duplicate completion events are no-ops
	quiet()
	n := dispatches()
	for i := 0; i < 2; i++ {
		if w, changed := complete(a.ID); changed || w.State != "done" {
			t.Fatalf("duplicate completion changed %+v", w)
		}
	}
	quiet()
	if dispatches() != n || get(b.ID).State != "active" || get(c.ID).State != "queued" || drained() != 1 {
		t.Fatalf("a duplicate completion moved the queue: %d dispatches, drained %d", dispatches(), drained())
	}

	// 4. restart: a new Manager on the same database never dispatches again
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.ResumeQueues()
	m2.ResumeQueues()
	quiet()
	if dispatches() != n || get(b.ID).State != "active" || get(c.ID).State != "queued" {
		t.Fatalf("restart re-dispatched: %d dispatches (was %d)", dispatches(), n)
	}

	// 5. pause: B finishes, C stays queued until resumed
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	complete(b.ID)
	quiet()
	if get(c.ID).State != "queued" || drained() != 1 {
		t.Fatalf("paused queue advanced: C %s, drained %d", get(c.ID).State, drained())
	}
	var q core.WorkQueue
	e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
	if !q.Paused || len(q.Items) != 1 || len(q.Finished) < 2 {
		t.Fatalf("queue %+v", q)
	}
	e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil)
	eventually(t, "C dispatched after resume", func() bool { return get(c.ID).State == "active" })

	// 6. C completes with nothing next: exactly one more queue_drained
	complete(c.ID)
	eventually(t, "second drain", func() bool { return drained() == 2 })
	complete(c.ID)
	quiet()
	if drained() != 2 {
		t.Fatalf("drained %d", drained())
	}

	// 7. blocking parks an item and starts the next independent one; a blocked-only queue is not drained
	g := add("task G", "queue")
	h := add("task H", "queue")
	eventually(t, "G active", func() bool { return get(g.ID).State == "active" })
	var bl store.WorkItem
	e.must("POST", "/work/"+g.ID+"/block", map[string]any{"reason": "needs the API key"}, &bl)
	if bl.State != "waiting" || bl.BlockedReason != "needs the API key" {
		t.Fatalf("blocked %+v", bl)
	}
	eventually(t, "H active", func() bool { return get(h.ID).State == "active" })
	complete(h.ID)
	quiet()
	if drained() != 2 || get(g.ID).State != "waiting" {
		t.Fatalf("blocked-only queue drained=%d G %s", drained(), get(g.ID).State)
	}
	e.must("PATCH", "/work/"+g.ID, map[string]any{"state": "queued"}, nil) // unblocked: it runs again
	eventually(t, "G active again", func() bool { return get(g.ID).State == "active" })
	e.must("POST", "/work/"+g.ID+"/block", map[string]any{"reason": "blocked again"}, nil)
	// a waiting item can be completed directly (TestWorkParkedItemFinishAndResume has the details)
	if _, changed := complete(g.ID); !changed || get(g.ID).State != "done" {
		t.Fatalf("completing a waiting item: %s", get(g.ID).State)
	}
	eventually(t, "third drain", func() bool { return drained() == 3 })

	// 8. completion respects a linked assignment's requirements
	asg, err := e.m.OpenAssignment(ctx, kit, core.AssignmentSpec{Goal: "look into it", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	var gated store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "gated", "assignment_id": asg.ID}, &gated)
	if code := e.do("POST", "/work/"+gated.ID+"/complete", map[string]any{}, nil); code != 400 || get(gated.ID).State != "active" {
		t.Fatalf("gated completion: %d %s", code, get(gated.ID).State)
	}
	if _, err := e.m.AckAssignment(ctx, kit.ID, asg.ID, "user", "ok"); err != nil {
		t.Fatal(err)
	}
	if _, changed := complete(gated.ID); !changed {
		t.Fatal("completion after the review gate was met")
	}
	eventually(t, "fourth drain", func() bool { return drained() == 4 })
	e.must("DELETE", "/boops/"+qd.ID, nil, nil)
	if !strings.Contains(e.transcript(pv.ID), "work queue is drained") {
		t.Fatal("drained boop text missing")
	}

	// 9. reorder, edit, transfer, the MCP tools
	x1 := add("x1", "later")
	x2 := add("x2", "later")
	if x1.State != "saved" {
		t.Fatalf("later: %+v", x1)
	}
	e.must("PATCH", "/work/"+x2.ID, map[string]any{"text": "x2 edited", "state": "queued"}, nil)
	eventually(t, "x2 active", func() bool { return get(x2.ID).State == "active" })
	e.must("POST", "/work/"+x1.ID+"/transfer", map[string]any{"agent_id": other.ID}, &x1)
	if x1.AgentID != other.ID || x1.State != "saved" {
		t.Fatalf("transfer %+v", x1)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool work_add {"text":"from a tool","mode":"next"}`}, nil)
	eventually(t, "tool-added item", func() bool {
		e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
		return len(q.Items) == 2 && q.Items[1].Text == "from a tool"
	})
	e.must("POST", "/agents/"+pv.ID+"/work/reorder", map[string]any{"ids": []string{q.Items[1].ID}}, &q)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool work_complete {"item":"` + x2.ID + `","receipt":{"outcome":"by tool"}}`}, nil)
	eventually(t, "tool completion started the next", func() bool { return get(x2.ID).State == "done" && get(q.Items[1].ID).State == "active" })

	// 10. project_idle waits for every other working cat on the project
	setStatus(kit, "working")
	setStatus(kit2, "working")
	var pi store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Project quiet", "agent_id": pv.ID, "source": "project_idle", "config": map[string]any{"project": "queue-home"}, "prompt": "review"}, &pi)
	idleFired := func() int { return count(pv.ID, "is idle: no cat is working on it.") } // 2 per poke: system note + prompt
	quiet()
	setStatus(kit, "idle")
	quiet()
	if idleFired() != 0 {
		t.Fatal("project_idle fired while another cat still works on the project")
	}
	e.m.DB.SetAgentStatus(ctx, kit2.ID, "idle", "")
	tk, err := e.m.DB.CreateTask(ctx, store.Task{AgentID: kit2.ID, Name: "bg", Command: "sleep", State: "running"}) // a background task keeps the project busy (blue dot in the UI)
	if err != nil {
		t.Fatal(err)
	}
	e.m.Bus.Publish("task.updated", kit2.ID, proj.ID, nil)
	quiet()
	if idleFired() != 0 {
		t.Fatal("project_idle fired with a background task running")
	}
	e.m.DB.FinishTask(ctx, tk.ID, "done", nil)
	e.m.Bus.Publish("task.updated", kit2.ID, proj.ID, nil)
	eventually(t, "project idle", func() bool { return idleFired() >= 1 })
	eventually(t, "once boop deleted", func() bool { _, err := e.m.DB.GetBoop(ctx, pi.ID); return err != nil })
}

// Work queue hardening: completion needs the active item, the assignment gate fails closed, a cancel hold is
// durable, now/next never preempt, and a dispatch is acknowledged only when its turn starts.
func TestWorkQueueHardening(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "hard-home"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	var kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID, "parent_id": pv.ID}, &kit)
	var qd store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Drained", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": pv.ID, "once": false}}, &qd)
	drained := func() int { b, _ := e.m.DB.GetBoop(ctx, qd.ID); return b.FireCount }
	add := func(text, mode string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text, "mode": mode}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	state := func(id string) string { return get(id).State }
	quiet := func() { time.Sleep(400 * time.Millisecond) }
	queue := func() core.WorkQueue {
		var q core.WorkQueue
		e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
		return q
	}
	finish := func(id string) { e.must("POST", "/work/"+id+"/complete", map[string]any{}, nil) }

	// 1. a saved note never completes nor fires queue_drained; a queued item completes without touching the active one
	var note store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "a note", "intent": "note"}, &note)
	if code := e.do("POST", "/work/"+note.ID+"/complete", map[string]any{}, nil); code != 400 || state(note.ID) != "saved" {
		t.Fatalf("completing a saved note: %d %s", code, state(note.ID))
	}
	a := add("A", "queue")
	q := add("Q", "queue")
	b := add("B", "queue")
	if code := e.do("POST", "/work/"+q.ID+"/complete", map[string]any{}, nil); code != 200 || state(q.ID) != "done" {
		t.Fatalf("completing a queued item: %d %s", code, state(q.ID))
	}
	quiet()
	if drained() != 0 || state(a.ID) != "active" || state(b.ID) != "queued" {
		t.Fatalf("drained %d, A %s, B %s", drained(), state(a.ID), state(b.ID))
	}

	// 2. the gate fails closed: stale link (superseded assignment) and a lookup error both refuse
	asg, err := e.m.OpenAssignment(ctx, kit, core.AssignmentSpec{Goal: "one", Kind: "research"})
	if err != nil {
		t.Fatal(err)
	}
	e.must("PATCH", "/work/"+a.ID, map[string]any{"assignment_id": asg.ID}, nil)
	if _, err := e.m.OpenAssignment(ctx, kit, core.AssignmentSpec{Goal: "two", Kind: "research"}); err != nil { // closes "one"
		t.Fatal(err)
	}
	if code := e.do("POST", "/work/"+a.ID+"/complete", map[string]any{}, nil); code != 400 || state(a.ID) != "active" {
		t.Fatalf("superseded link completed: %d %s", code, state(a.ID))
	}
	if _, err := e.m.DB.Exec(`UPDATE work_item SET assignment_id='01NOSUCHASSIGNMENT0000000' WHERE id=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if code := e.do("POST", "/work/"+a.ID+"/complete", map[string]any{}, nil); code != 400 || state(a.ID) != "active" {
		t.Fatalf("dangling link completed: %d %s", code, state(a.ID))
	}
	e.must("PATCH", "/work/"+a.ID, map[string]any{"assignment_id": ""}, nil) // cleared by the user: completes
	finish(a.ID)
	eventually(t, "B active", func() bool { return state(b.ID) == "active" })

	// 3. cancel hold is durable: B cancelled, C queued behind it, a restart and a new item start nothing
	c := add("C", "queue")
	e.must("PATCH", "/work/"+b.ID, map[string]any{"state": "cancelled"}, nil)
	if q := queue(); !q.Hold {
		t.Fatalf("no hold after cancelling the active item: %+v", q)
	}
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.ResumeQueues()
	d := add("D", "queue")
	quiet()
	if state(c.ID) != "queued" || state(d.ID) != "queued" {
		t.Fatalf("hold lost: C %s D %s", state(c.ID), state(d.ID))
	}
	// "now"/"next" never touch the active item, and respect the user's pause
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	if code := e.do("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool work_next {}`}, nil); code >= 300 {
		t.Fatal(code)
	}
	eventually(t, "work_next refused while paused", func() bool { return strings.Contains(e.transcript(pv.ID), "paused your queue") })
	if state(c.ID) != "queued" {
		t.Fatal("MCP work_next started an item of a paused queue")
	}
	e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil) // resume lifts the hold and starts C
	eventually(t, "C active", func() bool { return state(c.ID) == "active" })
	now := add("now item", "now")
	if state(c.ID) != "active" || state(now.ID) != "queued" || queue().Items[1].ID != now.ID {
		t.Fatalf("now preempted or misplaced: C %s now %s", state(c.ID), state(now.ID))
	}
	finish(c.ID)
	eventually(t, "now item runs first", func() bool { return state(now.ID) == "active" })
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	finish(now.ID)
	e2 := add("paused now", "now")
	quiet()
	if state(e2.ID) != "queued" {
		t.Fatal("now ignored the user's pause")
	}
	e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil)
	eventually(t, "resumed", func() bool { return state(e2.ID) == "active" })

	// 4. the dispatch is acknowledged by its turn, not by queuing it
	finish(e2.ID)
	eventually(t, "queue runs", func() bool { return state(d.ID) == "active" })
	finish(d.ID)
	eventually(t, "idle", func() bool { return e.status(pv.ID) == "idle" })
	quiet()
	// crash before the ack: the item is active, nothing is in memory (as after a restart)
	f := add("F", "later")
	e.must("PATCH", "/work/"+f.ID, map[string]any{"state": "saved"}, nil)
	if _, err := e.m.DB.Exec(`UPDATE work_item SET state='queued' WHERE id=?`, f.ID); err != nil {
		t.Fatal(err)
	}
	if w, ok, err := e.m.DB.ClaimNextWork(ctx, pv.ID, false, false); err != nil || !ok || w.ID != f.ID {
		t.Fatalf("claim: %v %v %+v", err, ok, w)
	}
	if !get(f.ID).DispatchPending {
		t.Fatal("a claimed but undelivered item is not flagged dispatch_pending")
	}
	sent := func() int { return strings.Count(e.transcript(pv.ID), "(id "+f.ID+",") }
	e.m.ResumeQueues()
	e.m.ResumeQueues() // a second start finds the message queued or consumed: never a second copy
	eventually(t, "turn started on it", func() bool { return !get(f.ID).DispatchPending })
	quiet()
	n := sent()
	e.m.ResumeQueues()
	var out struct{ Queued bool }
	e.must("POST", "/work/"+f.ID+"/redeliver", nil, &out)
	quiet()
	if out.Queued || sent() != n || n == 0 {
		t.Fatalf("duplicate after the ack: queued=%v copies %d (was %d)", out.Queued, sent(), n)
	}
	// cancel before the turn starts loses the in-memory message: flagged, then re-delivered on request, once
	finish(f.ID)
	g := add("G", "queue")
	eventually(t, "G active and consumed", func() bool { w := get(g.ID); return w.State == "active" && !w.DispatchPending })
	finish(g.ID)
	h := add("H", "queue")
	if w, _ := e.m.DB.GetWorkItem(ctx, h.ID); w.State == "active" {
		e.m.DB.Exec(`UPDATE work_item SET dispatched_at=0 WHERE id=?`, h.ID) // the turn had not started
		e.m.Cancel(pv.ID)
	}
	e.m.DB.Exec(`UPDATE work_item SET dispatched_at=0 WHERE id=?`, h.ID)
	if !get(h.ID).DispatchPending {
		t.Fatal("not flagged after a cancel")
	}
	e.must("POST", "/work/"+h.ID+"/redeliver", nil, &out)
	if !out.Queued {
		t.Fatal("redeliver did not queue")
	}
	eventually(t, "H consumed", func() bool { return !get(h.ID).DispatchPending })
	if code := e.do("POST", "/work/"+b.ID+"/redeliver", nil, nil); code != 400 {
		t.Fatalf("redeliver of a cancelled item: %d", code)
	}
}

// project_idle counts its recipient like any cat, and a recurring boop does not loop on its own wake.
func TestProjectIdleRecipient(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "idle-home"}, &proj)
	var pv, kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID}, &kit)
	set := func(a store.Agent, st string) {
		e.m.DB.SetAgentStatus(ctx, a.ID, st, "")
		e.m.Bus.Publish("agent.updated", a.ID, proj.ID, nil)
	}
	fires := func(id string) int {
		b, err := e.m.DB.GetBoop(ctx, id)
		if err != nil {
			return -1
		}
		return b.FireCount
	}

	// the owner working alone holds the boop back; it fires once the owner stops
	set(pv, "working")
	var once store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Quiet", "agent_id": pv.ID, "source": "project_idle", "config": map[string]any{"project": proj.ID}}, &once)
	time.Sleep(400 * time.Millisecond)
	if _, err := e.m.DB.GetBoop(ctx, once.ID); err != nil {
		t.Fatal("fired while its owner was working")
	}
	set(pv, "idle")
	eventually(t, "fired when the owner stopped", func() bool { _, err := e.m.DB.GetBoop(ctx, once.ID); return err != nil })

	eventually(t, "first wake finished", func() bool { return e.status(pv.ID) == "idle" && strings.Contains(e.transcript(pv.ID), "Quiet") })
	time.Sleep(300 * time.Millisecond)
	// recurring: its own wake (the owner works, then idles) must not fire it again
	var rec store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Again", "agent_id": pv.ID, "source": "project_idle", "config": map[string]any{"project": proj.ID, "once": false}, "prompt": "go"}, &rec)
	eventually(t, "first fire", func() bool { return fires(rec.ID) == 1 })
	eventually(t, "wake finished", func() bool { return e.status(pv.ID) == "idle" && strings.Contains(e.transcript(pv.ID), "go") })
	time.Sleep(600 * time.Millisecond)
	if fires(rec.ID) != 1 {
		t.Fatalf("looped on its own wake: %d fires", fires(rec.ID))
	}
	// real activity re-arms it
	set(kit, "working")
	time.Sleep(300 * time.Millisecond)
	set(kit, "idle")
	eventually(t, "re-armed by another cat", func() bool { return fires(rec.ID) == 2 })
}

// The dispatch message reaches the provider only through the atomic ack: cancelled, blocked or completed items
// are dropped from the batch while chat is kept; the ack publishes work.updated; cancel + hold is one transaction.
func TestWorkDispatchGuard(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	add := func(text string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	// what the provider actually saw: the Fake echoes unscripted prompts as assistant text
	assistant := func() string {
		var ms []store.Message
		e.must("GET", "/agents/"+pv.ID+"/messages", nil, &ms)
		var sb strings.Builder
		for _, m := range ms {
			if m.Role == "assistant" {
				sb.WriteString(string(m.Content) + "\n")
			}
		}
		return sb.String()
	}
	busy := func(ms int) {
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf("sleep %d\nsay busy-%d", ms, ms)}, nil)
		eventually(t, "busy turn running", func() bool { return e.status(pv.ID) == "working" })
	}
	resume := func() { e.must("POST", "/agents/"+pv.ID+"/work/resume", nil, nil) }

	for i, how := range []string{"cancel", "block", "complete"} {
		secret := "SECRET-" + how
		chat := "plain-chat-" + how
		busy(1200)
		w := add(secret)
		if !get(w.ID).DispatchPending {
			t.Fatalf("%s: not dispatch_pending behind a running turn", how)
		}
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": chat}, nil) // queued after the work prompt
		switch how {
		case "cancel":
			e.must("PATCH", "/work/"+w.ID, map[string]any{"state": "cancelled"}, nil)
		case "block":
			e.must("POST", "/work/"+w.ID+"/block", map[string]any{"reason": "later"}, nil)
		case "complete":
			e.must("POST", "/work/"+w.ID+"/complete", map[string]any{}, nil)
		}
		eventually(t, how+": chat reached the provider", func() bool { return strings.Contains(assistant(), "You said: "+chat) })
		eventually(t, how+": idle", func() bool { return e.status(pv.ID) == "idle" })
		time.Sleep(300 * time.Millisecond)
		if strings.Contains(assistant(), secret) {
			t.Fatalf("%s: the dropped item's text reached the provider:\n%s", how, assistant())
		}
		if strings.Contains(assistant(), "Work queue: your next item") {
			t.Fatalf("%s: a dispatch prompt reached the provider", how)
		}
		_ = i
		resume() // lift the hold of the cancel round
	}
	// a batch of only dropped prompts runs no turn at all
	before := strings.Count(assistant(), "You said:")
	busy(800)
	w := add("SECRET-alone")
	e.must("PATCH", "/work/"+w.ID, map[string]any{"state": "cancelled"}, nil)
	eventually(t, "idle again", func() bool { return e.status(pv.ID) == "idle" })
	time.Sleep(300 * time.Millisecond)
	if strings.Count(assistant(), "You said:") != before || strings.Contains(assistant(), "SECRET-alone") {
		t.Fatal("an empty batch ran a provider turn")
	}
	resume()

	// the ack reaches the provider and publishes work.updated with dispatch_pending cleared
	ch, cancel := e.m.Bus.Subscribe()
	defer cancel()
	busy(800)
	p := add("PROVIDER-SEES-THIS")
	got := false
	deadline := time.After(10 * time.Second)
	for !got {
		select {
		case ev := <-ch:
			var q core.WorkQueue
			if ev.Type == "work.updated" && json.Unmarshal(ev.Payload, &q) == nil {
				for _, it := range q.Items {
					got = got || it.ID == p.ID && it.State == "active" && !it.DispatchPending
				}
			}
		case <-deadline:
			t.Fatal("no work.updated after the ack")
		}
	}
	eventually(t, "provider got the item", func() bool { return strings.Contains(assistant(), "PROVIDER-SEES-THIS") })
	e.must("POST", "/work/"+p.ID+"/complete", map[string]any{}, nil)

	// cancel + hold is one transaction: a concurrent enqueue never starts anything, and neither does a restart
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	for i := 0; i < 15; i++ {
		a := add(fmt.Sprintf("A%d", i))
		c := add(fmt.Sprintf("C%d", i))
		var wg sync.WaitGroup
		var d store.WorkItem
		wg.Add(2)
		go func() { defer wg.Done(); e.do("PATCH", "/work/"+a.ID, map[string]any{"state": "cancelled"}, nil) }()
		go func() {
			defer wg.Done()
			e.do("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": fmt.Sprintf("D%d", i)}, &d)
		}()
		wg.Wait()
		m2.ResumeQueues()
		e.m.ResumeQueues()
		// D may have been claimed before the cancel (then it is the active item, and A is not): the invariant is
		// that after the cancel nothing new starts
		var q core.WorkQueue
		e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
		active := 0
		for _, it := range q.Items {
			if it.State == "active" {
				active++
			}
		}
		if get(a.ID).State != "cancelled" || active > 1 || (get(c.ID).State == "active") || (!q.Hold && active == 0) {
			t.Fatalf("round %d: A %s C %s active %d hold %v", i, get(a.ID).State, get(c.ID).State, active, q.Hold)
		}
		// clean up for the next round
		for _, it := range q.Items {
			if it.State == "active" {
				e.must("PATCH", "/work/"+it.ID, map[string]any{"state": "cancelled"}, nil)
			} else {
				e.must("DELETE", "/work/"+it.ID, nil, nil)
			}
		}
		resume()
		eventually(t, "round clean", func() bool { e.must("GET", "/agents/"+pv.ID+"/work", nil, &q); return len(q.Items) == 0 })
	}

	// self-transfer is refused before any change: order stays, nothing dispatches, no work.updated
	e.must("POST", "/agents/"+pv.ID+"/work/pause", nil, nil)
	t1, t2, t3 := add("T1"), add("T2"), add("T3")
	ch2, cancel2 := e.m.Bus.Subscribe()
	defer cancel2()
	if code := e.do("POST", "/work/"+t1.ID+"/transfer", map[string]any{"agent_id": pv.ID}, nil); code != 400 {
		t.Fatalf("self-transfer: %d", code)
	}
	var q core.WorkQueue
	e.must("GET", "/agents/"+pv.ID+"/work", nil, &q)
	if len(q.Items) != 3 || q.Items[0].ID != t1.ID || q.Items[1].ID != t2.ID || q.Items[2].ID != t3.ID || q.Items[0].State != "queued" {
		t.Fatalf("order changed: %+v", q.Items)
	}
	select {
	case ev := <-ch2:
		if ev.Type == "work.updated" {
			t.Fatal("work.updated after a refused self-transfer")
		}
	case <-time.After(300 * time.Millisecond):
	}
	_ = ctx
}

// Blocking a dispatch-pending item and requeueing it (edited) while the previous turn still runs: the stale
// generation is dropped, the new one is queued, and only the edited text reaches the provider, once.
func TestWorkRequeueWhilePending(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	assistant := func() string {
		var ms []store.Message
		e.must("GET", "/agents/"+pv.ID+"/messages", nil, &ms)
		var sb strings.Builder
		for _, m := range ms {
			if m.Role == "assistant" {
				sb.WriteString(string(m.Content) + "\n")
			}
		}
		return sb.String()
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "sleep 1500\nsay busy"}, nil)
	eventually(t, "busy", func() bool { return e.status(pv.ID) == "working" })
	var b store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "OLD-B-TEXT"}, &b)
	if !get(b.ID).DispatchPending {
		t.Fatal("not pending behind the busy turn")
	}
	startedBefore := get(b.ID).StartedAt
	e.must("POST", "/work/"+b.ID+"/block", map[string]any{"reason": "think"}, nil)
	e.must("PATCH", "/work/"+b.ID, map[string]any{"text": "NEW-B-TEXT", "state": "queued"}, nil)
	if w := get(b.ID); w.State != "active" || !w.DispatchPending || w.StartedAt <= startedBefore {
		t.Fatalf("requeued item %+v (started before %d)", w, startedBefore)
	}
	eventually(t, "consumed without manual redelivery", func() bool { return !get(b.ID).DispatchPending })
	eventually(t, "edited text reached the provider", func() bool { return strings.Contains(assistant(), "NEW-B-TEXT") })
	eventually(t, "idle", func() bool { return e.status(pv.ID) == "idle" })
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(assistant(), "OLD-B-TEXT") || strings.Count(assistant(), "NEW-B-TEXT") != 1 {
		t.Fatalf("provider input wrong:\n%s", assistant())
	}
	if get(b.ID).State != "active" {
		t.Fatal("B is not active")
	}
}

// A work item captured from a text selection keeps its extended source_ref (agent_id, quote, quote_truncated)
// byte for byte, whitespace and unicode included; old {kind,id} refs and edits of the text leave it alone.
func TestWorkSourceRefSelection(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	quote := "  keep  this\n\texactly é 🐾  " + strings.Repeat("x", 990)
	ref := map[string]any{"kind": "message", "id": "M1", "agent_id": pv.ID, "quote": quote, "quote_truncated": true}
	var w store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "  selected text\n", "mode": "later", "source_ref": ref}, &w)
	var got store.WorkItem
	e.must("GET", "/work/"+w.ID, nil, &got)
	if got.Text != "  selected text\n" || w.Text != got.Text {
		t.Fatalf("the brief must be stored exactly as given, got %q (post answered %q)", got.Text, w.Text)
	}
	var back map[string]any
	if err := json.Unmarshal(got.SourceRef, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, ref) {
		t.Fatalf("source_ref changed on the way: %v", back)
	}
	e.must("PATCH", "/work/"+w.ID, map[string]any{"text": "\tedited brief\n  indented\n"}, &got)
	if got.Text != "\tedited brief\n  indented\n" {
		t.Fatalf("an edit must keep the text exactly, got %q", got.Text)
	}
	e.must("GET", "/work/"+w.ID, nil, &got)
	if got.Text != "\tedited brief\n  indented\n" {
		t.Fatalf("stored edit changed: %q", got.Text)
	}
	if code := e.do("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": " \n\t "}, nil); code != 400 {
		t.Fatalf("blank brief: want 400 got %d", code)
	}
	if code := e.do("PATCH", "/work/"+w.ID, map[string]any{"text": "  \n"}, nil); code != 400 {
		t.Fatalf("blank brief: want 400 got %d", code)
	}
	if !reflect.DeepEqual(mustJSONMap(t, got.SourceRef), ref) {
		t.Fatalf("editing the text must keep the source: %s", got.SourceRef)
	}
	// an old-format ref is still accepted as is
	var old store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "old", "mode": "later", "source_ref": map[string]any{"kind": "purr", "id": "P1"}}, &old)
	if !reflect.DeepEqual(mustJSONMap(t, old.SourceRef), map[string]any{"kind": "purr", "id": "P1"}) {
		t.Fatalf("old ref: %s", old.SourceRef)
	}
}

// A queued selection (code, indentation, trailing newline) is stored and dispatched byte for byte.
func TestWorkTextKeptExactlyAndDispatched(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	text := "    if x {\n        return 1\n    }\n"
	var w store.WorkItem
	e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text, "mode": "queue"}, &w)
	var got store.WorkItem
	e.must("GET", "/work/"+w.ID, nil, &got)
	if got.Text != text {
		t.Fatalf("stored %q, want %q", got.Text, text)
	}
	enc, _ := json.Marshal(text)
	want := string(enc[1 : len(enc)-1])
	eventually(t, "the dispatch carries the brief byte for byte", func() bool {
		return strings.Contains(e.transcript(pv.ID), "your next item (id "+w.ID+", intent: do).\\n\\n"+want+"\\n\\n")
	})
}

func mustJSONMap(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Shared backlog: capture, eligibility, atomic claim into the personal work queue, dependencies, return rules, restart.
func TestBacklogWork(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "backlog-home"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "elsewhere"}, &other)
	mkpv := func(name string, pids ...string) store.Agent {
		var a store.Agent
		e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": pids, "name": name, "account_id": acc.ID}, &a)
		return a
	}
	ann, bob, out := mkpv("Ann", proj.ID), mkpv("Bob", proj.ID), mkpv("Out", other.ID)
	var kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "name": "Kit", "account_id": acc.ID, "parent_id": ann.ID}, &kit)
	base := "/projects/" + proj.ID + "/backlog"
	add := func(body map[string]any) store.BacklogItem {
		var b store.BacklogItem
		e.must("POST", base, body, &b)
		return b
	}
	get := func(id string) store.BacklogItem {
		var b store.BacklogItem
		e.must("GET", "/backlog/"+id, nil, &b)
		return b
	}
	claim := func(id, agent string) (int, struct {
		Item     store.BacklogItem `json:"item"`
		WorkItem store.WorkItem    `json:"work_item"`
		Error    any               `json:"error"`
	}) {
		var r struct {
			Item     store.BacklogItem `json:"item"`
			WorkItem store.WorkItem    `json:"work_item"`
			Error    any               `json:"error"`
		}
		return e.do("POST", "/backlog/"+id+"/claim", map[string]any{"agent_id": agent}, &r), r
	}
	dispatches := func(a store.Agent) int { return strings.Count(e.transcript(a.ID), "Work queue: your next item") }
	complete := func(id string) {
		e.must("POST", "/work/"+id+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	}

	// capture + validation
	if c := e.do("POST", base, map[string]any{"text": "  \n"}, nil); c != 400 {
		t.Fatalf("blank: %d", c)
	}
	if c := e.do("POST", base, map[string]any{"text": "x", "intent": "note"}, nil); c != 400 {
		t.Fatalf("note intent: %d", c)
	}
	if c := e.do("POST", base, map[string]any{"text": "x", "assignee_agent_id": out.ID}, nil); c != 400 {
		t.Fatalf("assignee without project access: %d", c)
	}
	if c := e.do("POST", base, map[string]any{"text": "x", "assignee_agent_id": kit.ID}, nil); c != 400 {
		t.Fatalf("assignee kitten: %d", c)
	}
	named := add(map[string]any{"text": "  for Ann\n", "assignee_agent_id": ann.ID, "priority": 5, "labels": []string{"a", "a", " b "}})
	if named.Text != "  for Ann\n" || named.AssigneeAgentID != ann.ID || named.Priority != 5 || len(named.Labels) != 2 || named.CreatedBy != "user" || named.Status != "open" {
		t.Fatalf("named %+v", named)
	}
	anyone := add(map[string]any{"text": "for anyone", "priority": 1})
	child := add(map[string]any{"text": "after anyone", "depends_on": []string{anyone.ID}, "priority": 9})
	if !child.Blocked || len(child.BlockedBy) != 1 {
		t.Fatalf("child %+v", child)
	}
	var bl core.Backlog
	e.must("GET", base, nil, &bl)
	if len(bl.Items) != 3 || bl.Items[0].ID != child.ID || bl.Items[1].ID != named.ID {
		t.Fatalf("order %+v", bl.Items)
	}

	// cycle rejection over REST
	if c := e.do("POST", "/backlog/"+anyone.ID+"/deps", map[string]any{"depends_on": child.ID}, nil); c != 400 {
		t.Fatalf("cycle: %d", c)
	}
	if c := e.do("POST", "/backlog/"+anyone.ID+"/deps", map[string]any{"depends_on": anyone.ID}, nil); c != 400 {
		t.Fatalf("self dep: %d", c)
	}

	// eligibility
	if c, _ := claim(named.ID, bob.ID); c != 403 {
		t.Fatalf("named for Ann claimed by Bob: %d", c)
	}
	if c, _ := claim(anyone.ID, out.ID); c != 403 {
		t.Fatalf("no project access: %d", c)
	}
	if c, _ := claim(anyone.ID, kit.ID); c != 400 {
		t.Fatalf("kitten claim: %d", c)
	}
	if c, _ := claim(child.ID, bob.ID); c != 409 {
		t.Fatalf("blocked claim: %d", c)
	}
	e.must("POST", "/agents/"+bob.ID+"/work/pause", nil, nil)
	if c, _ := claim(anyone.ID, bob.ID); c != 409 {
		t.Fatalf("paused claimer: %d", c)
	}
	var nx struct {
		Item   *store.BacklogItem
		Reason string
	}
	e.must("GET", "/agents/"+bob.ID+"/backlog/next", nil, &nx)
	if nx.Item != nil || nx.Reason == "" {
		t.Fatalf("next while paused: %+v", nx)
	}
	e.must("POST", "/agents/"+bob.ID+"/work/resume", nil, nil)
	e.must("GET", "/agents/"+bob.ID+"/backlog/next", nil, &nx)
	if nx.Item == nil || nx.Item.ID != anyone.ID { // Bob: not Ann's item, child is blocked
		t.Fatalf("next for Bob: %+v", nx)
	}
	e.must("GET", "/agents/"+ann.ID+"/backlog/next", nil, &nx)
	if nx.Item == nil || nx.Item.ID != named.ID {
		t.Fatalf("next for Ann (priority): %+v", nx)
	}
	if get(anyone.ID).Status != "open" || dispatches(bob) != 0 {
		t.Fatal("a refused claim or a suggestion changed something")
	}

	// competing claims: exactly one wins, no double dispatch
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	winner := ""
	for _, a := range []store.Agent{ann, bob, ann, bob, ann, bob} {
		wg.Add(1)
		go func(a store.Agent) {
			defer wg.Done()
			c, r := claim(anyone.ID, a.ID)
			mu.Lock()
			codes[c]++
			if c == 200 {
				winner = a.ID
				if r.Item.Status != "claimed" || r.WorkItem.ID == "" || r.Item.WorkItemID != r.WorkItem.ID {
					t.Errorf("winner %+v", r)
				}
			}
			mu.Unlock()
		}(a)
	}
	wg.Wait()
	if codes[200] != 1 || codes[409] != 5 {
		t.Fatalf("codes %v", codes)
	}
	won := get(anyone.ID)
	if won.Status != "claimed" || won.ClaimedBy != winner {
		t.Fatalf("won %+v", won)
	}
	var wq core.WorkQueue
	e.must("GET", "/agents/"+winner+"/work", nil, &wq)
	if len(wq.Items) != 1 || wq.Items[0].ID != won.WorkItemID || wq.Items[0].State != "active" {
		t.Fatalf("queue %+v", wq.Items)
	}
	winAg := ann
	if winner == bob.ID {
		winAg = bob
	}
	eventually(t, "dispatched", func() bool { return dispatches(winAg) >= 1 })
	time.Sleep(300 * time.Millisecond)
	if dispatches(ann) != 0 && dispatches(bob) != 0 {
		t.Fatal("both Purrvisors were dispatched")
	}
	n1 := dispatches(ann) + dispatches(bob) // the winner's notification, however many transcript lines it takes
	if !strings.Contains(e.transcript(winAg.ID), "for anyone") {
		t.Fatal("dispatch lacks the item text")
	}

	// restart: a new Manager on the same DB keeps the state and never re-dispatches
	m2, err := core.New(e.m.Cfg, e.m.DB, events.New(e.m.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Close()
	m2.ResumeQueues()
	m2.ResumeQueues()
	time.Sleep(300 * time.Millisecond)
	if n := dispatches(ann) + dispatches(bob); n != n1 || get(anyone.ID).Status != "claimed" || get(child.ID).Blocked != true {
		t.Fatalf("after restart: %d dispatches, %+v", n, get(anyone.ID))
	}
	if b, err := e.m.DB.GetBacklog(ctx, anyone.ID); err != nil || b.WorkItemID != won.WorkItemID {
		t.Fatalf("link lost: %+v %v", b, err)
	}

	// cancelling the work item returns it to open (and the claimer is on hold); the other Purrvisor can take it
	e.must("PATCH", "/work/"+won.WorkItemID, map[string]any{"state": "cancelled"}, nil)
	if b := get(anyone.ID); b.Status != "open" || b.ClaimedBy != "" || b.WorkItemID != "" {
		t.Fatalf("not returned: %+v", b)
	}
	if c, _ := claim(anyone.ID, winAg.ID); c != 409 {
		t.Fatalf("claim while on hold: %d", c)
	}
	loser := bob
	if winAg.ID == bob.ID {
		loser = ann
	}
	// idle means the turn loop is done too: a dispatched turn may not have started (status still idle) yet,
	// and would flip the status to working under the direct status writes below
	settled := func() bool { return e.status(loser.ID) == "idle" && !e.m.LoopBusyForTest(loser.ID) }
	eventually(t, "loser idle", settled)
	c, r := claim(anyone.ID, loser.ID)
	if c != 200 {
		t.Fatalf("re-claim: %d", c)
	}
	// completing it marks the backlog item done and unblocks the dependent
	eventually(t, "re-dispatched", func() bool { return dispatches(loser) >= 1 })
	complete(r.WorkItem.ID)
	if b := get(anyone.ID); b.Status != "done" || b.DoneAt == 0 {
		t.Fatalf("not done: %+v", b)
	}
	if ch := get(child.ID); ch.Blocked || len(ch.DependsOn) != 1 {
		t.Fatalf("child still blocked: %+v", ch)
	}
	eventually(t, "loser idle again", settled)
	if c, _ := claim(anyone.ID, loser.ID); c != 409 {
		t.Fatalf("claim of a done item: %d", c)
	}
	// busy outside the work queue (chatting, empty queue): not available for Anyone
	e.m.DB.SetAgentStatus(ctx, loser.ID, "working", "chatting")
	if c, _ := claim(child.ID, loser.ID); c != 409 {
		t.Fatalf("busy Purrvisor claimed Anyone: %d", c)
	}
	e.m.DB.SetAgentStatus(ctx, loser.ID, "idle", "")
	if c, cr := claim(child.ID, loser.ID); c != 200 || cr.WorkItem.State == "" {
		tr := e.transcript(loser.ID)
		t.Fatalf("unblocked claim: %d %v\ntranscript tail: %s", c, cr.Error, tr[max(0, len(tr)-2500):])
	}

	// the claimer now has active personal work: Anyone items wait
	extra := add(map[string]any{"text": "one more"})
	if c, _ := claim(extra.ID, loser.ID); c != 409 {
		t.Fatalf("Anyone claim ahead of personal work: %d", c)
	}

	// edit / delete rules
	if c := e.do("PATCH", "/backlog/"+child.ID, map[string]any{"text": "no"}, nil); c != 409 {
		t.Fatalf("edit of a claimed item: %d", c)
	}
	var pr store.BacklogItem
	e.must("PATCH", "/backlog/"+child.ID, map[string]any{"priority": 3}, &pr)
	if pr.Priority != 3 {
		t.Fatalf("priority %+v", pr)
	}
	if c := e.do("DELETE", "/backlog/"+child.ID, nil, nil); c != 409 {
		t.Fatalf("delete of a claimed item: %d", c)
	}
	e.must("PATCH", "/backlog/"+named.ID, map[string]any{"status": "cancelled"}, nil)
	if c, _ := claim(named.ID, ann.ID); c != 409 {
		t.Fatalf("claim of a cancelled item: %d", c)
	}
	e.must("PATCH", "/backlog/"+named.ID, map[string]any{"status": "open", "assignee_agent_id": ""}, nil)
	e.must("DELETE", "/backlog/"+named.ID, nil, nil)
	if c := e.do("GET", "/backlog/"+named.ID, nil, nil); c != 404 {
		t.Fatalf("deleted: %d", c)
	}
}

// The MCP tools: add, list, claim, next.
func TestBacklogMCPTools(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "mcp-backlog"}, &proj)
	var ann, bob store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Ann", "account_id": acc.ID}, &ann)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Bob", "account_id": acc.ID}, &bob)
	say := func(a store.Agent, call string) {
		e.must("POST", "/agents/"+a.ID+"/messages", map[string]string{"text": "tool " + call}, nil)
	}
	say(ann, `backlog_add {"text":"mcp item","assignee":"bob","priority":2}`)
	eventually(t, "item captured", func() bool {
		var bl core.Backlog
		e.must("GET", "/projects/"+proj.ID+"/backlog", nil, &bl)
		return len(bl.Items) == 1 && bl.Items[0].AssigneeAgentID == bob.ID && bl.Items[0].CreatedBy == ann.ID
	})
	var bl core.Backlog
	e.must("GET", "/projects/"+proj.ID+"/backlog", nil, &bl)
	id := bl.Items[0].ID
	say(ann, `backlog_claim {"item":"`+id+`"}`) // addressed to Bob: refused
	eventually(t, "refused", func() bool { return strings.Contains(e.transcript(ann.ID), "addressed to another Purrvisor") })
	say(bob, `backlog_next {}`)
	eventually(t, "next suggests it", func() bool { return strings.Contains(e.transcript(bob.ID), id) })
	say(bob, `backlog_list {}`)
	say(bob, `backlog_claim {"item":"`+id+`"}`)
	eventually(t, "claimed", func() bool {
		var b store.BacklogItem
		e.must("GET", "/backlog/"+id, nil, &b)
		return b.Status == "claimed" && b.ClaimedBy == bob.ID
	})
	eventually(t, "dispatched to Bob", func() bool { return strings.Contains(e.transcript(bob.ID), "Work queue: your next item") })
}

// Review fixes: live backlog.updated on cancel/complete of the claimed work item, no transfer of claimed work, no new
// dependencies on a claimed item.
func TestBacklogWorkCouplingEvents(t *testing.T) {
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "bl-events"}, &proj)
	mk := func(name string) store.Agent {
		var a store.Agent
		e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": name, "account_id": acc.ID}, &a)
		return a
	}
	ann, bob := mk("Ann"), mk("Bob")
	add := func(body map[string]any) store.BacklogItem {
		var b store.BacklogItem
		e.must("POST", "/projects/"+proj.ID+"/backlog", body, &b)
		return b
	}
	claim := func(id string, a store.Agent) store.WorkItem {
		var r struct {
			WorkItem store.WorkItem `json:"work_item"`
		}
		e.must("POST", "/backlog/"+id+"/claim", map[string]any{"agent_id": a.ID}, &r)
		return r.WorkItem
	}
	evs, cancel := e.m.Bus.Subscribe()
	defer cancel()
	// waits for a backlog.updated of the project in which the item has the wanted status
	expect := func(item, status string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case ev := <-evs:
				if ev.Type != "backlog.updated" || ev.ProjectID != proj.ID {
					continue
				}
				var b core.Backlog
				json.Unmarshal(ev.Payload, &b)
				for _, it := range b.Items {
					if it.ID == item && it.Status == status {
						return
					}
				}
			case <-deadline:
				t.Fatalf("no backlog.updated with %s %s", item, status)
			}
		}
	}
	one := add(map[string]any{"text": "one"})
	w1 := claim(one.ID, ann)
	expect(one.ID, "claimed")
	e.must("PATCH", "/work/"+w1.ID, map[string]any{"state": "cancelled"}, nil)
	expect(one.ID, "open") // the trigger cleared the link first; the event must still go out

	eventually(t, "bob idle", func() bool { return e.status(bob.ID) == "idle" })
	w2 := claim(one.ID, bob)
	eventually(t, "bob dispatched", func() bool { return !mustWork(t, e, w2.ID).DispatchPending })
	two := add(map[string]any{"text": "two", "assignee_agent_id": bob.ID})
	w3 := claim(two.ID, bob) // named: allowed while Bob is busy; queues behind the active item
	if w3.State != "queued" {
		t.Fatalf("named claim %+v", w3)
	}
	time.Sleep(500 * time.Millisecond) // let Ann's cancelled first dispatch settle
	before := strings.Count(e.transcript(ann.ID), "(id "+w3.ID+",")
	if c := e.do("POST", "/work/"+w3.ID+"/transfer", map[string]any{"agent_id": ann.ID}, nil); c != 409 {
		t.Fatalf("transfer of claimed work: %d", c)
	}
	time.Sleep(300 * time.Millisecond)
	if x := mustWork(t, e, w3.ID); x.AgentID != bob.ID || x.State != "queued" || strings.Count(e.transcript(ann.ID), "(id "+w3.ID+",") != before {
		t.Fatalf("rejected transfer mutated or dispatched: %+v", x)
	}
	if b, _ := e.m.DB.GetBacklog(context.Background(), two.ID); b.ClaimedBy != bob.ID {
		t.Fatalf("claimer changed: %+v", b)
	}
	// no new dependency on a claimed item
	if c := e.do("POST", "/backlog/"+two.ID+"/deps", map[string]any{"depends_on": add(map[string]any{"text": "blocker"}).ID}, nil); c != 409 {
		t.Fatalf("dep on claimed: %d", c)
	}
	e.must("POST", "/work/"+w2.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	expect(one.ID, "done")
}

func mustWork(t *testing.T, e *env, id string) store.WorkItem {
	t.Helper()
	var w store.WorkItem
	e.must("GET", "/work/"+id, nil, &w)
	return w
}

// A backlog item of a secondary project carries that project in the work row and in the dispatched prompt, and
// queued work is not dispatched once the Purrvisor lost access to the project.
func TestBacklogCrossProject(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var home, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "home-proj"}, &home)
	e.must("POST", "/projects", map[string]any{"name": "secondary-proj"}, &other)
	var ann store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{home.ID, other.ID}, "name": "Ann", "account_id": acc.ID}, &ann)
	add := func(text string) store.BacklogItem {
		var b store.BacklogItem
		e.must("POST", "/projects/"+other.ID+"/backlog", map[string]any{"text": text, "assignee_agent_id": ann.ID}, &b)
		return b
	}
	claim := func(id string) store.WorkItem {
		var r struct {
			WorkItem store.WorkItem `json:"work_item"`
		}
		e.must("POST", "/backlog/"+id+"/claim", map[string]any{"agent_id": ann.ID}, &r)
		return r.WorkItem
	}
	first, second := add("run tests one"), add("run tests two")
	w1 := claim(first.ID)
	var ref map[string]string
	if err := json.Unmarshal(w1.SourceRef, &ref); err != nil || ref["kind"] != "backlog" || ref["project_id"] != other.ID || ref["project_name"] != "secondary-proj" {
		t.Fatalf("source_ref %s", w1.SourceRef)
	}
	want := "Project: secondary-proj (" + other.ID + ")"
	eventually(t, "prompt carries the project", func() bool { return strings.Contains(e.transcript(ann.ID), want) })
	var q struct {
		Items []store.WorkItem `json:"items"`
	}
	e.must("GET", "/agents/"+ann.ID+"/work", nil, &q)
	for _, it := range q.Items {
		if it.ID == w1.ID && !strings.Contains(string(it.SourceRef), other.ID) {
			t.Fatalf("row lacks the project: %s", it.SourceRef)
		}
	}

	// the second item waits behind the first; access to the project is removed meanwhile
	w2 := claim(second.ID)
	if w2.State != "queued" {
		t.Fatalf("second should wait: %s", w2.State)
	}
	if _, err := e.m.DB.ExecContext(ctx, `DELETE FROM agent_project WHERE agent_id=? AND project_id=?`, ann.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	e.must("POST", "/work/"+w1.ID+"/complete", map[string]any{"receipt": map[string]any{"outcome": "ok"}}, nil)
	eventually(t, "queued item cancelled", func() bool {
		w, err := e.m.DB.GetWorkItem(ctx, w2.ID)
		return err == nil && w.State == "cancelled"
	})
	w, _ := e.m.DB.GetWorkItem(ctx, w2.ID)
	if !strings.Contains(w.BlockedReason, "no longer has access") {
		t.Fatalf("reason %q", w.BlockedReason)
	}
	if strings.Contains(e.transcript(ann.ID), "(id "+w2.ID+",") {
		t.Fatal("the item was dispatched without access")
	}
	var b store.BacklogItem
	e.must("GET", "/backlog/"+second.ID, nil, &b)
	if b.Status != "open" || b.WorkItemID != "" {
		t.Fatalf("backlog item should reopen: %+v", b)
	}
	if paused, hold, _ := e.m.DB.WorkFlags(ctx, ann.ID); hold || paused {
		t.Fatal("a system cancel must not hold the queue")
	}
}

// ---------- on-demand vault secrets (docs/api.md "On-demand secrets") ----------

const secretHelperEnv = "MEOWSTRO_TEST_SECRET_HELPER"

// withSecretHelper makes this node put a `meowstro` wrapper on its cats' PATH that runs the test binary as the
// `meowstro secret` helper (TestMain dispatches on secretHelperEnv).
func (e *env) withSecretHelper() {
	e.t.Helper()
	exe, _ := os.Executable()
	p := filepath.Join(e.t.TempDir(), "secret-helper")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+secretHelperEnv+"=1 exec '"+exe+"' \"$@\"\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.m.Cfg.SecretHelper = p
}

// lockedBuf is a log sink safe for concurrent writes and reads.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// taskScript is a Fake-provider script line that starts one background task running cmd.
func taskScript(name, cmd string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "command": cmd})
	return "tool task_start " + string(b)
}

// endedTask waits for the cat's task called name to end and returns it with its (stored, redacted) output.
func (e *env) endedTask(agentID, name string) (store.Task, string) {
	e.t.Helper()
	var got store.Task
	eventually(e.t, "task "+name+" ends", func() bool {
		var tasks []store.Task
		e.must("GET", "/agents/"+agentID+"/tasks", nil, &tasks)
		for _, tk := range tasks {
			if tk.Name == name && tk.State != "running" && tk.State != "queued" {
				got = tk
				return true
			}
		}
		return false
	})
	var out struct{ Output string }
	e.must("GET", "/tasks/"+got.ID+"/output", nil, &out)
	return got, out.Output
}

type accessEntry struct {
	Name      string `json:"name"`
	AgentName string `json:"agent_name"`
	Reason    string `json:"reason"`
	Outcome   string `json:"outcome"`
	Asked     bool   `json:"asked"`
	Why       string `json:"why"`
}

func (e *env) secretAccess(id string) []accessEntry {
	e.t.Helper()
	var out []accessEntry
	e.must("GET", "/secrets/"+id+"/access", nil, &out)
	return out
}

func (e *env) waitIdle(agentID string) {
	e.t.Helper()
	eventually(e.t, "cat idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+agentID, nil, &a)
		return a.Status == "idle"
	})
}

// A cat fetches an on_demand secret with `meowstro secret run`: only the command gets it, the exit code passes
// through, the spawn env holds only auto secrets; another project's secret and a kittens=false secret are denied;
// a Purrvisor gets the kittens=false one. No value reaches a log, an event, the database or a response.
func TestVaultOnDemandRunAndScope(t *testing.T) {
	logs := &lockedBuf{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	e := newEnv(t)
	e.withSecretHelper()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "od"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "od-other"}, &other)
	const (
		vRun   = "run-value-abc123xyz"
		vAuto  = "auto-value-def456uvw"
		vOther = "other-value-ghi789rst"
		vKit   = "kitten-value-jkl012opq"
	)
	var all []string
	mk := func(project, name, val string, extra map[string]any) vaultItem {
		body := map[string]any{"name": name, "value": val}
		for k, v := range extra {
			body[k] = v
		}
		path := "/secrets"
		if project != "" {
			path += "?project=" + project
		}
		var it vaultItem
		code, raw := e.vaultCall("POST", path, body, &it)
		all = append(all, raw)
		if code != 200 {
			t.Fatalf("create %s: %d %s", name, code, raw)
		}
		return it
	}
	run := mk(proj.ID, "RUN_KEY", vRun, nil) // default mode: on_demand
	var runRow struct {
		Mode    string `json:"mode"`
		Kittens bool   `json:"kittens"`
	}
	e.vaultCall("GET", "/secrets?project="+proj.ID, nil, nil)
	_, raw := e.vaultCall("POST", "/secrets?project="+proj.ID, map[string]any{"name": "MODE_PROBE", "mode": "nope"}, nil)
	if !strings.Contains(raw, "mode") {
		t.Fatalf("bad mode accepted: %s", raw)
	}
	mk("", "AUTO_KEY", vAuto, map[string]any{"mode": "auto"})
	// the helper's own env vars can never be shadowed by a vault secret (reserved MEOWSTRO_ prefix)
	for _, n := range []string{"MEOWSTRO_NODE_URL", "MEOWSTRO_CAT_TOKEN"} {
		if code, raw := e.vaultCall("POST", "/secrets?project="+proj.ID, map[string]any{"name": n, "value": "shadow-value-123"}, nil); code != 400 || !strings.Contains(raw, "reserved") {
			t.Errorf("%s accepted as a secret name: %d %s", n, code, raw)
		}
	}
	oth := mk(other.ID, "OTHER_KEY", vOther, nil)
	kit := mk(proj.ID, "KIT_KEY", vKit, map[string]any{"kittens": false})
	var list []json.RawMessage
	e.must("GET", "/secrets?project="+proj.ID, nil, &list)
	for _, r := range list {
		if strings.Contains(string(r), `"RUN_KEY"`) {
			json.Unmarshal(r, &runRow)
		}
	}
	if runRow.Mode != "on_demand" || !runRow.Kittens {
		t.Fatalf("defaults: %+v", runRow)
	}

	script := strings.Join([]string{
		taskScript("probe", `echo spawn=${RUN_KEY:-unset} auto=$AUTO_KEY kit=${KIT_KEY:-unset} tok=${MEOWSTRO_CAT_TOKEN:+set}; `+
			`meowstro secret get OTHER_KEY; echo other-rc=$?; meowstro secret get KIT_KEY; echo kit-rc=$?; meowstro secret get NO_SUCH_KEY; echo none-rc=$?; meowstro serve; echo serve-rc=$?`),
		taskScript("run", `meowstro secret run RUN_KEY --reason "deploy it" -- sh -c 'echo up=$(printf %s "$RUN_KEY" | tr a-z A-Z); exit 3'; echo after=${RUN_KEY:-unset}`),
		taskScript("rc", `meowstro secret run RUN_KEY -- sh -c 'exit 7'`),
		taskScript("get", `v=$(meowstro secret get RUN_KEY --reason inline); echo len=${#v}`),
		"tool list_secrets {}",
	}, "\n")
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": script}, &ag)

	_, out := e.endedTask(ag.ID, "probe")
	all = append(all, out)
	for _, want := range []string{"spawn=unset", "auto=‹secret:AUTO_KEY›", "kit=unset", "tok=set", "other-rc=125", "kit-rc=125", "none-rc=125", "OTHER_KEY denied: unknown", "KIT_KEY denied: kittens", "serve-rc=2"} {
		if !strings.Contains(out, want) {
			t.Errorf("probe output lacks %q: %q", want, out)
		}
	}
	tk, out := e.endedTask(ag.ID, "run")
	all = append(all, out)
	if !strings.Contains(out, "up="+strings.ToUpper(vRun)) || !strings.Contains(out, "after=unset") {
		t.Errorf("run output: %q", out)
	}
	if tk.ExitCode == nil || *tk.ExitCode != 0 { // the last command of the task is the echo
		t.Errorf("run task exit: %+v", tk.ExitCode)
	}
	tk, _ = e.endedTask(ag.ID, "rc")
	if tk.ExitCode == nil || *tk.ExitCode != 7 {
		t.Errorf("exit code not passed through: %+v", tk.ExitCode)
	}
	_, out = e.endedTask(ag.ID, "get")
	if !strings.Contains(out, fmt.Sprintf("len=%d", len(vRun))) {
		t.Errorf("get output: %q", out)
	}
	e.waitIdle(ag.ID)
	tr := e.transcript(ag.ID)
	all = append(all, tr)
	if !strings.Contains(tr, `\"mode\":\"on_demand\"`) || !strings.Contains(tr, "meowstro secret run") || strings.Contains(tr, `\"name\":\"KIT_KEY\"`) {
		t.Errorf("list_secrets: %s", tr)
	}

	// access log: granted with the reason; the other project's secret shows the attempt; kittens denied
	acc1 := e.secretAccess(run.ID) // the three tasks run concurrently: any order
	reasons := map[string]bool{}
	for _, a := range acc1 {
		if a.Outcome != "granted" || a.AgentName != ag.Name || a.Asked {
			t.Errorf("RUN_KEY entry: %+v", a)
		}
		reasons[a.Reason] = true
	}
	if len(acc1) != 3 || !reasons["deploy it"] || !reasons["inline"] || !reasons[""] {
		t.Errorf("RUN_KEY access: %+v", acc1)
	}
	if a := e.secretAccess(oth.ID); len(a) != 1 || a[0].Outcome != "denied" || a[0].Why != "scope" {
		t.Errorf("OTHER_KEY access: %+v", a)
	}
	if a := e.secretAccess(kit.ID); len(a) != 1 || a[0].Outcome != "denied" || a[0].Why != "kittens" {
		t.Errorf("KIT_KEY access: %+v", a)
	}

	// a Purrvisor (primary project = proj) may have the kittens=false secret
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": taskScript("pv", `v=$(meowstro secret get KIT_KEY); echo pv-len=${#v}`)}, &pv)
	_, out = e.endedTask(pv.ID, "pv")
	if !strings.Contains(out, fmt.Sprintf("pv-len=%d", len(vKit))) {
		t.Errorf("purrvisor get: %q", out)
	}
	if a := e.secretAccess(kit.ID); len(a) != 2 || a[0].Outcome != "granted" {
		t.Errorf("KIT_KEY access after the Purrvisor: %+v", a)
	}

	// the endpoint fails closed: no token, a wrong one, the node's own token
	for _, authz := range []string{"", "Bearer nope", "Bearer " + e.tok} {
		code, body := e.raw("POST", "/cat/secrets", authz, []byte(`{"names":["RUN_KEY"]}`))
		all = append(all, body)
		if code != 401 {
			t.Errorf("POST /cat/secrets with %q: %d %s", authz, code, body)
		}
	}

	for _, v := range []string{vRun, vAuto, vOther, vKit} {
		if hits := e.dbHasText(v); len(hits) != 0 {
			t.Errorf("value %q in the database outside the sealed table: %v", v, hits)
		}
		if strings.Contains(logs.String(), v) {
			t.Errorf("value %q in the node log", v)
		}
		for _, r := range all {
			if strings.Contains(r, v) {
				t.Errorf("value %q in a response/transcript/output: %.300s", v, r)
			}
		}
	}
	if e.count(`SELECT COUNT(*) FROM event WHERE type='secrets.accessed'`) == 0 {
		t.Error("no secrets.accessed event")
	}
}

// mode ask: the helper waits for the user's Allow; without an answer it is denied after the timeout.
func TestVaultAskApprovedAndTimedOut(t *testing.T) {
	e := newEnv(t)
	e.withSecretHelper()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "ask"}, &proj)
	const vAsk = "ask-value-mno345pqr"
	var s vaultItem
	e.must("POST", "/secrets?project="+proj.ID, map[string]any{"name": "ASK_KEY", "value": vAsk, "mode": "ask"}, &s)

	seen := map[string]bool{}
	openApproval := func() store.FeedItem { // a NEW open approval for ASK_KEY (never one of an earlier fetch)
		var f store.FeedItem
		eventually(t, "approval Hairball", func() bool {
			var items []store.FeedItem
			e.must("GET", "/feed?state=open", nil, &items)
			for _, it := range items {
				if it.Kind == "approval" && strings.Contains(it.Title, "ASK_KEY") && !seen[it.ID] {
					f = it
					seen[it.ID] = true
					return true
				}
			}
			return false
		})
		return f
	}
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": taskScript("ask", `meowstro secret run ASK_KEY --reason "release build" -- sh -c 'echo up=$(printf %s "$ASK_KEY" | tr a-z A-Z)'`)}, &ag)
	f := openApproval()
	if !strings.Contains(f.Body, "release build") || strings.Contains(f.Body, vAsk) {
		t.Errorf("approval body: %q", f.Body)
	}
	var waiting store.Agent
	e.must("GET", "/agents/"+ag.ID, nil, &waiting)
	if waiting.Status == "waiting" {
		t.Errorf("a secret ask must not flip the cat to waiting (AnswerFeed would then idle a working cat)")
	}
	e.must("POST", "/feed/"+f.ID+"/answer", map[string]string{"answer": "Allow"}, nil)
	_, out := e.endedTask(ag.ID, "ask")
	if !strings.Contains(out, "up="+strings.ToUpper(vAsk)) || !strings.Contains(out, "waiting for approval of ASK_KEY (up to 5 min)") {
		t.Fatalf("approved run: %q", out)
	}
	if a := e.secretAccess(s.ID); len(a) != 1 || a[0].Outcome != "granted" || !a[0].Asked {
		t.Fatalf("access after approval: %+v", a)
	}

	// nobody answers: denied after the timeout and the Hairball is closed
	e.m.SetVaultAskTimeout(700 * time.Millisecond)
	e.waitIdle(ag.ID)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": taskScript("ask2", `meowstro secret get ASK_KEY; echo rc=$?`)}, nil)
	f2 := openApproval()
	_, out = e.endedTask(ag.ID, "ask2")
	if !strings.Contains(out, "rc=125") || !strings.Contains(out, "timeout") || !strings.Contains(out, "6+ min") {
		t.Fatalf("timed-out ask: %q", out)
	}
	fi, _ := e.m.DB.GetFeedItem(context.Background(), f2.ID)
	if fi.State == "open" {
		t.Errorf("the Hairball of a timed-out ask is still open: %+v", fi)
	}
	if a := e.secretAccess(s.ID); len(a) != 2 || a[0].Outcome != "denied" || !a[0].Asked || a[0].Why != "timeout" {
		t.Fatalf("access after the timeout: %+v", a)
	}
	// a Deny answer is a denial too
	e.m.SetVaultAskTimeout(time.Minute)
	e.waitIdle(ag.ID)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": taskScript("ask3", `meowstro secret get ASK_KEY; echo rc=$?`)}, nil)
	f3 := openApproval()
	e.must("POST", "/feed/"+f3.ID+"/answer", map[string]string{"answer": "Deny"}, nil)
	_, out = e.endedTask(ag.ID, "ask3")
	if !strings.Contains(out, "rc=125") || !strings.Contains(out, "refused") {
		t.Fatalf("denied ask: %q", out)
	}
	// the helper goes away while the user has not answered (killed, a shell tool timeout): the Hairball is closed
	// and the fetch is logged as abandoned
	e.waitIdle(ag.ID)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": taskScript("ask4", `meowstro secret get ASK_KEY; echo rc=$?`)}, nil)
	f4 := openApproval()
	var tasks []store.Task
	e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
	for _, tk := range tasks {
		if tk.Name == "ask4" {
			e.must("POST", "/tasks/"+tk.ID+"/stop", nil, nil)
		}
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		a := e.secretAccess(s.ID)
		fi, _ := e.m.DB.GetFeedItem(context.Background(), f4.ID)
		if len(a) == 4 && a[0].Why == "abandoned" && a[0].Asked && fi.State != "open" {
			break
		}
		if time.Now().After(deadline) {
			var tk []store.Task
			e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tk)
			t.Fatalf("abandoned ask not logged/closed: access=%+v feed=%s tasks=%+v", a, fi.State, tk)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if hits := e.dbHasText(vAsk); len(hits) != 0 {
		t.Errorf("value in the database: %v", hits)
	}
}

// Revocation is immediate: one running process fetches, the secret is deleted (or hidden), the same process is
// refused on its next fetch. The node is the source of truth, not the env the process started with.
func TestVaultRevokedMidSession(t *testing.T) {
	e := newEnv(t)
	e.withSecretHelper()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "rev"}, &proj)
	var del, hide vaultItem
	e.must("POST", "/secrets?project="+proj.ID, map[string]any{"name": "REV_KEY", "value": "revoke-value-stu678vwx"}, &del)
	e.must("POST", "/secrets", map[string]any{"name": "HIDE_KEY", "value": "hidden-value-yza901bcd"}, &hide)
	gate := filepath.Join(t.TempDir(), "go")
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": taskScript("rev", `meowstro secret get REV_KEY >/dev/null && meowstro secret get HIDE_KEY >/dev/null && echo first-ok; `+
			`while [ ! -f '`+gate+`' ]; do sleep 0.1; done; meowstro secret get REV_KEY; echo rev-rc=$?; meowstro secret get HIDE_KEY; echo hide-rc=$?`)}, &ag)
	eventually(t, "first fetches", func() bool { return len(e.secretAccess(del.ID)) == 1 && len(e.secretAccess(hide.ID)) == 1 })
	e.must("DELETE", "/secrets/"+del.ID, nil, nil)
	e.must("PUT", "/secrets/"+hide.ID, map[string]any{"expose": false}, nil)
	os.WriteFile(gate, nil, 0o644)
	_, out := e.endedTask(ag.ID, "rev")
	for _, want := range []string{"first-ok", "rev-rc=125", "REV_KEY denied: unknown", "hide-rc=125", "HIDE_KEY denied: not_exposed"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %q", want, out)
		}
	}
	if a := e.secretAccess(hide.ID); len(a) != 2 || a[0].Outcome != "denied" || a[0].Why != "not_exposed" {
		t.Errorf("HIDE_KEY access: %+v", a)
	}
}

// A parked (waiting) item can be finished by its Purrvisor without disturbing the active item, and work_next
// resumes a parked item once the active slot is free (named with item, or the oldest one when nothing is queued).
func TestWorkParkedItemFinishAndResume(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "parked-home"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "name": "Boss", "account_id": acc.ID}, &pv)
	var qd store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Drained", "agent_id": pv.ID, "source": "queue_drained", "config": map[string]any{"agent": pv.ID, "once": false}}, &qd)
	drained := func() int { b, _ := e.m.DB.GetBoop(ctx, qd.ID); return b.FireCount }
	add := func(text string) store.WorkItem {
		var w store.WorkItem
		e.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": text}, &w)
		return w
	}
	get := func(id string) store.WorkItem {
		var w store.WorkItem
		e.must("GET", "/work/"+id, nil, &w)
		return w
	}
	state := func(id string) string { return get(id).State }
	tool := func(line string) { // one MCP call by Boss, in its own turn
		n := strings.Count(e.transcript(pv.ID), "tool_result")
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool " + line}, nil)
		eventually(t, "tool ran: "+line, func() bool { return strings.Count(e.transcript(pv.ID), "tool_result") > n })
		eventually(t, "boss idle", func() bool { return e.status(pv.ID) == "idle" })
	}
	quiet := func() { time.Sleep(400 * time.Millisecond) }

	// A runs, B queues; Boss parks A: B starts
	a := add("item A")
	b := add("item B")
	eventually(t, "A active", func() bool { return state(a.ID) == "active" })
	tool(`work_block {"item":"` + a.ID + `","reason":"waiting on CI"}`)
	eventually(t, "B active", func() bool { return state(a.ID) == "waiting" && state(b.ID) == "active" })

	// the parked A is finished by Boss while B is active: A done with its receipt, B untouched
	tool(`work_complete {"item":"` + a.ID + `","receipt":{"outcome":"CI went green"}}`)
	if w := get(a.ID); w.State != "done" || !strings.Contains(string(w.Receipt), "CI went green") {
		t.Fatalf("parked item not completed: %+v", w)
	}
	quiet()
	if state(b.ID) != "active" || drained() != 0 {
		t.Fatalf("completing a parked item disturbed the queue: B %s drained %d", state(b.ID), drained())
	}

	// C is parked straight from the queue; it cannot be resumed while B holds the slot
	c := add("item C")
	tool(`work_block {"item":"` + c.ID + `","reason":"needs a decision"}`)
	if state(c.ID) != "waiting" {
		t.Fatalf("C %s", state(c.ID))
	}
	tool(`work_next {"item":"` + c.ID + `"}`)
	if !strings.Contains(e.transcript(pv.ID), "is active: complete or block it before resuming another") || state(c.ID) != "waiting" {
		t.Fatalf("resumed while another item is active: C %s", state(c.ID))
	}

	// B completes: nothing queued, and a parked item is never resumed automatically (nor is the queue drained)
	e.must("POST", "/work/"+b.ID+"/complete", map[string]any{}, nil)
	quiet()
	if state(c.ID) != "waiting" || drained() != 0 {
		t.Fatalf("after B: C %s drained %d", state(c.ID), drained())
	}
	// work_next with nothing queued resumes the oldest parked item and dispatches it
	tool(`work_next {}`)
	if w := get(c.ID); w.State != "active" || w.BlockedReason != "" {
		t.Fatalf("work_next did not resume C: %+v", w)
	}
	eventually(t, "C dispatched", func() bool { return strings.Contains(e.transcript(pv.ID), "Work queue: your next item (id "+c.ID) })

	// a named item wins over the queue order: park C and D (D queued behind C), resume D by name
	d := add("item D")
	tool(`work_block {"item":"` + c.ID + `","reason":"still needs a decision"}`)
	eventually(t, "D active", func() bool { return state(d.ID) == "active" })
	tool(`work_block {"item":"` + d.ID + `","reason":"waiting on review"}`)
	tool(`work_next {"item":"` + d.ID + `"}`)
	if state(d.ID) != "active" || state(c.ID) != "waiting" {
		t.Fatalf("named resume: C %s D %s", state(c.ID), state(d.ID))
	}
	// completing the last items drains the queue once; a done item cannot be resumed
	tool(`work_complete {"item":"` + d.ID + `"}`)
	tool(`work_complete {"item":"` + c.ID + `"}`)
	eventually(t, "drained once", func() bool { return drained() == 1 })
	tool(`work_next {"item":"` + a.ID + `"}`)
	if !strings.Contains(e.transcript(pv.ID), "only a waiting or queued item of this queue") || state(a.ID) != "done" {
		t.Fatalf("resumed a done item: A %s", state(a.ID))
	}
	if code := e.do("POST", "/agents/"+pv.ID+"/work/next", nil, nil); code != 200 {
		t.Fatalf("next on an empty queue: %d", code)
	}
}

// cat_idle fires only once the turn has ended and no task of the cat runs: not when a task exits while its exit
// notification is about to start the next turn, and not between two queued turns.
func TestCatIdleWaitsForTaskWakeTurn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "idle-watch"}, &proj)
	var pv, kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Keyring", "parent_id": pv.ID, "task": "say hi"}, &kit)
	eventually(t, "kitten idle", func() bool { return e.status(kit.ID) == "idle" })
	fires := func() int { // system lines only: the fake echoes every poke as an assistant line
		n := 0
		for _, l := range strings.Split(e.transcript(pv.ID), "\n") {
			if strings.HasPrefix(l, "system:") && strings.Contains(l, "Keyring finished its turn, no tasks running.") {
				n++
			}
		}
		return n
	}
	var b store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Keyring idle", "agent_id": pv.ID, "source": "cat_idle", "config": map[string]any{"agent": kit.ID, "once": false}, "prompt": "check on it"}, &b)
	eventually(t, "fires at creation", func() bool { return fires() == 1 })

	// the kitten starts a task and ends its turn: not idle while the task runs
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": `tool task_start {"command":"sleep 1","name":"nap"}`}, nil)
	eventually(t, "task started", func() bool { a, _ := e.m.DB.GetAgent(ctx, kit.ID); return a.TasksRunning == 1 })
	// the task exits; its exit notification starts a turn. The boop must wait for that turn, then fire once.
	woke := func() bool {
		return strings.Contains(e.transcript(kit.ID), `You said: [meowstro notification] Background task \"nap\"`)
	}
	eventually(t, "fired after the wake turn", func() bool { return fires() == 2 })
	if !woke() {
		t.Fatalf("cat_idle fired before the task's exit notification was handled:\n%s", e.transcript(kit.ID))
	}
	time.Sleep(500 * time.Millisecond)
	if n := fires(); n != 2 {
		t.Fatalf("cat_idle fired %d times; want one fire per real idle", n)
	}

	// two prompts queued back to back: one fire after both, none in between
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "sleep 300\nsay first"}, nil)
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "say second"}, nil)
	eventually(t, "fired after both turns", func() bool { return fires() == 3 })
	if !strings.Contains(e.transcript(kit.ID), "second") {
		t.Fatal("fired before the queued prompt ran")
	}
	time.Sleep(500 * time.Millisecond)
	if n := fires(); n != 3 {
		t.Fatalf("fires %d", n)
	}
}

// A supervisor's answer to a kitten's question reaches the kitten exactly once: attached to the result of its next
// Meowstro tool call while its turn runs (other kinds, like a note, still wait for the turn to end), or as a new
// turn when the kitten's turn already ended. The transcript row says which (delivery).
func TestAnswerReachesKittenMidTurnOrAsTurn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "answers"}, &proj)
	var pv, kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Miso", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Keyring", "parent_id": pv.ID, "task": "say hi"}, &kit)
	eventually(t, "kitten idle", func() bool { return e.status(kit.ID) == "idle" })

	question := func(n int) string { // id of the kitten's n-th question to Miso (1-based)
		var ids []string
		rows, err := e.m.DB.QueryContext(ctx, `SELECT id FROM cat_message WHERE from_agent_id=? AND kind='question' ORDER BY id`, kit.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			rows.Scan(&id)
			ids = append(ids, id)
		}
		if len(ids) < n {
			return ""
		}
		return ids[n-1]
	}
	delivery := func(text string) store.Message { // the kitten's transcript row that carries text
		var ms []store.Message
		e.must("GET", "/agents/"+kit.ID+"/messages", nil, &ms)
		for _, m := range ms {
			if m.Role != "assistant" && m.Role != "tool_result" && strings.Contains(string(m.Content), text) && m.From != nil {
				return m
			}
		}
		return store.Message{}
	}
	assistantLines := func(s string) int {
		n := 0
		for _, l := range strings.Split(e.transcript(kit.ID), "\n") {
			if strings.HasPrefix(l, "assistant:") && strings.Contains(l, s) {
				n++
			}
		}
		return n
	}
	miso := func(line string) {
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool " + line}, nil)
	}

	// 1. mid-turn: the kitten asks and keeps working; Miso answers (and sends a note) while the turn runs
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "tool ask_user {\"question\":\"Which default?\"}\nsleep 2500\ntool whoami {}\nsay carrying on"}, nil)
	eventually(t, "question sent", func() bool { return question(1) != "" })
	miso(`message_agent {"agent":"Keyring","kind":"answer","reply_to":"` + question(1) + `","text":"Use on_demand for every secret."}`)
	miso(`message_agent {"agent":"Keyring","kind":"note","text":"FYI the gate is slow today."}`)
	eventually(t, "both rows written, queued", func() bool {
		return delivery("Use on_demand").Delivery == "queued" && delivery("gate is slow").Delivery == "queued"
	})
	// the answer rides on the whoami result, fenced after it; the note does not
	eventually(t, "answer delivered mid-turn", func() bool { return delivery("Use on_demand").Delivery == "mid_turn" })
	tr := e.transcript(kit.ID)
	if !strings.Contains(tr, "Answer from your supervisor Miso to your question (delivered mid-turn") {
		t.Fatalf("no fenced mid-turn block:\n%s", tr)
	}
	var whoami string
	for _, l := range strings.Split(tr, "\n") {
		if strings.HasPrefix(l, "tool_result:") && strings.Contains(l, "Use on_demand") {
			whoami = l
		}
	}
	if whoami == "" || strings.Contains(whoami, "gate is slow") || strings.Index(whoami, "=====") < strings.Index(whoami, kit.ID) {
		t.Fatalf("answer not after the tool's own result, or the note rode along: %s", whoami)
	}
	if delivery("Use on_demand").DeliveredAt == 0 {
		t.Fatal("delivered_at not set")
	}
	// the note waits for the turn to end and then starts a turn of its own
	eventually(t, "note as a turn", func() bool { return delivery("gate is slow").Delivery == "turn" && assistantLines("gate is slow") == 1 })
	eventually(t, "kitten idle", func() bool { return e.status(kit.ID) == "idle" })
	time.Sleep(500 * time.Millisecond)
	if n := assistantLines("Use on_demand"); n != 0 { // the fake echoes a turn's prompt: the answer never ran as one
		t.Fatalf("mid-turn answer was delivered again as a turn (%d)", n)
	}

	// 2. turn end: the kitten asks and ends its turn; the answer starts a turn that carries it, once
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "tool ask_user {\"question\":\"Ship it?\"}\nsay waiting for Miso"}, nil)
	eventually(t, "second question", func() bool { return question(2) != "" })
	eventually(t, "kitten idle after asking", func() bool {
		return e.status(kit.ID) == "idle" && strings.Contains(e.transcript(kit.ID), "waiting for Miso")
	})
	miso(`message_agent {"agent":"Keyring","kind":"answer","reply_to":"` + question(2) + `","text":"Yes, ship it."}`)
	eventually(t, "answer starts a turn", func() bool { return assistantLines("You said: Message from Miso: Yes, ship it.") == 1 })
	if d := delivery("Yes, ship it."); d.Delivery != "turn" || d.DeliveredAt == 0 {
		t.Fatalf("delivery %+v", d)
	}
	eventually(t, "kitten idle", func() bool { return e.status(kit.ID) == "idle" })
	time.Sleep(500 * time.Millisecond)
	if n := assistantLines("Yes, ship it."); n != 1 || strings.Count(e.transcript(kit.ID), "delivered mid-turn") != 1 {
		t.Fatalf("answer delivered %d times", n)
	}
}
