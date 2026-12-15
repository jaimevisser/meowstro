package api

import (
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

func (s *Server) boopRoutes(p string) {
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
		id := r.PathValue("id")
		b, _ := s.M.DB.GetBoop(r.Context(), id)
		if err := s.M.DB.DeleteBoop(r.Context(), id); err != nil {
			return err
		}
		s.M.Bus.Publish("boop.deleted", b.AgentID, "", map[string]any{"id": id})
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("POST "+p+"/boops/{id}/fire", func(w http.ResponseWriter, r *http.Request) error {
		b, err := s.M.FireBoop(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, b)
	})
}
