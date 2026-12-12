package api

import (
	"net/http"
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
