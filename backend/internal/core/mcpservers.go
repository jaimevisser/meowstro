package core

import (
	"context"
	"encoding/json"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// MaskedValue replaces secret env/header values in API output; sending it back keeps the stored value.
const MaskedValue = "********"

var mcpNameRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// McpServerView is a registry entry as the API shows it.
type McpServerView struct {
	store.McpServer
	UsedBy int `json:"used_by"`
}

func maskMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k := range m {
		out[k] = MaskedValue
	}
	return out
}

// ListMcpServers returns the registry, secrets masked unless reveal.
func (m *Manager) ListMcpServers(ctx context.Context, reveal bool) ([]McpServerView, error) {
	all, err := m.DB.ListMcpServers(ctx)
	if err != nil {
		return nil, err
	}
	used := m.mcpUsage(ctx)
	out := make([]McpServerView, 0, len(all))
	for _, s := range all {
		out = append(out, m.mcpView(s, used[s.Name], reveal))
	}
	return out, nil
}

func (m *Manager) mcpView(s store.McpServer, used int, reveal bool) McpServerView {
	if !reveal {
		s.Env, s.Headers = maskMap(s.Env), maskMap(s.Headers)
	}
	return McpServerView{s, used}
}

func (m *Manager) GetMcpServer(ctx context.Context, name string, reveal bool) (McpServerView, error) {
	s, err := m.DB.GetMcpServer(ctx, name)
	if err != nil {
		return McpServerView{}, err
	}
	return m.mcpView(s, m.mcpUsage(ctx)[name], reveal), nil
}

// PutMcpServer validates and stores a registry entry; masked values keep what is stored.
func (m *Manager) PutMcpServer(ctx context.Context, s store.McpServer) (McpServerView, error) {
	if !mcpNameRe.MatchString(s.Name) || s.Name == "meowstro" {
		return McpServerView{}, badf("name must be 1-32 chars of a-z, 0-9, _ or - and not \"meowstro\"")
	}
	s.Command, s.URL = strings.TrimSpace(s.Command), strings.TrimSpace(s.URL)
	switch s.Type {
	case "stdio":
		if s.Command == "" {
			return McpServerView{}, badf("a stdio server needs a command")
		}
		if s.URL != "" || len(s.Headers) > 0 {
			return McpServerView{}, badf("url and headers are for http servers")
		}
	case "http":
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return McpServerView{}, badf("an http server needs an http(s) url")
		}
		if s.Command != "" || len(s.Args) > 0 || len(s.Env) > 0 {
			return McpServerView{}, badf("command, args and env are for stdio servers")
		}
	default:
		return McpServerView{}, badf("type must be stdio or http")
	}
	if cur, err := m.DB.GetMcpServer(ctx, s.Name); err == nil {
		keep := func(in, old map[string]string) {
			for k, v := range in {
				if v == MaskedValue {
					if ov, ok := old[k]; ok {
						in[k] = ov
					} else {
						delete(in, k)
					}
				}
			}
		}
		keep(s.Env, cur.Env)
		keep(s.Headers, cur.Headers)
	} else {
		for _, mp := range []map[string]string{s.Env, s.Headers} {
			for k, v := range mp {
				if v == MaskedValue {
					delete(mp, k)
				}
			}
		}
	}
	if s.Args == nil {
		s.Args = []string{}
	}
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	if s.Headers == nil {
		s.Headers = map[string]string{}
	}
	if err := m.DB.PutMcpServer(ctx, s); err != nil {
		return McpServerView{}, err
	}
	m.Bus.Publish("mcp_servers.changed", "", "", events.MCPServersChanged{Name: s.Name})
	return m.GetMcpServer(ctx, s.Name, false)
}

// DeleteMcpServer removes the entry and its name from every agent's and project's settings.
func (m *Manager) DeleteMcpServer(ctx context.Context, name string) error {
	if err := m.DB.DeleteMcpServer(ctx, name); err != nil {
		return err
	}
	strip := func(raw json.RawMessage) (json.RawMessage, bool) {
		names := mcpNames(raw)
		if names == nil {
			return nil, false
		}
		var keep []string
		for _, n := range names {
			if n != name {
				keep = append(keep, n)
			}
		}
		if len(keep) == len(names) {
			return nil, false
		}
		var set map[string]any
		_ = json.Unmarshal(raw, &set)
		if keep == nil {
			keep = []string{}
		}
		set["mcp_servers"] = keep
		b, _ := json.Marshal(set)
		return b, true
	}
	agents, _ := m.DB.ListAgents(ctx, "", "", true)
	for _, a := range agents {
		if a.Replica {
			continue // owned by another node: it cleans its own
		}
		if b, ok := strip(a.Settings); ok {
			if m.DB.UpdateAgent(ctx, a.ID, nil, nil, nil, b) == nil {
				if na, err := m.DB.GetAgent(ctx, a.ID); err == nil {
					m.Bus.Publish("agent.updated", na.ID, na.ProjectID, na)
				}
			}
		}
	}
	projects, _ := m.DB.ListProjects(ctx)
	for _, p := range projects {
		if b, ok := strip(p.Settings); ok {
			if m.DB.UpdateProject(ctx, p.ID, nil, nil, nil, b) == nil {
				if np, err := m.DB.GetProject(ctx, p.ID); err == nil {
					m.Bus.Publish("project.updated", "", np.ID, np)
				}
			}
		}
	}
	m.Bus.Publish("mcp_servers.changed", "", "", events.MCPServersChanged{Name: name, Deleted: true})
	return nil
}

// mcpNames reads settings.mcp_servers; nil = key absent (or not a list).
func mcpNames(settings json.RawMessage) []string {
	var s struct {
		M *[]string `json:"mcp_servers"`
	}
	if json.Unmarshal(settings, &s) != nil || s.M == nil {
		return nil
	}
	if len(*s.M) == 0 {
		return []string{}
	}
	return *s.M
}

func (m *Manager) mcpUsage(ctx context.Context) map[string]int {
	used := map[string]int{}
	agents, _ := m.DB.ListAgents(ctx, "", "", false)
	for _, a := range agents {
		for _, n := range m.AgentMcpNames(ctx, a) {
			used[n]++
		}
	}
	return used
}

// AgentMcpNames is the agent's effective list: its own settings.mcp_servers (even empty), else the union (in order,
// without duplicates) of its projects' lists: a.ProjectID and every id in a.ProjectIDs (a Purrvisor has several).
func (m *Manager) AgentMcpNames(ctx context.Context, a store.Agent) []string {
	if n := mcpNames(a.Settings); n != nil {
		return n
	}
	var out []string
	seen := map[string]bool{}
	pids := append([]string{}, a.ProjectIDs...)
	if a.ProjectID != "" {
		pids = append(pids, a.ProjectID)
	}
	done := map[string]bool{}
	for _, pid := range pids {
		if done[pid] {
			continue
		}
		done[pid] = true
		p, err := m.DB.GetProject(ctx, pid)
		if err != nil {
			continue
		}
		for _, n := range mcpNames(p.Settings) {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// ValidateMcpSettings rejects a settings object whose mcp_servers names are not in the registry.
func (m *Manager) ValidateMcpSettings(ctx context.Context, settings json.RawMessage) error {
	names := mcpNames(settings)
	if len(names) == 0 {
		return nil
	}
	all, _ := m.DB.ListMcpServers(ctx)
	known := map[string]bool{}
	var list []string
	for _, s := range all {
		known[s.Name] = true
		list = append(list, s.Name)
	}
	sort.Strings(list)
	var unknown []string
	for _, n := range names {
		if !known[n] {
			unknown = append(unknown, n)
		}
	}
	if len(unknown) > 0 {
		return badf("unknown MCP server(s): %s. Known: %s", strings.Join(unknown, ", "), strings.Join(list, ", "))
	}
	return nil
}

// agentMcpServers resolves the agent's servers for a turn; names missing on this node are skipped and returned.
func (m *Manager) agentMcpServers(ctx context.Context, a store.Agent) (out []provider.MCPServer, missing []string) {
	for _, n := range m.AgentMcpNames(ctx, a) {
		s, err := m.DB.GetMcpServer(ctx, n)
		if err != nil {
			missing = append(missing, n)
			continue
		}
		out = append(out, provider.MCPServer{Name: s.Name, Type: s.Type, Command: s.Command, Args: s.Args, Env: s.Env, URL: s.URL, Headers: s.Headers})
	}
	return
}
