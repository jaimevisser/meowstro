package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Forwarding (mesh slice F2, docs/design/mesh-one-workspace.md §4, docs/api.md "Forwarded writes"). A write of the
// agent class that another node owns is not refused on the entry node: it is wrapped in an envelope and sent to
// the owner's POST /mesh/forward, signed v2. The owner checks the envelope, maps the caller to its own auth
// context, resolves ownership itself and runs its normal handler; its answer, whatever it is, comes back inside a
// 200 envelope and the entry node writes it to the client unchanged. Each (entry node, id) runs at most once.

// forwardEnvelope is the body of POST /mesh/forward.
type forwardEnvelope struct {
	// ID is the idempotency key: the client's Idempotency-Key, else made by the entry node. Also sent as the
	// Idempotency-Key header (the two must match).
	ID     string           `json:"id"`
	Caller forwardCaller    `json:"caller"`
	Req    forwardedRequest `json:"request"`
	// Attachments are the attachment ids the body refers to ([] until slice F3 fetches them for the owner).
	Attachments []string `json:"attachments"`
	// OwnerEpoch is the entry node's view of the owning agent's epoch (0 when it has none).
	OwnerEpoch int `json:"owner_epoch"`
}

// forwardCaller is who the entry node authenticated.
type forwardCaller struct {
	// Kind is the credential at the entry node: local, oidc or pairing (anything else is refused).
	Kind string `json:"kind"`
	// Subject is the OIDC subject ("" otherwise).
	Subject string `json:"subject"`
	// EntryNode must be the node that signed the forward.
	EntryNode string `json:"entry_node"`
}

// forwardedRequest is the client's original request.
type forwardedRequest struct {
	Method string `json:"method"`
	// Path is the clean request path (/api/v1/...), without the query.
	Path  string `json:"path"`
	Query string `json:"query"`
	// Headers: only Content-Type, Accept and Accept-Language are passed on.
	Headers map[string]string `json:"headers"`
	// Body is the request body, base64 (standard encoding), at most 6 MiB decoded (the envelope stays under the
	// 8 MiB cap of a signed body).
	Body string `json:"body"`
}

// forwardResponse is the owner's answer to POST /mesh/forward: the forwarded request's status, headers and body
// (base64). Replayed: the answer is the stored one of an earlier request with the same key; its headers and body are
// empty when the answer was over 64 KiB or is older than 24 h.
type forwardResponse struct {
	Body     string            `json:"body"`
	Headers  map[string]string `json:"headers"`
	Replayed bool              `json:"replayed"`
	Status   int               `json:"status"`
}

const (
	maxForwardBody = 6 << 20
	maxForwardResp = 8 << 20
	// replayedHeader marks an answer the owner replayed for a repeated Idempotency-Key.
	replayedHeader = "Meowstro-Replayed"
)

var (
	forwardHeaders = []string{"Content-Type", "Accept", "Accept-Language"}
	// idempotencyKeyRE: what an Idempotency-Key (and so an envelope id) may be. ULIDs and UUIDs fit.
	idempotencyKeyRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// notForwarded are agent-class writes that stay refused with 409 replica: the terminal they open lives in the
	// owner's memory and is attached through /ws/pty, which is forwarded from slice F4 on.
	notForwarded = map[string]string{
		"POST /api/v1/agents/{id}/terminal": "the terminal runs on the owner; attaching to it from another node comes with slice F4",
	}
)

// forwardable reports whether handle forwards a request its route's class resolved to another node: agent-class
// writes (slice F2) from a user (local token, OIDC) or a pairing-key caller, never a request that was itself
// forwarded here.
func forwardable(r *http.Request, pattern string, o Owner) bool {
	if o.Class != OwnerAgent || isRead(r) || notForwarded[pattern] != "" {
		return false
	}
	if _, fwd := auth.ForwardedOf(r.Context()); fwd {
		return false
	}
	switch auth.KindOf(r.Context()) {
	case auth.KindLocal, auth.KindOIDC, auth.KindPairing:
		return true
	}
	return false
}

// forward sends r to its owner (rep names it) and writes the owner's answer. A not_owner answer (the cat moved, or
// this replica is stale) makes it pull from the node named there once and try that node once; if that fails too,
// the client gets 409 replica with the owner the last answer named.
func (s *Server) forward(w http.ResponseWriter, r *http.Request, rep *core.ReplicaError) error {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		key = store.NewID()
	} else if !idempotencyKeyRE.MatchString(key) {
		return errors.Join(core.ErrBadRequest, errors.New("Idempotency-Key: 1 to 64 letters, digits, '-' or '_'"))
	}
	var body []byte
	if r.Body != nil {
		b, err := io.ReadAll(io.LimitReader(r.Body, maxForwardBody+1))
		if err != nil {
			return errors.Join(core.ErrBadRequest, err)
		}
		if len(b) > maxForwardBody {
			return errors.Join(core.ErrTooLarge, fmt.Errorf("a forwarded request body is at most %d MiB", maxForwardBody>>20))
		}
		body = b
	}
	env := forwardEnvelope{
		ID:          key,
		Caller:      forwardCaller{Kind: string(auth.KindOf(r.Context())), Subject: auth.SubjectOf(r.Context()), EntryNode: s.M.NodeID},
		Req:         forwardedRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Headers: map[string]string{}, Body: base64.StdEncoding.EncodeToString(body)},
		Attachments: []string{},
	}
	for _, h := range forwardHeaders {
		if v := r.Header.Get(h); v != "" {
			env.Req.Headers[h] = v
		}
	}
	o := routeIO[r.Pattern].Owner
	if _, _, epoch, err := s.M.OwnerOf(r.Context(), o.Kind, r.PathValue(o.param())); err == nil {
		env.OwnerEpoch = epoch
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	owner := rep
	for attempt := 0; ; attempt++ {
		moved, err := s.forwardOnce(w, r.Context(), owner.OwnerID, key, raw)
		if err != nil || moved == nil {
			return err
		}
		// not_owner: the node we asked says another one owns it now
		if attempt == 1 || moved.OwnerID == "" || moved.OwnerID == s.M.NodeID || moved.OwnerID == owner.OwnerID {
			return &core.ReplicaError{OwnerID: moved.OwnerID, OwnerName: moved.OwnerName,
				Msg: fmt.Sprintf("this cat moved: %s says it runs on %s now, and forwarding there did not settle it", owner.OwnerName, moved.OwnerName)}
		}
		s.M.SyncPeerNow(r.Context(), moved.OwnerID) // pull the new owner's rows once before asking it
		owner = moved
	}
}

// forwardOnce makes one forward call to owner. It writes the answer to w and returns nil, nil; or returns the node a
// not_owner answer names (nothing written); or an error for handle to write (a *ReplicaError when the owner could
// not be reached).
func (s *Server) forwardOnce(w http.ResponseWriter, ctx context.Context, owner, key string, env []byte) (*core.ReplicaError, error) {
	resp, err := s.M.ForwardCall(ctx, owner, key, env)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxForwardResp*2))
	if err != nil {
		return nil, &core.ReplicaError{OwnerID: owner, Offline: true, Reason: "timeout",
			Msg: "the owner's answer broke off: the change may have been applied; Retry (with the same Idempotency-Key) is safe"}
	}
	if resp.StatusCode == http.StatusOK {
		var out forwardResponse
		data, derr := []byte(nil), json.Unmarshal(b, &out)
		if derr == nil {
			data, derr = base64.StdEncoding.DecodeString(out.Body)
		}
		if derr != nil || out.Status < 200 || out.Status > 599 { // no 1xx: an owner cannot switch protocols on the client
			return nil, fmt.Errorf("forward to %s: a malformed answer", owner)
		}
		if ct := out.Headers["Content-Type"]; ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		if out.Replayed {
			w.Header().Set(replayedHeader, "1")
		}
		w.WriteHeader(out.Status)
		w.Write(data)
		return nil, nil
	}
	if resp.StatusCode == http.StatusConflict {
		var no replicaErrorResponse
		if json.Unmarshal(b, &no) == nil && no.Error.Code == "not_owner" {
			return &core.ReplicaError{OwnerID: no.Error.OwnerNode, OwnerName: no.Error.OwnerName}, nil
		}
	}
	// the owner's forward route refused the envelope itself (403, 409 conflict on a reused key, 413, ...): pass it on
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	w.Write(b)
	return nil, nil
}

// forwardState links a forwarded request's handle wrapper to the /mesh/forward handler that runs it.
type forwardState struct {
	notOwner *core.ReplicaError // the wrapper found another owner: nothing ran
	epoch    int                // the owning agent's epoch here, with notOwner
	refused  string             // the wrapper refused the route (not a forwarded class)
}

type forwardStateKey struct{}

// forwardedCheck is what handle does for a request that arrived through /mesh/forward, before its handler: only an
// agent-class write of a forwardable route may run, and only when this node owns it (it is never forwarded again).
// It returns false when the request must not run; the /mesh/forward handler answers then.
func (s *Server) forwardedCheck(r *http.Request, pattern string, o Owner) bool {
	st, _ := r.Context().Value(forwardStateKey{}).(*forwardState)
	if st == nil {
		return false // ForwardedOf without the handler's state: refuse, whatever built it
	}
	if o.Class != OwnerAgent || isRead(r) || notForwarded[pattern] != "" {
		st.refused = pattern
		return false
	}
	var rep *core.ReplicaError
	if err := s.requireOwner(r, o); errors.As(err, &rep) {
		st.notOwner = rep
		_, _, st.epoch, _ = s.M.OwnerOf(r.Context(), o.Kind, r.PathValue(o.param()))
		return false
	} else if err != nil {
		st.refused = err.Error()
		return false
	}
	return true
}

// meshForward is POST /mesh/forward: run a write another node forwarded (see the top of this file).
func (s *Server) meshForward(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	from := auth.PeerOf(ctx)
	if from == "" || auth.KindOf(ctx) != auth.KindPeer {
		return core.ErrForbidden
	}
	if auth.SigVersionOf(ctx) < 2 {
		return errors.Join(core.ErrForbidden, errors.New("a forwarded write must be signed v2"))
	}
	var env forwardEnvelope
	if err := bind(r, &env); err != nil {
		return err
	}
	if !idempotencyKeyRE.MatchString(env.ID) || r.Header.Get("Idempotency-Key") != env.ID {
		return errors.Join(core.ErrBadRequest, errors.New("the envelope id must be a valid Idempotency-Key and match the header"))
	}
	if env.Caller.EntryNode != from {
		return errors.Join(core.ErrForbidden, errors.New("the caller's entry node is not the signer"))
	}
	fctx, err := auth.ForwardedContext(ctx, auth.Forwarded{From: from, CallerKind: auth.Kind(env.Caller.Kind), Subject: env.Caller.Subject})
	if err != nil {
		return errors.Join(core.ErrForbidden, err)
	}
	inner, body, err := forwardedHTTPRequest(fctx, env.Req)
	if err != nil {
		return err
	}
	if _, pattern := s.mux.Handler(inner); pattern == "" {
		return errors.Join(store.ErrNotFound, errors.New("no such route"))
	} else if o := routeIO[pattern].Owner; o.Class != OwnerAgent || notForwarded[pattern] != "" {
		return errors.Join(core.ErrForbidden, fmt.Errorf("%s is not forwarded (only writes of agent-owned things are)", pattern))
	}
	inner.RemoteAddr, inner.Host = r.RemoteAddr, r.Host

	sum := sha256.Sum256(body)
	rec := store.ForwardRequest{FromNode: from, ID: env.ID, CallerKind: env.Caller.Kind, CallerSubject: auth.SubjectOf(fctx),
		Method: inner.Method, Path: inner.URL.RequestURI(), BodySHA256: hex.EncodeToString(sum[:])}
	stored, fresh, err := s.M.BeginForward(ctx, rec)
	if err != nil {
		return err
	}
	if !fresh {
		return s.replayForward(w, stored, rec)
	}

	st := &forwardState{}
	inner = inner.WithContext(context.WithValue(inner.Context(), forwardStateKey{}, st))
	out := newCapture()
	s.mux.ServeHTTP(out, inner)
	switch {
	case st.notOwner != nil:
		s.M.AbandonForward(ctx, from, env.ID)
		return writeStatusJSON(w, http.StatusConflict, replicaErrorResponse{Error: replicaError{Code: "not_owner",
			Message: "this node does not own it (it moved, or the entry node's replica is stale)", OwnerNode: st.notOwner.OwnerID,
			OwnerName: st.notOwner.OwnerName, Epoch: st.epoch}})
	case st.refused != "":
		s.M.AbandonForward(ctx, from, env.ID)
		return errors.Join(core.ErrForbidden, fmt.Errorf("not forwarded: %s", st.refused))
	}
	status, ct, data := out.result()
	if out.over {
		// the write ran but its answer does not fit an envelope: say so rather than truncate it
		status, ct = http.StatusRequestEntityTooLarge, "application/json"
		data, _ = json.Marshal(errorResponse{Error: errorDetail{Code: "too_large", Message: "the change was applied, but its answer is too large to forward"}})
	}
	if err := s.M.FinishForward(ctx, rec, status, ct, data); err != nil {
		return err
	}
	if status < 300 {
		s.M.NudgePeer(from) // the entry node pulls the rows this write changed now, not at its next poll
	}
	hdr := map[string]string{}
	if ct != "" {
		hdr["Content-Type"] = ct
	}
	return writeJSON(w, forwardResponse{Status: status, Headers: hdr, Body: base64.StdEncoding.EncodeToString(data)})
}

// replayForward answers a repeated (from_node, id): the stored answer for the same request, 409 otherwise.
func (s *Server) replayForward(w http.ResponseWriter, stored, now store.ForwardRequest) error {
	if stored.Method != now.Method || stored.Path != now.Path || stored.BodySHA256 != now.BodySHA256 ||
		stored.CallerKind != now.CallerKind || stored.CallerSubject != now.CallerSubject {
		return errors.Join(core.ErrConflict, errors.New("this Idempotency-Key was used for a different request"))
	}
	if stored.Status == 0 {
		return errors.Join(core.ErrConflict, errors.New("the first request with this Idempotency-Key has not finished, or was cut off by a restart: its outcome is unknown"))
	}
	out := forwardResponse{Status: stored.Status, Headers: map[string]string{}, Replayed: true}
	if stored.Response != nil && store.Now()-stored.CreatedAt < core.ForwardKeepResponse.Milliseconds() {
		out.Body = base64.StdEncoding.EncodeToString(stored.Response)
		if stored.ContentType != "" {
			out.Headers["Content-Type"] = stored.ContentType
		}
	}
	return writeJSON(w, out)
}

// forwardedHTTPRequest builds the request an envelope describes, treating every field as untrusted: a write method,
// a clean /api/v1 path outside /mesh/, a valid query, the allowlisted headers and a bounded body.
func forwardedHTTPRequest(ctx context.Context, fr forwardedRequest) (*http.Request, []byte, error) {
	bad := func(msg string) (*http.Request, []byte, error) {
		return nil, nil, errors.Join(core.ErrBadRequest, errors.New("forwarded request: "+msg))
	}
	switch fr.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, nil, errors.Join(core.ErrForbidden, errors.New("only writes are forwarded"))
	}
	p := fr.Path
	if !strings.HasPrefix(p, "/api/v1/") || path.Clean(p) != p || strings.ContainsAny(p, "?#%\\") || strings.Contains(p, "//") {
		return bad("the path must be a clean /api/v1/ path")
	}
	if strings.HasPrefix(p, "/api/v1/mesh/") || p == "/api/v1/mesh" {
		return nil, nil, errors.Join(core.ErrForbidden, errors.New("peer routes are never forwarded"))
	}
	if _, err := url.ParseQuery(fr.Query); err != nil || strings.ContainsAny(fr.Query, "#") {
		return bad("bad query")
	}
	body, err := base64.StdEncoding.DecodeString(fr.Body)
	if err != nil {
		return bad("the body is not base64")
	}
	if len(body) > maxForwardBody {
		return nil, nil, errors.Join(core.ErrTooLarge, errors.New("forwarded request body too large"))
	}
	u := &url.URL{Path: p, RawQuery: fr.Query}
	req, err := http.NewRequestWithContext(ctx, fr.Method, u.RequestURI(), bytes.NewReader(body))
	if err != nil {
		return bad(err.Error())
	}
	for _, h := range forwardHeaders {
		if v, ok := fr.Headers[h]; ok && !strings.ContainsAny(v, "\r\n") {
			req.Header.Set(h, v)
		}
	}
	return req, body, nil
}

// capture records a forwarded request's answer in memory, up to maxForwardResp.
type capture struct {
	h      http.Header
	status int
	buf    bytes.Buffer
	over   bool
}

func newCapture() *capture { return &capture{h: http.Header{}} }

func (c *capture) Header() http.Header { return c.h }

func (c *capture) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

func (c *capture) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if c.buf.Len()+len(b) > maxForwardResp {
		c.over = true
		return len(b), nil
	}
	return c.buf.Write(b)
}

func (c *capture) result() (status int, contentType string, body []byte) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.status, c.h.Get("Content-Type"), c.buf.Bytes()
}
