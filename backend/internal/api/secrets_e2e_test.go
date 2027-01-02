package api_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const (
	mkAcct = "MARK-ACCT-TOKEN-7f3a91"
	mkEnv  = "MARK-ACCT-ENV-2b8c44"
	mkGit  = "MARK-GIT-TOKEN-91d0ee"
	mkMcpE = "MARK-MCP-ENV-5e6a17"
	mkMcpH = "MARK-MCP-HDR-c04b2d"
	mkVltG = "MARK-VAULT-GLOBAL-3d71f0"
	mkVltP = "MARK-VAULT-PROJECT-8a02c6"
)

var allMarkers = []string{mkAcct, mkEnv, mkGit, mkMcpE, mkMcpH, mkVltG, mkVltP}

// recorder keeps every response body of a /mesh/ call that any node makes (the nodes call each other through
// their mesh.Client, whose transport newEnvOpts wraps in meshTap).
type recorder struct {
	mu     sync.Mutex
	bodies map[string][]string // route -> response bodies
}

// meshTap wraps every node's mesh transport (core.Config.MeshWrapTransport); it feeds the active recorder, if a
// test has one.
type meshTap struct{ next http.RoundTripper }

var activeRec atomic.Pointer[recorder]

type rtBox struct {
	wrap func(next http.RoundTripper) http.RoundTripper
}

// transportOverride, when set, replaces meshTap.next (see overrideTransport).
var transportOverride atomic.Pointer[rtBox]

// overrideTransport routes every node's peer calls through wrap(next) for the rest of the test, next being the
// node's own mesh transport. It is process-wide: a test that uses it stays serial.
func overrideTransport(t *testing.T, wrap func(next http.RoundTripper) http.RoundTripper) {
	t.Helper()
	transportOverride.Store(&rtBox{wrap})
	t.Cleanup(func() { transportOverride.Store(nil) })
}

func (m meshTap) RoundTrip(req *http.Request) (*http.Response, error) {
	next := m.next
	if o := transportOverride.Load(); o != nil {
		next = o.wrap(next)
	}
	resp, err := next.RoundTrip(req)
	r := activeRec.Load()
	if err != nil || r == nil || !strings.Contains(req.URL.Path, "/api/v1/mesh/") {
		return resp, err
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(b))
	route := req.Method + " " + regexp.MustCompile(`/[0-9A-Za-z]{26}\b|/[0-9a-f]{64}\b`).ReplaceAllString(strings.SplitN(req.URL.Path, "/api/v1", 2)[1], "/{id}")
	r.mu.Lock()
	r.bodies[route] = append(r.bodies[route], string(b))
	r.mu.Unlock()
	return resp, nil
}

func (r *recorder) snapshot() map[string][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string][]string{}
	for k, v := range r.bodies {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func recordMesh(t *testing.T) *recorder {
	t.Helper()
	rec := &recorder{bodies: map[string][]string{}}
	activeRec.Store(rec)
	t.Cleanup(func() { activeRec.Store(nil) })
	return rec
}

// sealLocal encrypts like the node does for its own secrets (AES-GCM with node.key).
func (e *env) sealLocal(plain string) []byte {
	e.t.Helper()
	k, err := os.ReadFile(filepath.Join(e.m.Cfg.DataDir, "node.key"))
	if err != nil {
		e.t.Fatal(err)
	}
	blk, _ := aes.NewCipher(k)
	g, _ := cipher.NewGCM(blk)
	n := make([]byte, g.NonceSize())
	rand.Read(n)
	return g.Seal(n, n, []byte(plain), nil)
}

func (e *env) openLocal(ct []byte) string {
	e.t.Helper()
	k, _ := os.ReadFile(filepath.Join(e.m.Cfg.DataDir, "node.key"))
	blk, _ := aes.NewCipher(k)
	g, _ := cipher.NewGCM(blk)
	if len(ct) < g.NonceSize() {
		return ""
	}
	pt, err := g.Open(nil, ct[:g.NonceSize()], ct[g.NonceSize():], nil)
	if err != nil {
		return ""
	}
	return string(pt)
}

func (e *env) accountToken(accountID string) string {
	e.t.Helper()
	secs, err := e.m.DB.Secrets(context.Background(), accountID, e.m.NodeID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, ct := range secs {
		return e.openLocal(ct)
	}
	return ""
}

func (e *env) gitToken(credID string) string {
	ct, err := e.m.DB.GitCredentialSecret(context.Background(), credID, e.m.NodeID)
	if err != nil {
		return ""
	}
	return e.openLocal(ct)
}

// peerCall is a signed call (v2) from node `from` to node e.
func (e *env) peerCall(from *env, method, path string, body []byte) (int, string) {
	e.t.Helper()
	full := "/api/v1" + path
	return e.raw(method, full, auth.SignHeaderV2(from.identity(), from.m.NodeID, e.m.NodeID, method, full, body, store.Now()), body)
}

func containsAny(hay string, markers []string) string {
	for _, m := range markers {
		if strings.Contains(hay, m) {
			return m
		}
	}
	// base64 anywhere inside a JSON string value
	for _, q := range regexp.MustCompile(`"([A-Za-z0-9+/_=-]{16,})"`).FindAllStringSubmatch(hay, -1) {
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if d, err := enc.DecodeString(q[1]); err == nil {
				for _, m := range markers {
					if bytes.Contains(d, []byte(m)) {
						return m + " (base64)"
					}
				}
			}
		}
	}
	for _, m := range markers {
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
			full := enc.EncodeToString([]byte(m))
			if strings.Contains(hay, full[:len(full)-4]) {
				return m + " (base64 text)"
			}
		}
	}
	return ""
}

type secretFixture struct {
	acct           store.Account
	cred           store.GitCredential
	vaultG, vaultP vaultItem
}

// vaultValue is the vault value this node holds (opened), "" when it has none.
func (e *env) vaultValue(id string) string {
	ct, err := e.m.DB.VaultValue(context.Background(), id, e.m.NodeID)
	if err != nil {
		return ""
	}
	return e.openLocal(ct)
}

func (f *secretFixture) setup(t *testing.T, a *env) {
	t.Helper()
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "secret-fake", "token": mkAcct, "env": map[string]string{"EXTRA": mkEnv}}, &f.acct)
	var err error
	f.cred, err = a.m.DB.CreateGitCredential(context.Background(), store.GitCredential{Kind: "github", Label: "gh", Host: "github.com", Username: "me"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.m.DB.PutGitCredentialSecret(context.Background(), f.cred.ID, a.m.NodeID, a.sealLocal(mkGit)); err != nil {
		t.Fatal(err)
	}
	var vp store.Project
	a.must("POST", "/projects", map[string]any{"name": "vault-proj"}, &vp)
	a.must("POST", "/secrets", map[string]any{"name": "VAULT_GLOBAL_KEY", "value": mkVltG}, &f.vaultG)
	a.must("POST", "/secrets?project="+vp.ID, map[string]any{"name": "VAULT_PROJECT_KEY", "value": mkVltP}, &f.vaultP)
	a.must("PUT", "/mcp-servers/ex", map[string]any{"type": "stdio", "command": "npx", "env": map[string]string{"K": mkMcpE}}, nil)
	a.must("PUT", "/mcp-servers/exh", map[string]any{"type": "http", "url": "https://h.example/mcp", "headers": map[string]string{"Authorization": mkMcpH}}, nil)
}

func (f *secretFixture) check(t *testing.T, e *env, name string) {
	t.Helper()
	eventually(t, name+" secrets", func() bool {
		var v, w map[string]any
		if e.do("GET", "/mcp-servers/ex?reveal=true", nil, &v) != 200 || e.do("GET", "/mcp-servers/exh?reveal=true", nil, &w) != 200 {
			return false
		}
		env, _ := v["env"].(map[string]any)
		hd, _ := w["headers"].(map[string]any)
		return e.vaultValue(f.vaultG.ID) == mkVltG && e.vaultValue(f.vaultP.ID) == mkVltP &&
			e.accountToken(f.acct.ID) == mkAcct && e.gitToken(f.cred.ID) == mkGit && env["K"] == mkMcpE && hd["Authorization"] == mkMcpH &&
			e.count(`SELECT COUNT(*) FROM provider_account WHERE id=? AND env LIKE ?`, f.acct.ID, "%"+mkEnv+"%") == 1
	})
}

func TestSecretsSealedToEachNodeAndNeverInTheClear(t *testing.T) {
	logBuf := &lockedBuf{} // background goroutines (memsync after a mesh nudge) log while the test reads it
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	rec := recordMesh(t)

	ns := startNodes(t, 3)
	a, b, c := ns[0], ns[1], ns[2]
	var f secretFixture
	f.setup(t, a)
	a.compact() // B and C can only catch up through the snapshot route
	for i := 0; i < 3; i++ {
		a.syncRun()
		b.syncRun()
		c.syncRun()
	}
	f.check(t, b, "B")
	f.check(t, c, "C")

	// B holds the plaintext now and C can also get it from B while A is away
	a.stop()
	if n := c.count(`SELECT COUNT(*) FROM secret_envelope WHERE recipient_node=?`, c.m.NodeID); n != 0 {
		t.Fatalf("C holds envelopes addressed to itself: %d", n)
	}
	if n := b.count(`SELECT COUNT(*) FROM secret_envelope WHERE recipient_node=?`, c.m.NodeID); n == 0 {
		t.Fatal("B never sealed anything for C")
	}
	a.start()

	// every /mesh/ route, called as a registered peer, recorded too
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "routes"}, &proj)
	for _, rt := range []struct{ method, path string }{
		{"GET", "/mesh/cursors"},
		{"GET", "/mesh/ops?origin=" + a.m.NodeID + "&after=0"},
		{"GET", "/mesh/snapshot?origin=" + a.m.NodeID},
		{"GET", "/mesh/memory/bundle"},
		{"GET", "/mesh/blob/" + strings.Repeat("a", 64)},
		{"GET", "/mesh/repo/" + proj.ID + "/bundle"},
		{"GET", "/mesh/secrets"},
	} {
		code, body := a.peerCall(b, rt.method, rt.path, nil)
		rec.mu.Lock()
		rec.bodies[rt.method+" "+rt.path] = append(rec.bodies[rt.method+" "+rt.path], body)
		rec.mu.Unlock()
		if code == 401 || code == 403 {
			t.Fatalf("%s %s as a registered peer: %d", rt.method, rt.path, code)
		}
	}
	// job routes: A is no worker, so these are refused (403/404 by design); usage: A is not the account's
	// meter node (409); only their bodies are recorded
	for _, rt := range []struct{ method, path string }{
		{"GET", "/mesh/usage/" + f.acct.ID},
		{"POST", "/mesh/jobs"},
		{"GET", "/mesh/jobs/unknown"},
		{"POST", "/mesh/jobs/unknown/cancel"},
	} {
		_, body := a.peerCall(b, rt.method, rt.path, []byte(`{}`))
		rec.mu.Lock()
		rec.bodies[rt.method+" "+rt.path] = append(rec.bodies[rt.method+" "+rt.path], body)
		rec.mu.Unlock()
	}
	// forward: an envelope without an Idempotency-Key is refused (400); its body is recorded (the forwarded
	// answers themselves are those of the agent-class write routes, none of which returns a secret)
	if code, body := a.peerCall(b, "POST", "/mesh/forward", []byte(`{}`)); code != 400 {
		t.Fatalf("bare forward envelope: %d %s", code, body)
	} else {
		rec.mu.Lock()
		rec.bodies["POST /mesh/forward"] = append(rec.bodies["POST /mesh/forward"], body)
		rec.mu.Unlock()
	}
	if code, body := a.peerCall(b, "POST", "/mesh/nudge", []byte(`{"node_id":"`+b.m.NodeID+`"}`)); code >= 300 {
		t.Fatalf("nudge %d %s", code, body)
	} else {
		rec.mu.Lock()
		rec.bodies["POST /mesh/nudge"] = append(rec.bodies["POST /mesh/nudge"], body)
		rec.mu.Unlock()
	}
	var ib infoDoc
	b.must("GET", "/info", nil, &ib)
	reg, _ := json.Marshal(map[string]any{"node_id": b.m.NodeID, "identity": ib.Identity})
	if code, body := a.raw("POST", "/api/v1/mesh/register", "Bearer "+a.tok, reg); code != 200 {
		t.Fatalf("register %d %s", code, body)
	} else {
		rec.mu.Lock()
		rec.bodies["POST /mesh/register"] = append(rec.bodies["POST /mesh/register"], body)
		rec.mu.Unlock()
	}

	time.Sleep(300 * time.Millisecond) // background pulls started by the nudge
	snap := rec.snapshot()

	// the test covers exactly the routes the server has
	src, err := os.ReadFile("routes_mesh.go")
	if err != nil {
		t.Fatal(err)
	}
	covered := " " + strings.Join(keys(snap), " ") + " "
	for _, m := range regexp.MustCompile(`"(GET|POST) "\+p\+"(/mesh/[^"]*)"`).FindAllStringSubmatch(string(src), -1) {
		route := strings.NewReplacer("{sha}", "{id}", "{id}", "{id}").Replace(m[1] + " " + m[2])
		if !strings.Contains(covered, " "+route) && !strings.Contains(covered, " "+strings.SplitN(route, "{", 2)[0]) {
			t.Errorf("route %s is not covered by the plaintext test", route)
		}
	}
	for route, bs := range snap {
		for _, b := range bs {
			if m := containsAny(b, allMarkers); m != "" {
				t.Errorf("secret marker %s in a response of %s", m, route)
			}
		}
	}
	for _, n := range ns {
		for _, q := range []string{`SELECT COUNT(*) FROM oplog WHERE cols LIKE ? OR pk LIKE ?`} {
			for _, m := range allMarkers {
				if n.count(q, "%"+m+"%", "%"+m+"%") != 0 {
					t.Errorf("marker %s in the oplog of %s", m, n.m.NodeID)
				}
				if n.count(`SELECT COUNT(*) FROM secret_envelope WHERE instr(CAST(ciphertext AS TEXT), ?)>0`, m) != 0 {
					t.Errorf("marker %s in an envelope", m)
				}
			}
		}
		for _, m := range []string{mkVltG, mkVltP} {
			if hits := n.dbHasText(m); len(hits) != 0 {
				t.Errorf("vault marker %s outside the sealed table on %s: %v", m, n.m.NodeID, hits)
			}
		}
		if s := containsAny(n.logTexts(), allMarkers); s != "" {
			t.Errorf("marker %s in the knowledge log", s)
		}
	}
	if s := containsAny(logBuf.String(), allMarkers); s != "" {
		t.Errorf("marker %s in the process log", s)
	}

	// only envelopes addressed to the caller come back
	for _, who := range []*env{b, c} {
		code, body := a.peerCall(who, "GET", "/mesh/secrets", nil)
		var out struct{ Envelopes []store.Envelope }
		if code != 200 || json.Unmarshal([]byte(body), &out) != nil || len(out.Envelopes) == 0 {
			t.Fatalf("secrets for %s: %d %s", who.m.NodeID, code, body)
		}
		for _, e := range out.Envelopes {
			if e.RecipientNode != who.m.NodeID || e.SenderNode != a.m.NodeID {
				t.Fatalf("envelope %+v is not for the caller", e)
			}
		}
	}
	// unsigned and pairing-style callers never get one
	if code, _ := a.raw("GET", "/api/v1/mesh/secrets", "Bearer "+a.tok, nil); code != 403 {
		t.Fatalf("local token on /mesh/secrets: %d", code)
	}
	if code, _ := a.raw("GET", "/api/v1/mesh/secrets", "", nil); code != 401 {
		t.Fatalf("anonymous on /mesh/secrets: %d", code)
	}
}

func keys(m map[string][]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestSecretsLateNodeOfflineHolderReplayAndTamper(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	var f secretFixture
	f.setup(t, a)
	syncBoth(a, b)
	syncBoth(a, b)
	f.check(t, b, "B")

	// replay: the same envelopes again change nothing
	ver := b.count(`SELECT version FROM secret_version WHERE kind='account_secret' AND owner_id=?`, f.acct.ID)
	syncBoth(a, b)
	if b.count(`SELECT version FROM secret_version WHERE kind='account_secret' AND owner_id=?`, f.acct.ID) != ver {
		t.Fatal("a replayed envelope changed the version")
	}

	// a node that joins while the original holder is offline gets the secrets from B
	d := newEnv(t)
	pairLate(b, d)
	a.stop()
	for i := 0; i < 3; i++ {
		b.syncRun()
		d.syncRun()
	}
	f.check(t, d, "D")

	// a tampered envelope is refused and the old value stays
	a.start()
	newer := a.sealLocal("MARK-ROTATED-TOKEN-aa11")
	if err := a.m.DB.PutSecret(context.Background(), f.acct.ID, a.m.NodeID, "MEOWSTRO_TOKEN", newer); err != nil {
		t.Fatal(err)
	}
	b.syncRun() // B asks A for envelopes: A seals the rotated value now
	b.sql(`UPDATE secret_version SET version=version-1 WHERE kind='account_secret'`)
	a.sql(`UPDATE secret_envelope SET ciphertext=substr(ciphertext,1,length(ciphertext)-1)||x'00' WHERE kind='account_secret'`)
	before := b.accountToken(f.acct.ID)
	b.syncRun()
	if got := b.accountToken(f.acct.ID); got != before {
		t.Fatalf("a tampered envelope changed the secret: %q -> %q", before, got)
	}
}

func TestUnpairedNodeGetsNoMoreSecrets(t *testing.T) {
	slowTest(t)
	t.Parallel()
	ns := startNodes(t, 3)
	a, b, c := ns[0], ns[1], ns[2]
	var f secretFixture
	f.setup(t, a)
	for i := 0; i < 3; i++ {
		a.syncRun()
		b.syncRun()
		c.syncRun()
	}
	f.check(t, c, "C")

	// C is removed from the mesh (on A and B), then the token is rotated on A
	a.must("DELETE", "/nodes/"+c.m.NodeID, nil, nil)
	b.must("DELETE", "/nodes/"+c.m.NodeID, nil, nil)
	if n := a.count(`SELECT COUNT(*) FROM secret_envelope WHERE recipient_node=?`, c.m.NodeID); n != 0 {
		t.Fatalf("envelopes for the unpaired node survived: %d", n)
	}
	if code, _ := a.peerCall(c, "GET", "/mesh/secrets", nil); code != 401 {
		t.Fatalf("the unpaired node still passes: %d", code)
	}
	if code, _ := a.peerCall(c, "GET", "/mesh/cursors", nil); code != 401 {
		t.Fatalf("the unpaired node can still read the mesh: %d", code)
	}
	if err := a.m.DB.PutSecret(context.Background(), f.acct.ID, a.m.NodeID, "MEOWSTRO_TOKEN", a.sealLocal("MARK-ROTATED-TOKEN-bb22")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		a.syncRun()
		b.syncRun()
		c.syncRun()
	}
	eventually(t, "B gets the rotated token", func() bool { return b.accountToken(f.acct.ID) == "MARK-ROTATED-TOKEN-bb22" })
	if got := c.accountToken(f.acct.ID); got != mkAcct {
		t.Fatalf("the unpaired node got %q", got)
	}
}

// The base instructions and the context preview follow the toys the MCP server actually offers the cat.
func TestContextFollowsEnabledToys(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var p store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &p)
	cat := e.spawnCat(p.ID, acc.ID, "Biscuit", "say hi")
	base := func() string {
		var v core.ContextView
		e.must("GET", "/agents/"+cat.ID+"/context", nil, &v)
		return v.Layers[0].Text
	}
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"settings": map[string]any{"enabled_toys": []string{}}}, nil)
	if b := base(); strings.Contains(b, "task_start") || strings.Contains(b, "post_purr") || !strings.Contains(b, "cannot start background tasks") {
		t.Fatalf("essentials-only base: %s", b)
	}
	e.must("PATCH", "/agents/"+cat.ID, map[string]any{"settings": map[string]any{"enabled_toys": []string{"task_start", "task_output", "post_purr"}}}, nil)
	if b := base(); !strings.Contains(b, "task_start") || !strings.Contains(b, "post_purr") || strings.Contains(b, "checkpoint") {
		t.Fatalf("task toys base: %s", b)
	}
}
