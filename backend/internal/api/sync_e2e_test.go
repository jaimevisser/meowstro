package api_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// startNodes starts n in-process nodes (own data dir, DB and HTTP server each) and pairs every pair both ways.
func startNodes(t *testing.T, n int) []*env {
	t.Helper()
	es := make([]*env, n)
	for i := range es {
		es[i] = newEnv(t)
	}
	pairNodes(es...)
	return es
}

func pairNodes(es ...*env) {
	for _, a := range es {
		for _, b := range es {
			if a != b {
				a.t.Helper()
				a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
			}
		}
	}
}

// stop takes the node's HTTP server down (it keeps running, like a peer that is unreachable); start brings it back on
// the same address.
func (e *env) stop() { e.t.Helper(); e.srv.Close() }

func (e *env) start() {
	e.t.Helper()
	var ln net.Listener
	var err error
	addr := strings.TrimPrefix(e.url, "http://")
	for i := 0; i < 100; i++ {
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		e.t.Fatal(err)
	}
	e.srv = httptest.NewUnstartedServer(e.h)
	e.srv.Listener.Close()
	e.srv.Listener = ln
	e.srv.Start()
}

type syncStatus struct {
	NodeID         string `json:"node_id"`
	SecretsMissing int    `json:"secrets_missing"`
	Peers          []struct {
		NodeID      string `json:"node_id"`
		Name        string `json:"name"`
		Status      string `json:"status"`
		Registered  bool   `json:"registered"`
		Fingerprint string `json:"fingerprint"`
		Memory      struct {
			Tip     string `json:"tip"`
			OKAt    int64  `json:"ok_at"`
			Error   string `json:"error"`
			Syncing bool   `json:"syncing"`
		} `json:"memory"`
		Ops struct {
			OKAt        int64  `json:"ok_at"`
			Behind      int64  `json:"behind"`
			NeedsResync bool   `json:"needs_resync"`
			Error       string `json:"error"`
		} `json:"ops"`
	} `json:"peers"`
	Parked []any `json:"parked"`
}

type logList struct {
	Entries []struct{ Cat, Text string } `json:"entries"`
}

func (e *env) logTexts() string {
	var l logList
	e.must("GET", "/knowledge/logs?limit=200", nil, &l)
	var sb strings.Builder
	for _, x := range l.Entries {
		sb.WriteString("[" + x.Cat + "] " + x.Text + "\n")
	}
	return sb.String()
}

func (e *env) userLog(text string) {
	e.t.Helper()
	if _, _, err := e.m.AddUserLog(context.Background(), text, "general", ""); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) searchHas(q string) bool {
	var hits []struct{ Kind string }
	e.must("GET", "/search?q="+q, nil, &hits)
	for _, h := range hits {
		if h.Kind == "log" || h.Kind == "knowledge" {
			return true
		}
	}
	return len(hits) > 0
}

// converged: both repos have the same HEAD tree (merge commits may differ, trees must not).
func tree(t *testing.T, e *env) string {
	t.Helper()
	out, err := exec.Command("git", "-C", filepath.Join(e.m.Cfg.DataDir, "memory"), "rev-parse", "HEAD^{tree}").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestSyncStatusSkeleton(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var st syncStatus
	a.must("GET", "/sync/status", nil, &st)
	if st.NodeID != a.m.NodeID || len(st.Peers) != 1 || st.Peers[0].NodeID != b.m.NodeID || st.Peers[0].Ops.OKAt != 0 || st.Peers[0].Memory.OKAt != 0 || st.Parked == nil {
		t.Fatalf("status: %+v", st)
	}
	a.must("POST", "/sync/run", nil, &st)
	if st.Peers[0].Memory.OKAt == 0 || st.Peers[0].Memory.Error != "" || st.Peers[0].Memory.Tip == "" || st.Peers[0].Ops.OKAt == 0 || st.Peers[0].Ops.Error != "" {
		t.Fatalf("after run: %+v", st)
	}
	// peer routes are authenticated like the rest of the API
	var cur struct {
		NodeID     string `json:"node_id"`
		MemoryHead string `json:"memory_head"`
	}
	b.must("GET", "/mesh/cursors", nil, &cur)
	if cur.NodeID != b.m.NodeID || len(cur.MemoryHead) < 40 {
		t.Fatalf("cursors: %+v", cur)
	}
	// bundle: full without `have`, 204 when the caller already has the head, unknown shas are ignored
	req, _ := http.NewRequest("GET", b.url+"/api/v1/mesh/memory/bundle", nil)
	req.Header.Set("Authorization", "Bearer "+b.tok)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-git-bundle" {
		t.Fatalf("full bundle: %v %v", err, resp)
	}
	for have, want := range map[string]int{cur.MemoryHead: 204, strings.Repeat("a", 40): 200, "not-a-sha": 200} {
		req, _ := http.NewRequest("GET", b.url+"/api/v1/mesh/memory/bundle?have="+have, nil)
		req.Header.Set("Authorization", "Bearer "+b.tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("bundle have=%s: want %d got %v %v", have, want, err, resp)
		}
		resp.Body.Close()
	}
	// removing the peer drops its sync state
	a.must("DELETE", "/nodes/"+b.m.NodeID, nil, nil)
	a.must("GET", "/sync/status", nil, &st)
	if len(st.Peers) != 0 {
		t.Fatalf("peers after delete: %+v", st)
	}
	if code := a.do("POST", "/mesh/nudge", map[string]string{"node_id": "unknown"}, nil); code != 202 {
		t.Fatalf("nudge unknown: %d", code)
	}
}

// (a) a log written on A shows up on B (list and search), pushed by the nudge after the debounced commit.
func TestSyncLogPropagates(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	a.userLog("platypus finding from A")
	eventually(t, "B sees A's log", func() bool { return strings.Contains(b.logTexts(), "platypus finding from A") })
	eventually(t, "B finds it by search", func() bool { return b.searchHas("platypus") })
	var st syncStatus
	b.must("GET", "/sync/status", nil, &st)
	if st.Peers[0].Memory.OKAt == 0 || st.Peers[0].Memory.Error != "" {
		t.Fatalf("B status: %+v", st)
	}
}

// (b) both nodes write concurrently (different files) and both end up with everything; (c) both append to the same
// legacy file name, which the union attribute merges.
func TestSyncConcurrentWrites(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	a.stop()
	b.stop()
	a.userLog("alpha one")
	a.userLog("alpha two")
	b.userLog("bravo one")
	// legacy: the same file name on both nodes, written before they ever met
	day := time.Now().Format("2006-01-02")
	for _, x := range []struct {
		e    *env
		line string
	}{{a, "10:00 > [Old] from a\n"}, {b, "10:01 > [Old] from b\n"}} {
		f := filepath.Join(x.e.m.Cfg.DataDir, "memory", "general", "log", day+"-old.md")
		if err := os.WriteFile(f, []byte("09:00 > [Old] base\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []struct {
		e    *env
		line string
	}{{a, "10:00 > [Old] from a\n"}, {b, "10:01 > [Old] from b\n"}} {
		f := filepath.Join(x.e.m.Cfg.DataDir, "memory", "general", "log", day+"-old.md")
		fh, _ := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0o644)
		fh.WriteString(x.line)
		fh.Close()
	}
	a.m.FlushMemoryForTest()
	b.m.FlushMemoryForTest()
	a.start()
	b.start()
	a.syncRun()
	b.syncRun()
	a.syncRun()
	for _, e := range []*env{a, b} {
		got := e.logTexts()
		for _, want := range []string{"alpha one", "alpha two", "bravo one", "from a", "from b"} {
			if strings.Count(got, want) != 1 {
				t.Fatalf("want exactly one %q in\n%s", want, got)
			}
		}
	}
	if tree(t, a) != tree(t, b) {
		t.Fatal("trees differ after sync")
	}
}

// (d) a manual edited on both sides: the newer edit wins on both nodes and the loser is kept under .conflicts.
func TestSyncManualConflict(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	a.putManual("shared", "# Use when base\nbase")
	a.m.FlushMemoryForTest()
	eventually(t, "B has the manual", func() bool { return b.do("GET", "/knowledge/manuals/shared", nil, nil) == 200 })
	a.stop()
	b.stop()
	a.putManual("shared", "# Use when edited on A\nolder")
	a.m.FlushMemoryForTest()
	t0 := time.Now().Unix() // commit times have one-second resolution; B's edit must be in a later second
	eventually(t, "next second", func() bool { return time.Now().Unix() > t0 })
	b.putManual("shared", "# Use when edited on B\nnewer")
	b.m.FlushMemoryForTest()
	a.start()
	b.start()
	a.syncRun()
	b.syncRun()
	a.syncRun()
	for _, e := range []*env{a, b} {
		var mi struct{ Body string }
		e.must("GET", "/knowledge/manuals/shared", nil, &mi)
		if !strings.Contains(mi.Body, "edited on B") {
			t.Fatalf("winner: %q", mi.Body)
		}
		g, _ := filepath.Glob(filepath.Join(e.m.Cfg.DataDir, "memory", "manuals", ".conflicts", "shared.*.md"))
		if len(g) != 1 {
			t.Fatalf("conflicts: %v", g)
		}
		if body, _ := os.ReadFile(g[0]); !strings.Contains(string(body), "edited on A") {
			t.Fatalf("loser content: %q", body)
		}
	}
	if tree(t, a) != tree(t, b) {
		t.Fatal("trees differ after conflict resolution")
	}
}

// (e) B is unreachable while A writes; when B returns (pull on /sync/run, as the 60 s loop or an online transition
// would) it catches up, and A gets B's writes made meanwhile.
func TestSyncOfflineReturn(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	a.userLog("before the outage")
	eventually(t, "B has the first entry", func() bool { return strings.Contains(b.logTexts(), "before the outage") })
	b.stop()
	for _, x := range []string{"during one", "during two", "during three"} {
		a.userLog(x)
	}
	a.m.FlushMemoryForTest()
	b.userLog("written offline on B")
	b.m.FlushMemoryForTest()
	var st syncStatus
	st = b.syncRun() // B cannot reach A? A is up, B's own server is down: B still pulls
	b.start()
	st = a.syncRun()
	st = b.syncRun()
	for _, e := range []*env{a, b} {
		got := e.logTexts()
		for _, want := range []string{"before the outage", "during one", "during two", "during three", "written offline on B"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q in\n%s", want, got)
			}
		}
	}
	// a peer that is down is an error in the status, not a crash
	a.stop()
	st = b.syncRun()
	if st.Peers[0].Memory.Error == "" {
		t.Fatalf("expected an error while A is down: %+v", st)
	}
	a.start()
	st = b.syncRun()
	if st.Peers[0].Memory.Error != "" {
		t.Fatalf("error should clear: %+v", st)
	}
}

// (f) the first sync of two independently seeded repos (unrelated histories) merges cleanly.
func TestSyncFirstSyncUnrelatedHistories(t *testing.T) {
	t.Parallel()
	a, b := newEnv(t), newEnv(t) // not paired yet: each has its own seed commit
	a.userLog("only on A")
	b.userLog("only on B")
	a.m.FlushMemoryForTest()
	b.m.FlushMemoryForTest()
	a.must("POST", "/nodes", map[string]string{"url": b.url, "key": b.tok}, nil)
	b.must("POST", "/nodes", map[string]string{"url": a.url, "key": a.tok}, nil)
	var st syncStatus
	st = a.syncRun()
	if st.Peers[0].Memory.Error != "" {
		t.Fatalf("first sync: %+v", st)
	}
	st = b.syncRun()
	st = a.syncRun()
	for _, e := range []*env{a, b} {
		got := e.logTexts()
		if !strings.Contains(got, "only on A") || !strings.Contains(got, "only on B") {
			t.Fatalf("missing entries:\n%s", got)
		}
		var ms []struct{ Name string }
		e.must("GET", "/knowledge/manuals", nil, &ms)
		if len(ms) != 2 {
			t.Fatalf("seeded manuals should merge to 2, got %+v", ms)
		}
	}
	if tree(t, a) != tree(t, b) {
		t.Fatal("trees differ")
	}
	_ = core.MaxLogText
}

func (e *env) putManual(name, body string) {
	e.t.Helper()
	if _, _, err := e.m.PutManual(context.Background(), name, body); err != nil {
		e.t.Fatal(err)
	}
}

// syncRun pulls from every peer through the manager (works while this node's own HTTP server is stopped).
func (e *env) syncRun() syncStatus {
	e.t.Helper()
	e.m.SyncAllMemory(context.Background())
	m, err := e.m.SyncStatus(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	b, _ := json.Marshal(m)
	var st syncStatus
	json.Unmarshal(b, &st)
	return st
}
