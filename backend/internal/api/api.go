// Package api exposes the node over HTTP/JSON and WebSockets (docs/api.md).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/coder/websocket"
	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/mcp"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Server is the HTTP API.
type Server struct {
	M    *core.Manager
	Auth *auth.Authenticator
	MCP  *mcp.Server
	mux  *http.ServeMux

	toolStats toolStatsCache
	routeLog  []Route // every pattern handle registered, with its file (RoutesDoc)
}

// New builds the server and its routes.
func New(m *core.Manager, a *auth.Authenticator) *Server {
	s := &Server{M: m, Auth: a, MCP: mcp.New(m), mux: http.NewServeMux()}
	a.SetPeers(m.PeerVerifier())
	s.routes()
	return s
}

// Handler returns the full http.Handler (CORS + auth).
func (s *Server) Handler() http.Handler {
	api := s.Auth.Middleware(s.mux)
	root := http.NewServeMux()
	for _, r := range s.rootRoutes() {
		root.Handle(r.pattern, r.h)
	}
	root.Handle("/", api)
	return cors(root)
}

type rootRoute struct {
	pattern string
	h       http.Handler
}

// rootRoutes are served outside the node auth; each authenticates itself.
func (s *Server) rootRoutes() []rootRoute {
	return []rootRoute{
		{"/mcp/", s.MCP}, // authenticated by the per-agent token
		{"/cat/secrets", http.HandlerFunc(s.catSecrets)}, // authenticated by the per-cat secrets token
		{"GET /healthz", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })},
	}
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key")
		w.Header().Set("Access-Control-Expose-Headers", replayedHeader)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type handler func(w http.ResponseWriter, r *http.Request) error

// handle registers a route. Before the handler runs, the request's owner is resolved from the route's ownership
// class (routeIO Owner, requireOwner). An agent-class write another node owns is forwarded to it (forward.go, mesh
// slice F2); anything else another node owns is refused with 409 replica, and so is a forward whose owner cannot be
// reached (owner_offline). A request that arrived through /mesh/forward runs only when this node owns it.
func (s *Server) handle(pattern string, h handler) {
	_, file, _, _ := runtime.Caller(1)
	s.routeLog = append(s.routeLog, Route{Pattern: pattern, File: filepath.Base(file)})
	owner := routeIO[pattern].Owner // every route declares one (TestEveryRouteDeclaresOwnership)
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if observeIO != nil {
			observedWriters.Store(w, pattern)
			defer observedWriters.Delete(w)
		}
		if _, fwd := auth.ForwardedOf(r.Context()); fwd {
			if !s.forwardedCheck(r, pattern, owner) {
				return // the /mesh/forward handler that runs this request answers
			}
		} else if err := s.requireOwner(r, owner); err != nil {
			var rep *core.ReplicaError
			if errors.As(err, &rep) && forwardable(r, pattern, owner) {
				err = s.forward(w, r, rep)
			}
			if err != nil {
				writeErr(w, err)
			}
			return
		}
		if err := h(w, r); err != nil {
			writeErr(w, err)
		}
	})
}

func writeErr(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, "internal"
	var rep *core.ReplicaError
	if errors.As(err, &rep) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(replicaErrorResponse{Error: replicaError{Code: "replica", Message: rep.Error(), OwnerNode: rep.OwnerID, OwnerName: rep.OwnerName,
			OwnerOffline: rep.Offline, Reason: rep.Reason, Since: rep.Since}})
		return
	}
	switch {
	case errors.Is(err, core.ErrKeyChanged):
		status, code = http.StatusConflict, "key_changed"
	case errors.Is(err, store.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, core.ErrConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, localmodel.ErrPullBusy):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, localmodel.ErrNoPull):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, core.ErrImagesUnsupported):
		status, code = http.StatusBadRequest, "images_unsupported"
	case errors.Is(err, core.ErrBadRequest):
		status, code = http.StatusBadRequest, "bad_request"
	case errors.Is(err, core.ErrTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "too_large"
	case errors.Is(err, core.ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	}
	msg := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(err.Error(), core.ErrBadRequest.Error()+": "), core.ErrConflict.Error()+": "), core.ErrTooLarge.Error()+": "), core.ErrForbidden.Error()+": ")
	if status == http.StatusInternalServerError {
		slog.Error("api error", "err", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(errorResponse{Error: errorDetail{Code: code, Message: msg}})
}

func writeJSON(w http.ResponseWriter, v any) error {
	observeOut(w, v)
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}

func writeStatusJSON(w http.ResponseWriter, status int, v any) error {
	observeOut(w, v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func bind(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return core.ErrBadRequest
	}
	if observeIO != nil {
		observeIO(r.Pattern, "in", v)
	}
	return nil
}

func (s *Server) routes() {
	const p = "/api/v1"
	s.handle("GET "+p+"/info", func(w http.ResponseWriter, r *http.Request) error {
		n, err := s.M.DB.SelfNode(r.Context())
		if err != nil {
			return err
		}
		n.Capabilities, _ = json.Marshal(s.M.CapsNow())
		return writeJSON(w, infoResponse{Node: n, Version: s.M.Cfg.Version, Identity: s.M.IdentityDoc(), KeepingAwake: s.M.KeepingAwake(), PrimaryNodeID: s.M.PrimaryNode(r.Context())})
	})

	s.nodeRoutes(p)
	s.accountRoutes(p)
	s.projectRoutes(p)
	s.vaultRoutes(p)
	s.canvasRoutes(p)
	s.agentRoutes(p)
	s.assignmentRoutes(p)
	s.storageRoutes(p)
	s.boopRoutes(p)
	s.workRoutes(p)
	s.backlogRoutes(p)
	s.issueSyncRoutes(p)
	s.toyRoutes(p)
	s.mcpServerRoutes(p)
	s.adminRoutes(p)
	s.feedRoutes(p)
	s.knowledgeRoutes(p)
	s.statsRoutes(p)

	// websockets
	s.handle("GET /ws/events", s.wsEvents)
	s.handle("GET /ws/pty/{id}", s.wsPTY)
	s.handle("GET /ws/task/{id}", s.wsTask)
}

func (s *Server) addNode(w http.ResponseWriter, r *http.Request) error {
	var in addNodeRequest
	if err := bind(r, &in); err != nil {
		return err
	}
	if in.Key != "" { // the peer's pairing key (`meowstro pair`); "token" stays accepted for older clients
		in.Token = in.Key
	}
	url := strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if url == "" || !(strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")) {
		return errors.Join(core.ErrBadRequest, errors.New("url must start with http:// or https://"))
	}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", "/api/v1/info", nil)
	if in.Token != "" {
		req.Header.Set("Authorization", "Bearer "+in.Token)
	}
	resp, err := s.M.Mesh.DoPairing(r.Context(), url, req) // the probe: no node id yet, so by URL

	if err != nil {
		return errors.Join(core.ErrBadRequest, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errors.Join(core.ErrBadRequest, errors.New("the peer rejected the pairing key (run `meowstro pair` on it to see the current one)"))
	}
	if resp.StatusCode != 200 {
		return errors.Join(core.ErrBadRequest, errors.New("peer answered "+resp.Status))
	}
	var info struct {
		Node store.Node `json:"node"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return core.ErrBadRequest
	}
	n := info.Node
	n.IsSelf, n.URL, n.AuthToken, n.LastSeenAt = false, url, in.Token, store.Now()
	if n.ID == s.M.NodeID {
		return errors.Join(core.ErrBadRequest, errors.New("that is this node"))
	}
	// pairing by hand is the one way a removed node id is accepted again
	if err := s.M.ReacceptNode(r.Context(), n.ID); err != nil {
		return err
	}
	if err := s.M.RegisterWithPeer(r.Context(), n); errors.Is(err, core.ErrKeyChanged) {
		return err
	} else if err != nil {
		slog.Warn("node keys", "peer", n.Name, "err", err) // the poll loop retries
	}
	if err := s.M.AddNode(r.Context(), n); err != nil {
		return err
	}
	n, _ = s.M.DB.GetNode(r.Context(), n.ID)
	s.M.DecorateNode(r.Context(), &n)
	s.M.Bus.Publish("node.status", "", "", n)
	return writeJSON(w, n)
}

// ---------- websockets ----------

func (s *Server) wsEvents(w http.ResponseWriter, r *http.Request) error {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
	if err != nil {
		return nil
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context())
	ch, cancel := s.M.Bus.Subscribe()
	defer cancel()
	last := after
	send := func(e store.Event) error {
		if e.ID != 0 {
			if e.ID <= last {
				return nil
			}
			last = e.ID
		}
		b, _ := json.Marshal(e)
		return c.Write(ctx, websocket.MessageText, b)
	}
	if after > 0 {
		for {
			evs, err := s.M.DB.ListEvents(ctx, last, 500)
			if err != nil || len(evs) == 0 {
				break
			}
			for _, e := range evs {
				if send(e) != nil {
					return nil
				}
			}
		}
	}
	for {
		select {
		case e := <-ch:
			if send(e) != nil {
				return nil
			}
		case <-ctx.Done():
			return nil
		}
	}
}

func (s *Server) wsPTY(w http.ResponseWriter, r *http.Request) error {
	p := s.M.PTY(r.PathValue("id"))
	if p == nil {
		slog.Warn("pty ws: no such shell (exited or node restarted)", "pty", r.PathValue("id"))
		return store.ErrNotFound
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
	if err != nil {
		return nil
	}
	defer c.CloseNow()
	ctx := r.Context()
	backlog, out, unsub := p.Subscribe()
	defer unsub()
	mask := s.M.PTYOut(ctx, r.PathValue("id")) // the live output is masked with the vault values of its cat
	backlog = mask.Push(backlog)
	// Lifecycle and byte counts only: what is typed or printed (passwords!) is never logged.
	var inBytes, outBytes int64
	ptyID := r.PathValue("id")
	slog.Info("pty ws: connected", "pty", ptyID, "backlog_bytes", len(backlog))
	defer func() {
		slog.Info("pty ws: closed", "pty", ptyID, "bytes_in", atomic.LoadInt64(&inBytes), "bytes_out", atomic.LoadInt64(&outBytes))
	}()
	go func() { // client -> pty
		defer c.CloseNow()
		for {
			typ, b, err := c.Read(ctx)
			if err != nil {
				slog.Debug("pty ws: read ended", "pty", ptyID, "err", err)
				return
			}
			if typ == websocket.MessageText && strings.HasPrefix(string(b), `{"resize"`) {
				var rz struct{ Resize struct{ Rows, Cols uint16 } }
				if json.Unmarshal(b, &rz) == nil {
					slog.Debug("pty ws: resize", "pty", ptyID, "rows", rz.Resize.Rows, "cols", rz.Resize.Cols)
					p.Resize(rz.Resize.Rows, rz.Resize.Cols)
				}
				continue
			}
			atomic.AddInt64(&inBytes, int64(len(b)))
			if _, err := p.Write(b); err != nil {
				slog.Warn("pty ws: write to shell failed", "pty", ptyID, "err", err)
			}
		}
	}()
	if len(backlog) > 0 {
		atomic.AddInt64(&outBytes, int64(len(backlog)))
		if c.Write(ctx, websocket.MessageBinary, backlog) != nil {
			return nil
		}
	}
	for {
		select {
		case b, ok := <-out:
			if !ok {
				slog.Info("pty ws: shell ended, closing", "pty", ptyID)
				c.Close(websocket.StatusNormalClosure, "exited")
				return nil
			}
			if b = mask.Push(b); len(b) == 0 {
				continue // all of it is held back until it is decided
			}
			atomic.AddInt64(&outBytes, int64(len(b)))
			if c.Write(ctx, websocket.MessageBinary, b) != nil {
				return nil
			}
		case <-ctx.Done():
			return nil
		}
	}
}

// wsTask streams a task's output: live pty if running, otherwise the stored output.
func (s *Server) wsTask(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if s.M.PTY(id) != nil {
		return s.wsPTY(w, r)
	}
	if _, err := s.M.DB.GetTask(r.Context(), id); err != nil {
		return err
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
	if err != nil {
		return nil
	}
	defer c.CloseNow()
	out, _, _ := s.M.DB.TaskOutput(r.Context(), id, 0)
	c.Write(r.Context(), websocket.MessageBinary, out)
	c.Close(websocket.StatusNormalClosure, "exited")
	return nil
}

var _ = context.Background
