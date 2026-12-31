package api

import (
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func (s *Server) canvasRoutes(p string) {
	// canvas
	s.handle("GET "+p+"/projects/{id}/canvas", func(w http.ResponseWriter, r *http.Request) error {
		items, edges, err := s.M.DB.Canvas(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, canvasResponse{Items: items, Edges: edges})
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
		s.M.Bus.Publish("canvas.changed", "", it.ProjectID, events.CanvasChanged{ItemID: it.ID})
		return writeJSON(w, it)
	})
	s.handle("POST "+p+"/canvas/items/{id}/terminal", func(w http.ResponseWriter, r *http.Request) error {
		id, err := s.M.EnsureCanvasTerminal(r.Context(), r.PathValue("id"))
		if err != nil {
			slog.Warn("canvas terminal: attach failed", "item", r.PathValue("id"), "err", err)
			return err
		}
		return writeJSON(w, terminalResponse{ID: id, WS: "/ws/pty/" + id})
	})
	s.handle("PATCH "+p+"/canvas/items/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in patchCanvasItemsRequest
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
		s.M.Bus.Publish("canvas.changed", "", it.ProjectID, events.CanvasChanged{ItemID: it.ID})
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
		s.M.Bus.Publish("canvas.changed", "", pid, events.CanvasChanged{})
		return writeJSON(w, okResponse{OK: true})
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
		s.M.Bus.Publish("canvas.changed", "", e.ProjectID, events.CanvasChanged{})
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
		s.M.Bus.Publish("canvas.changed", "", pid, events.CanvasChanged{})
		return writeJSON(w, okResponse{OK: true})
	})
}
