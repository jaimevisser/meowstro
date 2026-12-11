// Package api exposes the node over HTTP/JSON and WebSockets (docs/api.md).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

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
}

// New builds the server and its routes.
func New(m *core.Manager, a *auth.Authenticator) *Server {
	s := &Server{M: m, Auth: a, MCP: mcp.New(m), mux: http.NewServeMux()}
	s.routes()
	return s
}

// Handler returns the full http.Handler (CORS + auth).
func (s *Server) Handler() http.Handler {
	api := s.Auth.Middleware(s.mux)
	root := http.NewServeMux()
	root.Handle("/mcp/", s.MCP) // authenticated by the per-agent token
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	root.Handle("/", api)
	return cors(root)
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type handler func(w http.ResponseWriter, r *http.Request) error

func (s *Server) handle(pattern string, h handler) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			writeErr(w, err)
		}
	})
}

func writeErr(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, "internal"
	switch {
	case errors.Is(err, store.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, core.ErrBadRequest):
		status, code = http.StatusBadRequest, "bad_request"
	}
	msg := strings.TrimPrefix(err.Error(), core.ErrBadRequest.Error()+": ")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func writeJSON(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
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
	return nil
}

func (s *Server) routes() {
	const p = "/api/v1"
	s.handle("GET "+p+"/info", func(w http.ResponseWriter, r *http.Request) error {
		n, err := s.M.DB.SelfNode(r.Context())
		if err != nil {
			return err
		}
		n.Capabilities, _ = json.Marshal(s.M.Caps)
		return writeJSON(w, map[string]any{"node": n, "version": s.M.Cfg.Version})
	})

	// nodes
	s.handle("GET "+p+"/nodes", func(w http.ResponseWriter, r *http.Request) error {
		ns, err := s.M.DB.ListNodes(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, ns)
	})
	s.handle("POST "+p+"/nodes", s.addNode)
	s.handle("PATCH "+p+"/nodes/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Name string }
		if err := bind(r, &in); err != nil {
			return err
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return errors.Join(core.ErrBadRequest, errors.New("name required"))
		}
		id := r.PathValue("id")
		if err := s.M.DB.RenameNode(r.Context(), id, name); err != nil {
			return err
		}
		if id == s.M.NodeID {
			if err := s.M.DB.SetSetting(r.Context(), "node_name", name); err != nil {
				return err
			}
		}
		n, err := s.M.DB.GetNode(r.Context(), id)
		if err != nil {
			return err
		}
		s.M.Bus.Publish("node.status", "", "", n)
		return writeJSON(w, n)
	})
	s.handle("DELETE "+p+"/nodes/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DB.DeleteNode(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})

	// accounts
	s.handle("GET "+p+"/accounts", func(w http.ResponseWriter, r *http.Request) error {
		as, err := s.M.DB.ListAccounts(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, as)
	})
	s.handle("POST "+p+"/accounts", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			store.Account
			Token string `json:"token"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		a, err := s.M.NewAccount(r.Context(), in.Account, in.Token)
		if err != nil {
			return err
		}
		return writeJSON(w, a)
	})
	s.handle("PATCH "+p+"/accounts/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Label, Command *string }
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.DB.UpdateAccount(r.Context(), r.PathValue("id"), in.Label, in.Command); err != nil {
			return err
		}
		a, err := s.M.DB.GetAccount(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, a)
	})
	s.handle("DELETE "+p+"/accounts/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DB.DeleteAccount(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("POST "+p+"/accounts/{id}/login", func(w http.ResponseWriter, r *http.Request) error {
		acc, err := s.M.DB.GetAccount(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		env, err := s.M.AccountEnv(r.Context(), acc.ID, false)
		if err != nil {
			return err
		}
		home, _ := s.M.AccountHome(r.Context(), acc.ID)
		argv := []string{"sh"}
		if acc.Command != "" {
			argv = []string{acc.Command}
		}
		id, err := s.M.StartShell(env, home, argv...)
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]string{"ws": "/ws/pty/" + id, "id": id})
	})
	s.handle("POST "+p+"/accounts/{id}/status", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Status string }
		if err := bind(r, &in); err != nil {
			return err
		}
		if in.Status != "ready" && in.Status != "logged_out" && in.Status != "error" {
			return core.ErrBadRequest
		}
		home, err := s.M.AccountHome(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := s.M.DB.SetAccountNode(r.Context(), r.PathValue("id"), s.M.NodeID, home, in.Status); err != nil {
			return err
		}
		a, _ := s.M.DB.GetAccount(r.Context(), r.PathValue("id"))
		s.M.Bus.Publish("account.updated", "", "", nil)
		return writeJSON(w, a)
	})
	s.handle("GET "+p+"/providers", func(w http.ResponseWriter, r *http.Request) error {
		s.M.RefreshCapabilities()
		return writeJSON(w, s.M.Providers())
	})
	s.handle("PUT "+p+"/providers/{id}/defaults", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Kind        string `json:"kind"`
			Model       string `json:"model"`
			Effort      string `json:"effort"`
			ContextSize string `json:"context_size"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetDefaults(r.Context(), r.PathValue("id"), in.Kind, core.AgentDefaults{Model: in.Model, Effort: in.Effort, ContextSize: in.ContextSize}); err != nil {
			return err
		}
		return writeJSON(w, s.M.DefaultsFor(r.Context(), r.PathValue("id")))
	})
	s.handle("POST "+p+"/logins", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Provider  string `json:"provider"`
			Label     string `json:"label"`
			Method    string `json:"method"`
			AccountID string `json:"account_id"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		l, err := s.M.StartLogin(r.Context(), in.Provider, in.Label, in.Method, in.AccountID)
		if err != nil {
			return err
		}
		return writeJSON(w, l)
	})
	s.handle("GET "+p+"/logins/{id}", func(w http.ResponseWriter, r *http.Request) error {
		l, err := s.M.GetLogin(r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, l)
	})
	s.handle("POST "+p+"/logins/{id}/input", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Text string }
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.InputLogin(r.PathValue("id"), in.Text); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("DELETE "+p+"/logins/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.CancelLogin(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("GET "+p+"/usage", func(w http.ResponseWriter, r *http.Request) error {
		u, err := s.M.DB.ListUsage(r.Context())
		if err != nil {
			return err
		}
		for i := range u {
			u[i].Error = s.M.UsageError(u[i].AccountID)
		}
		return writeJSON(w, u)
	})

	// projects
	s.handle("GET "+p+"/projects", func(w http.ResponseWriter, r *http.Request) error {
		ps, err := s.M.DB.ListProjects(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, ps)
	})
	s.handle("POST "+p+"/projects", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name         string `json:"name"`
			UpstreamKind string `json:"upstream_kind"`
			UpstreamURL  string `json:"upstream_url"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		pr, err := s.M.CreateProject(r.Context(), in.Name, in.UpstreamKind, in.UpstreamURL)
		if err != nil {
			return err
		}
		return writeJSON(w, pr)
	})
	s.handle("GET "+p+"/projects/{id}", func(w http.ResponseWriter, r *http.Request) error {
		pr, err := s.M.DB.GetProject(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, pr)
	})
	s.handle("PATCH "+p+"/projects/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name          *string         `json:"name"`
			DefaultBranch *string         `json:"default_branch"`
			Context       *string         `json:"context"`
			Settings      json.RawMessage `json:"settings"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.DB.UpdateProject(r.Context(), r.PathValue("id"), in.Name, in.DefaultBranch, in.Context, in.Settings); err != nil {
			return err
		}
		pr, err := s.M.DB.GetProject(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		s.M.Bus.Publish("project.updated", "", pr.ID, pr)
		return writeJSON(w, pr)
	})
	s.handle("POST "+p+"/projects/{id}/sync", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.SyncProject(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("GET "+p+"/github/repos", func(w http.ResponseWriter, r *http.Request) error {
		rs, err := s.M.ListGitHubRepos(r.Context(), r.URL.Query().Get("q"))
		if err != nil {
			return err
		}
		return writeJSON(w, rs)
	})

	// canvas
	s.handle("GET "+p+"/projects/{id}/canvas", func(w http.ResponseWriter, r *http.Request) error {
		items, edges, err := s.M.DB.Canvas(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]any{"items": items, "edges": edges})
	})
	s.handle("POST "+p+"/projects/{id}/canvas/items", func(w http.ResponseWriter, r *http.Request) error {
		var it store.CanvasItem
		if err := bind(r, &it); err != nil {
			return err
		}
		it.ProjectID = r.PathValue("id")
		if _, err := s.M.DB.GetProject(r.Context(), it.ProjectID); err != nil {
			return err
		}
		if it.Type == "" {
			return core.ErrBadRequest
		}
		it, err := s.M.DB.CreateCanvasItem(r.Context(), it)
		if err != nil {
			return err
		}
		s.M.Bus.Publish("canvas.changed", "", it.ProjectID, map[string]string{"item_id": it.ID})
		return writeJSON(w, it)
	})
	s.handle("POST "+p+"/canvas/items/{id}/terminal", func(w http.ResponseWriter, r *http.Request) error {
		id, err := s.M.EnsureCanvasTerminal(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]string{"id": id, "ws": "/ws/pty/" + id})
	})
	s.handle("PATCH "+p+"/canvas/items/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			X, Y, W, H *float64
			Z          *int
			Data       json.RawMessage
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		id := r.PathValue("id")
		if err := s.M.DB.UpdateCanvasItem(r.Context(), id, in.X, in.Y, in.W, in.H, in.Z, in.Data); err != nil {
			return err
		}
		it, err := s.M.DB.GetCanvasItem(r.Context(), id)
		if err != nil {
			return err
		}
		s.M.Bus.Publish("canvas.changed", "", it.ProjectID, map[string]string{"item_id": it.ID})
		return writeJSON(w, it)
	})
	s.handle("DELETE "+p+"/canvas/items/{id}", func(w http.ResponseWriter, r *http.Request) error {
		pid, err := s.M.DB.ProjectOfCanvasItem(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := s.M.DB.DeleteCanvasItem(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		s.M.Bus.Publish("canvas.changed", "", pid, nil)
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("POST "+p+"/projects/{id}/canvas/edges", func(w http.ResponseWriter, r *http.Request) error {
		var e store.CanvasEdge
		if err := bind(r, &e); err != nil {
			return err
		}
		e.ProjectID = r.PathValue("id")
		e, err := s.M.DB.CreateCanvasEdge(r.Context(), e)
		if err != nil {
			return core.ErrBadRequest
		}
		s.M.Bus.Publish("canvas.changed", "", e.ProjectID, nil)
		return writeJSON(w, e)
	})
	s.handle("DELETE "+p+"/canvas/edges/{id}", func(w http.ResponseWriter, r *http.Request) error {
		pid, err := s.M.DB.ProjectOfCanvasEdge(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := s.M.DB.DeleteCanvasEdge(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		s.M.Bus.Publish("canvas.changed", "", pid, nil)
		return writeJSON(w, map[string]bool{"ok": true})
	})

	s.agentRoutes(p)
	s.storageRoutes(p)

	// boops: automations that activate a cat
	s.handle("GET "+p+"/boops", func(w http.ResponseWriter, r *http.Request) error {
		bs, err := s.M.DB.ListBoops(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, bs)
	})
	s.handle("POST "+p+"/boops", func(w http.ResponseWriter, r *http.Request) error {
		var in core.BoopSpec
		if err := bind(r, &in); err != nil {
			return err
		}
		b, err := s.M.CreateBoop(r.Context(), in)
		if err != nil {
			return err
		}
		return writeJSON(w, b)
	})
	s.handle("PATCH "+p+"/boops/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in core.BoopSpec
		if err := bind(r, &in); err != nil {
			return err
		}
		b, err := s.M.UpdateBoop(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, b)
	})
	s.handle("DELETE "+p+"/boops/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DB.DeleteBoop(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("POST "+p+"/boops/{id}/fire", func(w http.ResponseWriter, r *http.Request) error {
		b, err := s.M.FireBoop(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, b)
	})

	// toybox: which MCP tools agents get
	s.handle("GET "+p+"/toys", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, map[string]any{"toys": s.MCP.Catalog(), "defaults": s.M.ToyDefaults(r.Context())})
	})
	s.handle("PUT "+p+"/toys/defaults", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Kind     string   `json:"kind"`
			Disabled []string `json:"disabled"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetToyDefaults(r.Context(), in.Kind, in.Disabled); err != nil {
			return err
		}
		return writeJSON(w, s.M.ToyDefaults(r.Context()))
	})

	// feed, attachments, search, commands
	s.handle("GET "+p+"/feed", func(w http.ResponseWriter, r *http.Request) error {
		fs, err := s.M.DB.ListFeed(r.Context(), r.URL.Query().Get("state"))
		if err != nil {
			return err
		}
		// Hairballs (default) never include Purrs; ?kind=purr returns only the Purrs, newest 100.
		wantPurr := r.URL.Query().Get("kind") == "purr"
		out := []store.FeedItem{}
		for _, f := range fs {
			if (f.Kind == "purr") == wantPurr && len(out) < 100 {
				out = append(out, f)
			}
		}
		return writeJSON(w, out)
	})
	s.handle("POST "+p+"/feed/{id}/answer", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Answer string }
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.AnswerFeed(r.Context(), r.PathValue("id"), in.Answer); err != nil {
			return err
		}
		f, _ := s.M.DB.GetFeedItem(r.Context(), r.PathValue("id"))
		return writeJSON(w, f)
	})
	s.handle("POST "+p+"/feed/{id}/dismiss", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DismissFeed(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		f, _ := s.M.DB.GetFeedItem(r.Context(), r.PathValue("id"))
		return writeJSON(w, f)
	})
	s.handle("GET "+p+"/attachments/{id}", func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.M.DB.GetAttachment(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", a.Mime)
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		_, err = w.Write(a.Data)
		return err
	})
	s.handle("POST "+p+"/attachments", func(w http.ResponseWriter, r *http.Request) error {
		b, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
		if err != nil || len(b) == 0 {
			return core.ErrBadRequest
		}
		mime := r.Header.Get("Content-Type")
		if mime == "" {
			mime = http.DetectContentType(b)
		}
		id, err := s.M.DB.PutAttachment(r.Context(), mime, b)
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]string{"id": id})
	})
	s.handle("GET "+p+"/search", func(w http.ResponseWriter, r *http.Request) error {
		hs, err := s.M.DB.Search(r.Context(), r.URL.Query().Get("q"), 30)
		if err != nil {
			return err
		}
		return writeJSON(w, hs)
	})
	s.handle("GET "+p+"/commands", func(w http.ResponseWriter, r *http.Request) error {
		kind := "agent"
		if id := r.URL.Query().Get("agent"); id != "" {
			if a, err := s.M.DB.GetAgent(r.Context(), id); err == nil {
				kind = a.Kind
			}
		}
		return writeJSON(w, core.Commands(kind))
	})

	// websockets
	s.handle("GET /ws/events", s.wsEvents)
	s.handle("GET /ws/pty/{id}", s.wsPTY)
	s.handle("GET /ws/task/{id}", s.wsTask)
}

func (s *Server) addNode(w http.ResponseWriter, r *http.Request) error {
	var in struct{ URL, Token string }
	if err := bind(r, &in); err != nil {
		return err
	}
	url := strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if url == "" {
		return core.ErrBadRequest
	}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", url+"/api/v1/info", nil)
	if in.Token != "" {
		req.Header.Set("Authorization", "Bearer "+in.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.Join(core.ErrBadRequest, err)
	}
	defer resp.Body.Close()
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
	if err := s.M.DB.UpsertNode(r.Context(), n); err != nil {
		return err
	}
	n, _ = s.M.DB.GetNode(r.Context(), n.ID)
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
	go func() { // client -> pty
		defer c.CloseNow()
		for {
			typ, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText && strings.HasPrefix(string(b), `{"resize"`) {
				var rz struct{ Resize struct{ Rows, Cols uint16 } }
				if json.Unmarshal(b, &rz) == nil {
					p.Resize(rz.Resize.Rows, rz.Resize.Cols)
				}
				continue
			}
			p.Write(b)
		}
	}()
	if len(backlog) > 0 {
		if c.Write(ctx, websocket.MessageBinary, backlog) != nil {
			return nil
		}
	}
	for {
		select {
		case b, ok := <-out:
			if !ok {
				c.Close(websocket.StatusNormalClosure, "exited")
				return nil
			}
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
