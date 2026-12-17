package api

import (
	"encoding/json"
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
)

func (s *Server) adminRoutes(p string) {
	// full shutdown of the UI and the node (optionally relaunching the app); see architecture.md "Full shutdown"
	s.handle("POST "+p+"/admin/shutdown", func(w http.ResponseWriter, r *http.Request) error {
		if auth.KindOf(r.Context()) == auth.KindPairing {
			return core.ErrForbidden
		}
		var in struct {
			Restart bool `json:"restart"`
		}
		if r.ContentLength != 0 {
			if err := bind(r, &in); err != nil {
				return err
			}
		}
		s.M.ScheduleShutdown(in.Restart)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		return json.NewEncoder(w).Encode(map[string]any{"shutting_down": true, "restart": in.Restart})
	})
}
