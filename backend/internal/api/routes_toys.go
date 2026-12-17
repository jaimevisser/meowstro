package api

import (
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func (s *Server) toyRoutes(p string) {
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
}

func (s *Server) mcpServerRoutes(p string) {
	s.handle("GET "+p+"/mcp-servers", func(w http.ResponseWriter, r *http.Request) error {
		l, err := s.M.ListMcpServers(r.Context(), false)
		if err != nil {
			return err
		}
		return writeJSON(w, l)
	})
	s.handle("GET "+p+"/mcp-servers/{name}", func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.M.GetMcpServer(r.Context(), r.PathValue("name"), r.URL.Query().Get("reveal") == "true")
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("PUT "+p+"/mcp-servers/{name}", func(w http.ResponseWriter, r *http.Request) error {
		var in store.McpServer
		if err := bind(r, &in); err != nil {
			return err
		}
		in.Name = r.PathValue("name")
		v, err := s.M.PutMcpServer(r.Context(), in)
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("DELETE "+p+"/mcp-servers/{name}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DeleteMcpServer(r.Context(), r.PathValue("name")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}
