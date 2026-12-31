package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/api"
	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/contract"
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

type catPage struct {
	Items   []store.CatMessage `json:"items"`
	HasMore bool               `json:"has_more"`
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
	// the contract (docs/contract/api.json): every body a handler binds or writes, and every event payload, must
	// have the Go type the contract declares for it
	api.CheckIO()
	var evMu sync.Mutex
	evProblems := map[string]bool{}
	events.OnPublish = func(typ string, payload any) {
		if err := contract.CheckPayload(typ, payload); err != nil {
			evMu.Lock()
			evProblems[err.Error()] = true
			evMu.Unlock()
		}
	}
	code := m.Run()
	problems := api.IOProblems()
	evMu.Lock()
	for p := range evProblems {
		problems = append(problems, p)
	}
	evMu.Unlock()
	if len(problems) > 0 {
		fmt.Fprintln(os.Stderr, "contract: bodies or event payloads that docs/contract/api.json does not declare (internal/api/routes_contract.go, internal/contract/events.go):")
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, "  "+p)
		}
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func freeLocalHost() string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func (e *env) status(agentID string) string {
	var a struct{ Status string }
	e.must("GET", "/agents/"+agentID, nil, &a)
	return a.Status
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ---------- on-demand vault secrets (docs/api.md "On-demand secrets") ----------

const secretHelperEnv = "MEOWSTRO_TEST_SECRET_HELPER"
