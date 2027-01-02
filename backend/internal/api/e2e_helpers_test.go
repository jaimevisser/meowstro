package api_test

import (
	"bytes"
	"context"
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
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/core/deploy"
	"github.com/jaimevisser/meowstro/backend/internal/core/keepawake"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel/fakeollama"
	"github.com/jaimevisser/meowstro/backend/internal/mesh/meshtest"
	"github.com/jaimevisser/meowstro/backend/internal/secretcli"
	"github.com/jaimevisser/meowstro/backend/internal/store"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
	"github.com/jaimevisser/meowstro/backend/internal/testenv"
)

// testNet is the mesh test network every node of these tests dials its peers through (core.Config.MeshDialer). Each
// node is named by its listen address, so parallel tests share it safely; a test blocks only its own pairs (e.block).
var testNet = meshtest.New()

// block makes e and o unable to reach each other over the mesh (both ways) until unblock or the end of the test.
// Their own HTTP servers stay up: the UI of each still works.
func (e *env) block(o *env) {
	e.t.Helper()
	a, b := strings.TrimPrefix(e.url, "http://"), strings.TrimPrefix(o.url, "http://")
	testNet.Block(a, b)
	e.t.Cleanup(func() { testNet.Unblock(a, b) })
}

func (e *env) unblock(o *env) {
	testNet.Unblock(strings.TrimPrefix(e.url, "http://"), strings.TrimPrefix(o.url, "http://"))
}

type env struct {
	t   *testing.T
	url string
	tok string
	m   *core.Manager
	srv *httptest.Server
	ln  net.Listener
	h   http.Handler
	clk *clock.Fake // set by newEnvClock
}

// schedulerTick is the period of the node's scheduler (due boops, start boops, peer polls).
const schedulerTick = 2 * time.Second

// tick runs one scheduler pass on a fake-clock node: it waits for the scheduler's ticker and advances the clock
// by one period. What the pass does (fire due boops) happens right after; wait for it with waitOn.
func (e *env) tick() {
	e.t.Helper()
	if err := e.clk.WaitTimer(schedulerTick, waitLimit); err != nil {
		e.t.Fatal(err)
	}
	e.clk.Advance(schedulerTick)
}

// tag is the node suffix of the log files this node writes (last 6 characters of the node id, lowercased).
func (e *env) tag() string { id := strings.ToLower(e.m.NodeID); return id[len(id)-6:] }

func newEnv(t *testing.T) *env { return newEnvAuth(t, auth.Config{}) }

// newEnvAuth starts a node; the local token is always set, other credentials come from cfg.
func newEnvAuth(t *testing.T, cfg auth.Config) *env { return newEnvSeed(t, cfg, nil) }

// newEnvSeed is newEnvAuth with a hook that fills the database before the node starts.
func newEnvSeed(t *testing.T, cfg auth.Config, seed func(*store.DB)) *env {
	t.Helper()
	return newEnvOpts(t, envOpts{auth: cfg, seed: seed})
}

// newEnvClock starts a node whose timers run on clk (see e.tick).
func newEnvClock(t *testing.T, clk *clock.Fake) *env {
	t.Helper()
	return newEnvOpts(t, envOpts{clock: clk})
}

type envOpts struct {
	auth  auth.Config
	seed  func(*store.DB) // fills the database before the node starts
	clock *clock.Fake     // nil = the wall clock
	// gitHook runs at the start of every git-info refresh (core.Config.GitInfoHook): makes a cat's git slow.
	gitHook func(ctx context.Context, agentID string)
	// keepAwake is core.Config.KeepAwake: the starter of the idle-sleep assertion (nil = none, as in every other test).
	keepAwake keepawake.Starter
	// installRunner is core.Config.InstallRunner: stands in for running brew.
	installRunner core.InstallRunner
	// catLoopLimit is core.Config.CatLoopLimit (0 = the default of 12): a small one keeps loop-guard chains short.
	catLoopLimit int
	// deployHooks is core.Config.DeployHooks: the fake installer, backup, gh check and pid probe of the restart coordinator.
	deployHooks deploy.Hooks
	// dataDir reuses a data dir (a "restarted" node on the same DB, with seed writing it); "" = a fresh temp dir.
	dataDir string
	// version is core.Config.Version ("" = "test").
	version string
	// meshLegacyV1 is core.Config.MeshLegacyV1: the node acts like one from before mesh slice R1 (signature v1 only).
	meshLegacyV1 bool
	// loopbackOnly: the node advertises no URL in POST /mesh/register, like a node on the default --listen 127.0.0.1.
	loopbackOnly bool
	// lookCLI is core.Config.LookCLI, the provider CLI lookup of the account readiness check. nil = every CLI is
	// found, so a test's token accounts are ready whatever is installed on the machine running it.
	lookCLI func(name string) string
}

func newEnvOpts(t *testing.T, o envOpts) *env {
	t.Helper()
	cfg, seed := o.auth, o.seed
	dir := o.dataDir
	if dir == "" {
		dir = t.TempDir()
	}
	db, err := storetest.Open(filepath.Join(dir, "m.db"))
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
	addr := ln.Addr().String()
	testNet.Host(addr, addr)
	ccfg := core.Config{DataDir: dir, NodeName: "test", MCPBase: url, ListenAddr: addr, AdvertiseURL: url, Version: "test", LocalModelHost: freeLocalHost(),
		MeshDialer:        testNet.Dialer(addr),
		MeshWrapTransport: func(next http.RoundTripper) http.RoundTripper { return meshTap{next} }}
	if o.clock != nil {
		ccfg.Clock = o.clock
	}
	ccfg.GitInfoHook = o.gitHook
	ccfg.KeepAwake = o.keepAwake
	ccfg.InstallRunner = o.installRunner
	ccfg.CatLoopLimit = o.catLoopLimit
	ccfg.DeployHooks = o.deployHooks
	ccfg.MeshLegacyV1 = o.meshLegacyV1
	if o.loopbackOnly {
		ccfg.AdvertiseURL = ""
	}
	ccfg.LookCLI = o.lookCLI
	ccfg.DockerProbe = func() bool { return false } // skips `docker info` on every start; core tests cover the real probe
	if ccfg.LookCLI == nil {
		ccfg.LookCLI = func(name string) string { return "/usr/local/bin/" + name }
	}
	if o.version != "" {
		ccfg.Version = o.version
	}
	m, err := core.New(ccfg, db, events.New(db))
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
	e := &env{t: t, url: url, tok: tok, m: m, srv: srv, ln: ln, h: h, clk: o.clock}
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

// mcpTool calls an MCP tool as agentID and returns the text of its result (or of its error).
func (e *env) mcpTool(agentID, tool string, args map[string]any) (string, bool) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	resp, err := http.Post(e.url+"/mcp/"+e.m.AgentToken(agentID), "application/json", bytes.NewReader(body))
	if err != nil {
		e.t.Error(err)
		return "", false
	}
	defer resp.Body.Close()
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out.Result.Content) != 1 {
		e.t.Errorf("%s over MCP: %v %+v", tool, err, out)
		return "", false
	}
	return out.Result.Content[0].Text, !out.Result.IsError
}

func (e *env) must(method, path string, body any, out any) {
	e.t.Helper()
	if c := e.do(method, path, body, out); c >= 300 {
		e.t.Fatalf("%s %s -> %d", method, path, c)
	}
}

// eventually polls f every 50ms until it holds (waitLimit at most: the suite runs its tests in parallel, under -race).
func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

// slowTest skips one of the slowest e2e tests (about 13s or more with the suite running in parallel) under -short:
// `scripts/gate.sh quick` leaves them out, the full gate runs them.
func slowTest(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("slow e2e test: skipped by -short (scripts/gate.sh quick); the full gate runs it")
	}
}

// ---------- event-driven waits ----------
//
// waitOn and the helpers built on it wait for a real condition instead of sleeping: they re-check it each time the
// node publishes an event (an event is stored before it is broadcast, so the state it announces is readable), and
// every waitRecheck for state that changes without one (a turn loop picking up its queue). Prefer them to
// eventually() when the condition is a moment in a turn, a task or a delivery; eventually() stays fine for cheap
// exact conditions.

const (
	waitLimit   = 30 * time.Second
	waitRecheck = 100 * time.Millisecond
)

// waitOn waits until cond holds, or fails the test after waitLimit with what.
func (e *env) waitOn(what string, cond func() bool) {
	e.t.Helper()
	ch, cancel := e.m.Bus.Subscribe()
	defer cancel()
	tick := time.NewTicker(waitRecheck)
	defer tick.Stop()
	deadline := time.NewTimer(waitLimit)
	defer deadline.Stop()
	for !cond() {
		select {
		case <-ch:
			for drained := false; !drained; { // one re-check for a burst of events
				select {
				case <-ch:
				default:
					drained = true
				}
			}
		case <-tick.C:
		case <-deadline.C:
			e.t.Fatalf("timed out after %s waiting for: %s", waitLimit, what)
		}
	}
}

// settled reports whether a cat is idle and its turn loop has nothing running or queued (a dispatched turn can
// wait to start while the status still reads idle).
func (e *env) settled(agentID string) bool {
	a, err := e.m.DB.GetAgent(context.Background(), agentID)
	return err == nil && a.Status == "idle" && !e.m.LoopBusyForTest(agentID)
}

// waitSettled waits until the cat is idle with an empty turn loop.
func (e *env) waitSettled(agentID string) {
	e.t.Helper()
	e.waitOn("cat "+agentID+" idle with an empty turn loop", func() bool { return e.settled(agentID) })
}

// waitTranscript waits until one transcript row of the cat contains all parts.
func (e *env) waitTranscript(agentID string, parts ...string) {
	e.t.Helper()
	e.waitOn(fmt.Sprintf("a transcript row of %s with %q", agentID, parts), func() bool { return e.transcriptHas(agentID, parts...) })
}

// waitDelivered waits until text is in the cat's transcript and the turn it started (if any) is over.
func (e *env) waitDelivered(agentID, text string) {
	e.t.Helper()
	e.waitOn(fmt.Sprintf("%q delivered to %s and its turn over", text, agentID), func() bool {
		return e.transcriptHas(agentID, text) && e.settled(agentID)
	})
}

// waitTaskEnded waits for the task to leave running/queued and returns it.
func (e *env) waitTaskEnded(taskID string) store.Task {
	e.t.Helper()
	var tk store.Task
	e.waitOn("task "+taskID+" ends", func() bool {
		var err error
		tk, err = e.m.DB.GetTask(context.Background(), taskID)
		return err == nil && tk.State != "running" && tk.State != "queued"
	})
	return tk
}

// waitTaskResult waits for the task to end and its exit notification to reach the cat's transcript, with the turn
// that notification started over.
func (e *env) waitTaskResult(taskID string) store.Task {
	e.t.Helper()
	tk := e.waitTaskEnded(taskID)
	e.waitOn("exit of task "+taskID+" delivered", func() bool {
		return e.transcriptHas(tk.AgentID, "Background task", taskID, "finished with exit code") && e.settled(tk.AgentID)
	})
	return tk
}

// waitVerification waits until the cat's current assignment verification satisfies ok (GET /agents/{id}/verification)
// and returns it, e.g. a state of "verified" with every check passed.
func (e *env) waitVerification(agentID, what string, ok func(core.Verification) bool) core.Verification {
	e.t.Helper()
	var v core.Verification
	e.waitOn("verification of "+agentID+": "+what, func() bool {
		v = core.Verification{}
		e.must("GET", "/agents/"+agentID+"/verification", nil, &v)
		return ok(v)
	})
	return v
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

// chainTool is the tool call that starts a ping-pong between steps[0]'s two cats: len(steps) messages in all. The
// fake provider answers "Message from X: hop n/m" with "hop n+1/m" (see provider/fake.go), so a message stays
// small however long the chain is.
func chainTool(steps [][2]string) string {
	b, _ := json.Marshal(map[string]string{"to": steps[0][1], "text": fmt.Sprintf("hop 1/%d", len(steps))})
	return "tool send_message " + string(b)
}

type catsEnv struct {
	*env
	proj, proj2 store.Project
	pv          store.Agent
	kids        map[string]store.Agent
}

// newCats starts a Purrvisor (Whiskers, project p1) that spawns the given kittens with send_message/find_cats.
func newCats(t *testing.T, names ...string) *catsEnv { return newCatsLoop(t, 0, names...) }

// newCatsLoop is newCats on a node whose loop guard pauses a pair after loopLimit messages (0 = the default).
func newCatsLoop(t *testing.T, loopLimit int, names ...string) *catsEnv {
	return newCatsOpts(t, envOpts{catLoopLimit: loopLimit}, names...)
}

// newCatsClock is newCats on a node on the fake clock clk (the cat-message rate window runs on it).
func newCatsClock(t *testing.T, clk *clock.Fake, names ...string) *catsEnv {
	return newCatsOpts(t, envOpts{clock: clk}, names...)
}

func newCatsOpts(t *testing.T, o envOpts, names ...string) *catsEnv {
	e := newEnvOpts(t, o)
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
	// the git hosts of the issue-sync tests (e2e_issuesync_test.go): one shared fake, routed by token
	hosts := httptest.NewServer(trackerHost())
	core.GitAPIBase = func(kind, host string) string { return hosts.URL }
	code := m.Run()
	hosts.Close()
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
