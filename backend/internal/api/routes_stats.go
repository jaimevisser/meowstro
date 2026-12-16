package api

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

const toolStatsTTL = 60 * time.Second

type toolStatsResponse struct {
	Days          int        `json:"days"`
	Kind          string     `json:"kind,omitempty"`
	Agent         string     `json:"agent,omitempty"`
	Sort          string     `json:"sort,omitempty"`
	Tools         []statTool `json:"tools"`
	Totals        toolTotals `json:"totals"`
	NeverCalled   []string   `json:"never_called"`
	EnabledUnused *[]string  `json:"enabled_unused,omitempty"`
}

// toolTotals sums the listed tools.
type toolTotals struct {
	Calls       int   `json:"calls"`
	InputBytes  int64 `json:"input_bytes"`
	ResultBytes int64 `json:"result_bytes"`
}

// statTool is a store.ToolStat, plus whether the filtered cat has the toy on (only known with agent=).
type statTool struct {
	store.ToolStat
	Enabled *bool `json:"enabled,omitempty"`
}

type toolStatsKey struct {
	days        int
	kind, agent string
	sort        string
}

// toolStatsCache keeps one answer per filter set for toolStatsTTL.
type toolStatsCache struct {
	mu sync.Mutex
	m  map[toolStatsKey]toolStatsCached
}

type toolStatsCached struct {
	at  time.Time
	out toolStatsResponse
}

func (c *toolStatsCache) get(k toolStatsKey) (toolStatsResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok || time.Since(e.at) > toolStatsTTL {
		return toolStatsResponse{}, false
	}
	return e.out, true
}

func (c *toolStatsCache) put(k toolStatsKey, out toolStatsResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[toolStatsKey]toolStatsCached{}
	}
	c.m[k] = toolStatsCached{at: time.Now(), out: out}
}

func (s *Server) statsRoutes(p string) {
	s.handle("GET "+p+"/stats/tools", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		days := 30
		if v := q.Get("days"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 365 {
				return fmt.Errorf("%w: days must be an integer between 1 and 365", core.ErrBadRequest)
			}
			days = n
		}
		// the API says "kitten"; the stored agent kind is "agent"
		storeKind := ""
		switch q.Get("kind") {
		case "":
		case "purrvisor":
			storeKind = "purrvisor"
		case "kitten":
			storeKind = "agent"
		default:
			return fmt.Errorf("%w: kind must be purrvisor or kitten", core.ErrBadRequest)
		}
		sortBy := "calls"
		switch q.Get("sort") {
		case "", "calls":
		case "result_bytes", "input_bytes":
			sortBy = q.Get("sort")
		default:
			return fmt.Errorf("%w: sort must be calls, result_bytes or input_bytes", core.ErrBadRequest)
		}
		key := toolStatsKey{days: days, kind: q.Get("kind"), agent: q.Get("agent"), sort: q.Get("sort")}
		if out, ok := s.toolStats.get(key); ok {
			return writeJSON(w, out)
		}

		ctx := r.Context()
		var agent *store.Agent
		profile := storeKind // which kind's MCP tool list never_called is computed against; "" = both
		if key.agent != "" {
			a, err := s.M.DB.GetAgent(ctx, key.agent)
			if err != nil {
				return err
			}
			agent = &a
			profile = a.Kind
		}
		since := store.Now() - int64(days)*24*int64(time.Hour/time.Millisecond)
		tools, err := s.M.DB.ToolStats(ctx, since, store.ToolStatsFilter{AgentID: key.agent, Kind: storeKind})
		if err != nil {
			return err
		}
		out := toolStatsResponse{Days: days, Kind: key.kind, Agent: key.agent, Sort: key.sort, Tools: []statTool{}, NeverCalled: []string{}}

		// provider tool name -> native toy id, e.g. "Bash" -> "builtin_shell"
		nativeByID := map[string]core.NativeToy{}
		providerToy := map[string]string{}
		for _, n := range core.NativeToys {
			nativeByID[n.ID] = n
			for _, name := range append(append([]string{}, n.Claude...), n.Copilot...) {
				providerToy[name] = n.ID
			}
		}

		var state map[string]bool
		if agent != nil {
			state = s.MCP.ToyState(ctx, *agent)
		}
		called := map[string]bool{}
		for _, t := range tools {
			called[t.Name] = true
			st := statTool{ToolStat: t}
			if state != nil {
				k := t.Name
				if id, ok := providerToy[k]; ok {
					k = id
				}
				if on, ok := state[k]; ok {
					st.Enabled = &on
				}
			}
			out.Tools = append(out.Tools, st)
			out.Totals.Calls += t.Calls
			out.Totals.InputBytes += t.TotalInputBytes
			out.Totals.ResultBytes += t.TotalResultBytes
		}
		sortTools(out.Tools, sortBy)

		seen := map[string]bool{}
		kinds := []string{"agent", "purrvisor"}
		if profile != "" {
			kinds = []string{profile}
		}
		for _, kind := range kinds {
			for _, t := range s.MCP.Tools(kind) {
				if t.Hidden || seen[t.Name] {
					continue
				}
				seen[t.Name] = true
				if !called[t.Name] {
					out.NeverCalled = append(out.NeverCalled, t.Name)
				}
			}
		}
		sort.Strings(out.NeverCalled)

		if state != nil {
			unused := []string{}
			for name, on := range state {
				if !on || core.LockedToys[name] || usedToy(name, called, nativeByID) {
					continue
				}
				unused = append(unused, name)
			}
			sort.Strings(unused)
			out.EnabledUnused = &unused
		}
		s.toolStats.put(key, out)
		return writeJSON(w, out)
	})
}

// sortTools ranks tools by calls, or by total result or input bytes; ties go by name.
func sortTools(tools []statTool, by string) {
	value := func(t statTool) int64 {
		switch by {
		case "result_bytes":
			return t.TotalResultBytes
		case "input_bytes":
			return t.TotalInputBytes
		}
		return int64(t.Calls)
	}
	sort.SliceStable(tools, func(i, j int) bool {
		if vi, vj := value(tools[i]), value(tools[j]); vi != vj {
			return vi > vj
		}
		return tools[i].Name < tools[j].Name
	})
}

// usedToy reports whether a toy was called in the window; a native toy counts through its provider tool names.
func usedToy(toy string, called map[string]bool, nativeByID map[string]core.NativeToy) bool {
	n, native := nativeByID[toy]
	if !native {
		return called[toy]
	}
	for _, name := range append(append([]string{}, n.Claude...), n.Copilot...) {
		if called[name] {
			return true
		}
	}
	return false
}
