// Package mcp serves the per-agent "meowstro" MCP server (Streamable HTTP, JSON responses).
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Tool is one MCP tool.
type Tool struct {
	Name          string
	Description   string
	Schema        string // JSON schema of the arguments
	PurrvisorOnly bool
	Hidden        bool   // callable, but not advertised in tools/list (aliases)
	Area          string // registry area (docs/mcp-tools.md); set by allTools from toolAreas unless given
	Run           func(ctx context.Context, c *Call) (any, error)
}

// Call carries the context of one tool call.
type Call struct {
	M     *core.Manager
	Agent store.Agent
	Args  json.RawMessage
}

// Bind decodes the arguments.
func (c *Call) Bind(v any) error {
	if len(c.Args) == 0 || string(c.Args) == "null" {
		return nil
	}
	if err := json.Unmarshal(c.Args, v); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

// Server is the HTTP handler for /mcp/{token}.
type Server struct {
	M     *core.Manager
	tools []Tool
}

// New creates the server with all tools registered.
func New(m *core.Manager) *Server {
	s := &Server{M: m}
	s.tools = allTools()
	m.ToolsOn = s.toolsOn
	return s
}

// toolsOn is the set of toy names an agent can use: the tools toolsFor offers plus its enabled built-ins.
func (s *Server) toolsOn(ctx context.Context, a store.Agent) map[string]bool {
	out := map[string]bool{}
	for _, t := range s.toolsFor(ctx, a) {
		out[t.Name] = true
	}
	off := s.M.DisabledToys(ctx, a, core.NativeToyIDs())
	for _, id := range core.NativeToyIDs() {
		out[id] = !off[id]
	}
	return out
}

// Tools returns the tool definitions visible to an agent kind.
func (s *Server) Tools(kind string) []Tool {
	var out []Tool
	for _, t := range s.tools {
		if t.PurrvisorOnly && kind != "purrvisor" {
			continue
		}
		out = append(out, t)
	}
	return out
}

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.URL.Path, "/mcp/")
	agentID, ok := s.M.AgentForToken(token)
	if !ok {
		http.Error(w, "unknown token", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	trim := strings.TrimSpace(string(body))
	if strings.HasPrefix(trim, "[") { // batch
		var reqs []rpcReq
		if json.Unmarshal(body, &reqs) != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		var out []any
		for _, rq := range reqs {
			if res := s.handle(r.Context(), agentID, rq); res != nil {
				out = append(out, res)
			}
		}
		writeJSON(w, out)
		return
	}
	var req rpcReq
	if json.Unmarshal(body, &req) != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	res := s.handle(r.Context(), agentID, req)
	if res == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, res)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func rpcErr(id json.RawMessage, code int, msg string) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}}
}

func (s *Server) handle(ctx context.Context, agentID string, req rpcReq) map[string]any {
	if len(req.ID) == 0 { // notification
		return nil
	}
	ok := func(result any) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-03-26"
		}
		return ok(map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "meowstro", "version": s.M.Cfg.Version}})
	case "ping":
		return ok(map[string]any{})
	case "tools/list":
		a, err := s.M.DB.GetAgent(ctx, agentID)
		if err != nil {
			return rpcErr(req.ID, -32000, err.Error())
		}
		return ok(map[string]any{"tools": toolEntries(s.toolsFor(ctx, a))})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &p) != nil {
			return rpcErr(req.ID, -32602, "invalid params")
		}
		a, err := s.M.DB.GetAgent(ctx, agentID)
		if err != nil {
			return rpcErr(req.ID, -32000, err.Error())
		}
		for _, t := range s.toolsFor(ctx, a) {
			if t.Name != p.Name {
				continue
			}
			// outbound sink: the cat's vault values are masked in the args (before the tool stores or syncs
			// anything), in the result returned to the provider and in the mcp.call event
			sink := s.M.SinkFor(ctx, a)
			res, err := t.Run(ctx, &Call{M: s.M, Agent: a, Args: sink.JSON(p.Arguments)})
			s.M.Bus.Publish("mcp.call", a.ID, a.ProjectID, events.MCPCall{Tool: t.Name, Error: sink.Text(errString(err))})
			content := []map[string]any{{"type": "text", "text": sink.Text(render(res))}}
			if err != nil {
				content[0]["text"] = sink.Text(errorJSON(err))
			}
			// Messages that may reach the cat mid-turn (an answer to its question, a prompt from its supervisor)
			// ride along as separate text blocks after the result, never inside its JSON. approve is answered to
			// the provider's permission machinery, not the model: nothing rides on it.
			if t.Name != "approve" {
				for _, m := range s.M.TakeMidTurn(ctx, a.ID) {
					content = append(content, map[string]any{"type": "text", "text": m})
				}
			}
			if err != nil {
				return ok(map[string]any{"content": content, "isError": true})
			}
			return ok(map[string]any{"content": content})
		}
		return ok(map[string]any{"content": []map[string]any{{"type": "text", "text": `{"code":"forbidden","message":"unknown tool, not allowed for this agent kind, or turned off for you in the Toybox"}`}}, "isError": true})
	}
	return rpcErr(req.ID, -32601, "method not found: "+req.Method)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func errorJSON(err error) string {
	code := "error"
	switch {
	case isErr(err, store.ErrNotFound):
		code = "not_found"
	case isErr(err, core.ErrBadRequest):
		code = "bad_request"
	}
	msg := strings.TrimPrefix(err.Error(), core.ErrBadRequest.Error()+": ")
	b, _ := json.Marshal(map[string]string{"code": code, "message": msg})
	return string(b)
}

// toolEntries is the tools/list payload: hidden tools are left out.
func toolEntries(tools []Tool) []map[string]any {
	list := []map[string]any{}
	for _, t := range tools {
		if t.Hidden {
			continue
		}
		list = append(list, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": json.RawMessage(t.Schema)})
	}
	return list
}

func render(v any) string {
	switch x := v.(type) {
	case nil:
		return "ok"
	case string:
		return x
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// toolsFor returns the tools an agent may use: its kind's tools minus the toys turned off for it.
func (s *Server) toolsFor(ctx context.Context, a store.Agent) []Tool {
	names := []string{}
	for _, t := range s.tools {
		if t.Name != "post_to_feed" { // alias of post_purr, follows it below
			names = append(names, t.Name)
		}
	}
	names = append(names, core.NativeToyIDs()...)
	off := s.M.DisabledToys(ctx, a, names)
	if off["post_purr"] {
		off["post_to_feed"] = true // alias
	}
	var out []Tool
	hasLocal := s.M.HasLocalModel(ctx)
	for _, t := range s.Tools(a.Kind) {
		if t.Name == "local_llm" && !hasLocal {
			continue // offered only on a node that has a local model account
		}
		if !off[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// OfferableToys are the toy names an agent of this kind may be given: its Meowstro tools (not aliases or
// internal ones; local_llm only on a node with a local model) and the provider's native toys.
func (s *Server) OfferableToys(ctx context.Context, kind string) []string {
	hasLocal := s.M.HasLocalModel(ctx)
	out := []string{}
	for _, t := range s.Tools(kind) {
		if t.Hidden || t.Name == "approve" || (t.Name == "local_llm" && !hasLocal) {
			continue
		}
		out = append(out, t.Name)
	}
	return append(out, core.NativeToyIDs()...)
}

// ToyState maps each offerable toy of an agent to whether it is on for that agent (see core.DisabledToys).
func (s *Server) ToyState(ctx context.Context, a store.Agent) map[string]bool {
	names := s.OfferableToys(ctx, a.Kind)
	off := s.M.DisabledToys(ctx, a, names)
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = !off[n]
	}
	return out
}

// Toy describes one tool for the Toybox settings.
type Toy struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	Group         string `json:"group"`
	PurrvisorOnly bool   `json:"purrvisor_only"`
	Locked        bool   `json:"locked"`
	Builtin       bool   `json:"builtin,omitempty"`   // a provider's own tool, not a Meowstro MCP tool
	Providers     string `json:"providers,omitempty"` // which providers have it ("Claude · Copilot")
}

var toyGroups = map[string]string{
	"whoami": "Basics", "set_status": "Basics", "report_done": "Basics", "list_agents": "Basics", "project_info": "Basics", "peer_review_assignment": "Basics",
	"ask_user": "Talking", "send_message": "Talking", "find_cats": "Basics", "local_llm": "Basics", "post_purr": "Talking", "request_review": "Talking", "attach_file": "Talking", "screenshot": "Talking",
	"terminal_send": "Terminals", "terminal_read": "Terminals", "task_start": "Terminals", "task_list": "Terminals", "task_status": "Terminals", "task_output": "Terminals", "task_send_input": "Terminals", "task_stop": "Terminals", "task_wait": "Terminals",
	"checkpoint": "Git", "get_diff": "Git", "sync_upstream": "Git", "push_branch": "Git", "open_pr": "Git", "rebase_onto": "Git",
	"canvas_list": "Canvas", "canvas_add": "Canvas", "canvas_update": "Canvas", "canvas_remove": "Canvas", "canvas_link": "Canvas",
	"search": "Memory & time", "log_note": "Memory & time", "read_manual": "Memory & time", "create_boop": "Memory & time", "list_boops": "Memory & time", "delete_boop": "Memory & time", "list_secrets": "Basics",
}

// Catalog lists every toy (internal ones such as the permission prompt and the post_to_feed alias are hidden).
func (s *Server) Catalog() []Toy { return toyCatalog() }

var (
	catalogOnce sync.Once
	catalog     []Toy
)

func toyCatalog() []Toy {
	catalogOnce.Do(func() {
		for _, n := range core.NativeToys {
			var ps []string
			if len(n.Claude) > 0 {
				ps = append(ps, "Claude")
			}
			if len(n.Copilot) > 0 {
				ps = append(ps, "Copilot")
			}
			catalog = append(catalog, Toy{Name: n.ID, Description: n.Label + ": " + n.Description, Group: "Built-in", Builtin: true, Providers: strings.Join(ps, " · ")})
		}
		for _, t := range allTools() {
			if t.Name == "approve" || t.Name == "post_to_feed" {
				continue
			}
			g := toyGroups[t.Name]
			if g == "" {
				g = "Other"
				if t.PurrvisorOnly {
					g = "Supervising"
				}
			}
			catalog = append(catalog, Toy{Name: t.Name, Description: t.Description, Group: g, PurrvisorOnly: t.PurrvisorOnly, Locked: core.LockedToys[t.Name]})
		}
	})
	return catalog
}
