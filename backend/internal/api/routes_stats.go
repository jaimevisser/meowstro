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
	Days        int              `json:"days"`
	Tools       []store.ToolStat `json:"tools"`
	NeverCalled []string         `json:"never_called"`
}

// toolStatsCache keeps one answer per window for toolStatsTTL.
type toolStatsCache struct {
	mu sync.Mutex
	m  map[int]toolStatsCached
}

type toolStatsCached struct {
	at  time.Time
	out toolStatsResponse
}

func (c *toolStatsCache) get(days int) (toolStatsResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[days]
	if !ok || time.Since(e.at) > toolStatsTTL {
		return toolStatsResponse{}, false
	}
	return e.out, true
}

func (c *toolStatsCache) put(days int, out toolStatsResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[int]toolStatsCached{}
	}
	c.m[days] = toolStatsCached{at: time.Now(), out: out}
}

func (s *Server) statsRoutes(p string) {
	s.handle("GET "+p+"/stats/tools", func(w http.ResponseWriter, r *http.Request) error {
		days := 30
		if v := r.URL.Query().Get("days"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 365 {
				return fmt.Errorf("%w: days must be an integer between 1 and 365", core.ErrBadRequest)
			}
			days = n
		}
		if out, ok := s.toolStats.get(days); ok {
			return writeJSON(w, out)
		}
		since := store.Now() - int64(days)*24*int64(time.Hour/time.Millisecond)
		tools, err := s.M.DB.ToolStats(r.Context(), since)
		if err != nil {
			return err
		}
		called := map[string]bool{}
		for _, t := range tools {
			called[t.Name] = true
		}
		out := toolStatsResponse{Days: days, Tools: tools, NeverCalled: []string{}}
		seen := map[string]bool{}
		for _, kind := range []string{"agent", "purrvisor"} {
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
		s.toolStats.put(days, out)
		return writeJSON(w, out)
	})
}
