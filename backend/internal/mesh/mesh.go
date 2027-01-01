// Package mesh is the one transport for calls between paired nodes (design/mesh-one-workspace.md §1). Every peer
// HTTP call of the node goes through a Client: callers name the peer by node id, the Client picks the route, signs
// the call and sends it. Slice R0: one direct route per peer (the node's stored URL), signature v1 (done by the node
// through Deps.Sign), no reverse links or relays yet. Slice R1: Deps.Sign signs v2 (target, nonce) towards peers that
// advertise capabilities.mesh = 2, v1 towards older ones.
//
// It is a service in the sense of docs/architecture.md#core-services-and-lock-order: it never imports core and gets
// what it needs through Deps. It holds no locks.
package mesh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Dialer opens the connections of every route. Nil in Deps is a plain net.Dialer; tests pass a meshtest.Net's
// dialer, which can block pairs of nodes.
type Dialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// Deps is what the Client needs from the node.
type Deps struct {
	// NodeID is this node's id.
	NodeID string
	// Node looks a peer up by id (the node store): its URL is the direct route, the rest is for Sign.
	Node func(ctx context.Context, id string) (store.Node, error)
	// Sign authenticates a request to peer with this node's key (or the pairing key until the peer pinned ours).
	// It gets the final URL (route applied) and the whole body.
	Sign func(ctx context.Context, req *http.Request, peer store.Node, body []byte) error
	// Dialer opens connections (nil = net.Dialer). core.Config.MeshDialer.
	Dialer Dialer
	// WrapTransport, if set, wraps the client's transport (which dials through Dialer); tests use it to record or
	// fault-inject peer calls. core.Config.MeshWrapTransport.
	WrapTransport func(http.RoundTripper) http.RoundTripper
}

// ErrNoRoute is returned when a peer has no address to try (a stub node row, or an unknown id).
var ErrNoRoute = errors.New("mesh: no route to peer")

// ErrAfterWrite is joined to the error of a call that failed after its request was written (the connection broke
// or the deadline passed while waiting for the answer): the peer may have applied it. A forwarded write reports that
// as the ambiguous "timeout" (design/mesh-one-workspace.md §4).
var ErrAfterWrite = errors.New("mesh: the request was written before the failure")

// Client sends calls to peers. Safe for concurrent use.
type Client struct {
	d  Deps
	hc *http.Client
}

// New builds a Client. Node and Sign are required.
func New(d Deps) *Client {
	if d.Node == nil || d.Sign == nil {
		panic("mesh.New: Node and Sign are required")
	}
	dial := d.Dialer
	if dial == nil {
		dial = &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = dial.DialContext
	tr.Proxy = nil // peers are dialled directly (the Dialer decides), never through an environment proxy
	// No Timeout: timeouts stay with the caller's context (peerCallTimeout); Do adds no deadline of its own.
	var rt http.RoundTripper = tr
	if d.WrapTransport != nil {
		rt = d.WrapTransport(tr)
	}
	return &Client{d: d, hc: &http.Client{Transport: rt}}
}

// route is one way to reach a peer. R0 has one kind: direct, to a base URL.
type route struct {
	kind string // "direct"
	base *url.URL
}

// routes lists the routes to n in the order to try them. R0: the node's URL, if it has one.
func routes(n store.Node) ([]route, error) {
	if n.URL == "" {
		return nil, fmt.Errorf("%w %s", ErrNoRoute, n.ID)
	}
	u, err := url.Parse(n.URL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%w %s: bad url %q", ErrNoRoute, n.ID, n.URL)
	}
	return []route{{kind: "direct", base: u}}, nil
}

// Do sends req to peer over the best route, signs it and retries on another route when it is safe to (see
// canRetry). req's URL is a path plus query (e.g. "/api/v1/info"); its host, if any, is replaced by the route's. A
// request that already carries an Authorization header is sent as is. The caller closes the response body; the
// deadline is the caller's (ctx).
func (c *Client) Do(ctx context.Context, peer string, req *http.Request) (*http.Response, error) {
	n, err := c.d.Node(ctx, peer)
	if err != nil {
		return nil, fmt.Errorf("%w %s: %v", ErrNoRoute, peer, err)
	}
	rs, err := routes(n)
	if err != nil {
		return nil, err
	}
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}
	return c.send(ctx, rs, req, body, func(out *http.Request) error {
		if out.Header.Get("Authorization") != "" {
			return nil
		}
		return c.d.Sign(ctx, out, n, body)
	})
}

// DoPairing sends req unsigned over a direct route to baseURL: the entry point for the calls made with the pairing
// key, before the peer is a stored node or before it pinned our key (the POST /nodes probe and RegisterWithPeer's
// /info and /mesh/register). The caller sets the pairing key as the Authorization header.
func (c *Client) DoPairing(ctx context.Context, baseURL string, req *http.Request) (*http.Response, error) {
	rs, err := routes(store.Node{ID: baseURL, URL: baseURL})
	if err != nil {
		return nil, err
	}
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}
	return c.send(ctx, rs, req, body, func(*http.Request) error { return nil })
}

// Stream opens a full-duplex stream to peer (WebSocket proxying, event streams, relay pipes): req is sent like Do,
// with the caller's Upgrade and Connection headers, and a 101 Switching Protocols answer yields the connection. Any
// other answer is returned with a nil stream and an error (its body is closed). The request is marked
// Meowstro-Body: stream (design §3): its integrity comes from the outer (or, relayed, the inner) TLS.
func (c *Client) Stream(ctx context.Context, peer string, req *http.Request) (io.ReadWriteCloser, *http.Response, error) {
	req.Header.Set(auth.BodyHeader, auth.BodyStream) // signature v2 covers an empty body; the stream is not signed
	resp, err := c.Do(ctx, peer, req)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body.Close()
		return nil, resp, fmt.Errorf("mesh: stream to %s: %s", peer, resp.Status)
	}
	rw, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		resp.Body.Close()
		return nil, resp, fmt.Errorf("mesh: stream to %s: the answer is not writable", peer)
	}
	return rw, resp, nil
}

// send tries the routes in order until one answers or a failure may not be retried.
func (c *Client) send(ctx context.Context, rs []route, req *http.Request, body []byte, sign func(*http.Request) error) (*http.Response, error) {
	var errs []error
	for _, r := range rs {
		out, err := build(ctx, r, req, body)
		if err != nil {
			return nil, err
		}
		if err := sign(out); err != nil {
			return nil, err
		}
		var wrote atomic.Bool // set on the transport's write goroutine, read here after Do returns
		out = out.WithContext(httptrace.WithClientTrace(out.Context(), &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) },
		}))
		resp, err := c.hc.Do(out)
		if err == nil {
			return resp, nil
		}
		errs = append(errs, fmt.Errorf("%s %s: %w", r.kind, r.base.Host, err))
		if wrote.Load() {
			errs = append(errs, ErrAfterWrite)
		}
		if ctx.Err() != nil || !canRetry(req, wrote.Load()) {
			break
		}
	}
	return nil, errors.Join(errs...)
}

// canRetry is the retry rule of §1: a failure before the request was written (dial, TLS, link gone) tries the next
// route at once; after it was written only a GET/HEAD or a request with an Idempotency-Key is tried again.
func canRetry(req *http.Request, wrote bool) bool {
	if !wrote {
		return true
	}
	return req.Method == http.MethodGet || req.Method == http.MethodHead || req.Header.Get("Idempotency-Key") != ""
}

// build makes the request sent over route r: the route's scheme and host, its base path in front of req's path.
func build(ctx context.Context, r route, req *http.Request, body []byte) (*http.Request, error) {
	u := *r.base
	u.Path = strings.TrimRight(r.base.Path, "/") + req.URL.Path
	u.RawPath = ""
	if req.URL.RawPath != "" {
		u.RawPath = strings.TrimRight(r.base.EscapedPath(), "/") + req.URL.RawPath
	}
	u.RawQuery, u.Fragment = req.URL.RawQuery, ""
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	out, err := http.NewRequestWithContext(ctx, req.Method, u.String(), rd)
	if err != nil {
		return nil, err
	}
	out.Header = req.Header.Clone()
	if out.Header == nil {
		out.Header = http.Header{}
	}
	return out, nil
}

// readBody reads req's body once, so it can be signed and sent again on another route. Nil for no body.
func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	defer req.Body.Close()
	b, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, nil
	}
	return b, nil
}
