package mesh

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/mesh/meshtest"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// rig: one peer server (node "B") and a client on node "A", both on a meshtest.Net.
type rig struct {
	net  *meshtest.Net
	srv  *httptest.Server
	c    *Client
	seen chan *http.Request // the requests the peer got (with their bodies read into X-Body)
}

func newRig(t *testing.T, base string, h http.HandlerFunc) *rig {
	t.Helper()
	r := &rig{net: meshtest.New(), seen: make(chan *http.Request, 8)}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		req.Header.Set("X-Body", string(b))
		r.seen <- req
		if h != nil {
			h(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	addr := strings.TrimPrefix(r.srv.URL, "http://")
	r.net.Host("B", addr)
	nodes := map[string]store.Node{"B": {ID: "B", URL: r.srv.URL + base, AuthToken: "pair"}, "stub": {ID: "stub"}}
	r.c = New(Deps{NodeID: "A", Dialer: r.net.Dialer("A"),
		Node: func(_ context.Context, id string) (store.Node, error) {
			n, ok := nodes[id]
			if !ok {
				return n, store.ErrNotFound
			}
			return n, nil
		},
		Sign: func(_ context.Context, req *http.Request, peer store.Node, body []byte) error {
			req.Header.Set("Authorization", "Signed "+peer.ID+" "+req.Method+" "+req.URL.RequestURI()+" "+string(body))
			return nil
		}})
	return r
}

func TestDoRoutesByNodeIDAndSigns(t *testing.T) {
	r := newRig(t, "/prefix/", nil)
	req, _ := http.NewRequest("POST", "/api/v1/mesh/jobs?x=1", strings.NewReader(`{"a":1}`))
	resp, err := r.c.Do(context.Background(), "B", req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got := <-r.seen
	if got.URL.RequestURI() != "/prefix/api/v1/mesh/jobs?x=1" || got.Header.Get("X-Body") != `{"a":1}` {
		t.Fatalf("peer got %s body %q", got.URL.RequestURI(), got.Header.Get("X-Body"))
	}
	// signed over the final URL (the route's base path included) and the body
	if a := got.Header.Get("Authorization"); a != `Signed B POST /prefix/api/v1/mesh/jobs?x=1 {"a":1}` {
		t.Fatalf("authorization %q", a)
	}
}

func TestDoKeepsCallerAuthorizationAndDoPairingIsUnsigned(t *testing.T) {
	r := newRig(t, "", nil)
	req, _ := http.NewRequest("GET", "/api/v1/info", nil)
	req.Header.Set("Authorization", "Bearer pair")
	resp, err := r.c.Do(context.Background(), "B", req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if a := (<-r.seen).Header.Get("Authorization"); a != "Bearer pair" {
		t.Fatalf("authorization %q", a)
	}
	req, _ = http.NewRequest("GET", "/api/v1/info", nil)
	resp, err = r.c.DoPairing(context.Background(), r.srv.URL, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if a := (<-r.seen).Header.Get("Authorization"); a != "" {
		t.Fatalf("a pairing call was signed: %q", a)
	}
}

func TestDoNoRoute(t *testing.T) {
	r := newRig(t, "", nil)
	for _, peer := range []string{"stub", "unknown"} {
		req, _ := http.NewRequest("GET", "/api/v1/info", nil)
		if _, err := r.c.Do(context.Background(), peer, req); !errors.Is(err, ErrNoRoute) {
			t.Fatalf("%s: %v", peer, err)
		}
	}
	req, _ := http.NewRequest("GET", "/api/v1/info", nil)
	if _, err := r.c.DoPairing(context.Background(), "http://", req); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("empty host: %v", err)
	}
}

func TestBlockedPeerFailsBeforeWriting(t *testing.T) {
	var hits atomic.Int32
	r := newRig(t, "", func(http.ResponseWriter, *http.Request) { hits.Add(1) })
	req, _ := http.NewRequest("GET", "/api/v1/info", nil)
	resp, err := r.c.Do(context.Background(), "B", req) // a kept-alive connection now exists
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	r.net.Block("A", "B") // also cuts that connection
	req, _ = http.NewRequest("POST", "/api/v1/mesh/jobs", strings.NewReader("{}"))
	if _, err := r.c.Do(context.Background(), "B", req); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("blocked: %v", err)
	}
	r.net.Unblock("A", "B")
	req, _ = http.NewRequest("GET", "/api/v1/info", nil)
	if resp, err := r.c.Do(context.Background(), "B", req); err != nil {
		t.Fatalf("after unblock: %v", err)
	} else {
		resp.Body.Close()
	}
	if hits.Load() != 2 {
		t.Fatalf("%d calls reached the peer, want 2", hits.Load())
	}
}

func TestRetryRule(t *testing.T) {
	post, _ := http.NewRequest("POST", "/x", nil)
	keyed, _ := http.NewRequest("POST", "/x", nil)
	keyed.Header.Set("Idempotency-Key", "k")
	get, _ := http.NewRequest("GET", "/x", nil)
	head, _ := http.NewRequest("HEAD", "/x", nil)
	for _, c := range []struct {
		req   *http.Request
		wrote bool
		want  bool
	}{
		{post, false, true}, {post, true, false}, {keyed, true, true}, {get, true, true}, {head, true, true},
	} {
		if got := canRetry(c.req, c.wrote); got != c.want {
			t.Errorf("%s key=%q wrote=%v: %v, want %v", c.req.Method, c.req.Header.Get("Idempotency-Key"), c.wrote, got, c.want)
		}
	}
}

// With two routes (R2 adds them; R0 has one), a dial failure on the first tries the second, and a POST that failed
// after it was written does not.
func TestSendTriesNextRouteOnlyWhenSafe(t *testing.T) {
	r := newRig(t, "", nil)
	good, _ := routes(store.Node{ID: "B", URL: r.srv.URL})
	dead, _ := routes(store.Node{ID: "B", URL: "http://127.0.0.1:1"}) // nothing listens on port 1
	rs := []route{dead[0], good[0]}
	noSign := func(*http.Request) error { return nil }
	req, _ := http.NewRequest("POST", "/api/v1/mesh/jobs", nil)
	resp, err := r.c.send(context.Background(), rs, req, []byte("{}"), noSign)
	if err != nil {
		t.Fatalf("dial failure should fail over: %v", err)
	}
	resp.Body.Close()
	<-r.seen

	// a peer that drops the connection after reading the request: written, so a POST is not sent again
	drop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	}))
	defer drop.Close()
	dropped, _ := routes(store.Node{ID: "B", URL: drop.URL})
	rs = []route{dropped[0], good[0]}
	req, _ = http.NewRequest("POST", "/api/v1/mesh/jobs", nil)
	if _, err := r.c.send(context.Background(), rs, req, []byte("{}"), noSign); err == nil {
		t.Fatal("a written POST was retried on the next route")
	}
	select {
	case got := <-r.seen:
		t.Fatalf("the second route got %s", got.URL)
	default:
	}
	req, _ = http.NewRequest("GET", "/api/v1/info", nil)
	if resp, err := r.c.send(context.Background(), rs, req, nil, noSign); err != nil {
		t.Fatalf("a GET should be retried: %v", err)
	} else {
		resp.Body.Close()
	}
}

func TestStreamUpgrades(t *testing.T) {
	r := newRig(t, "", func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Upgrade") != "echo" {
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		c, rw, _ := w.(http.Hijacker).Hijack()
		defer c.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		rw.Flush()
		line, _ := rw.ReadString('\n')
		rw.WriteString("echo " + line)
		rw.Flush()
	})
	req, _ := http.NewRequest("GET", "/api/v1/mesh/pipe", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "echo")
	s, resp, err := r.c.Stream(context.Background(), "B", req)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if resp.StatusCode != 101 || !strings.HasPrefix((<-r.seen).Header.Get("Authorization"), "Signed B GET") {
		t.Fatalf("stream: %v", resp.Status)
	}
	io.WriteString(s, "hello\n")
	if got, _ := bufio.NewReader(s).ReadString('\n'); got != "echo hello\n" {
		t.Fatalf("got %q", got)
	}
	// no upgrade: the answer comes back with an error
	req, _ = http.NewRequest("GET", "/api/v1/mesh/pipe", nil)
	if s, resp, err := r.c.Stream(context.Background(), "B", req); err == nil || s != nil || resp.StatusCode != 400 {
		t.Fatalf("refused stream: %v %v", err, resp)
	}
}
