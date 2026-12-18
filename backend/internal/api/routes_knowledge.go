package api

import (
	"net/http"
	"strconv"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// knowledgeRoutes: the memory repo's logs and manuals (docs/api.md "Knowledge").
func (s *Server) knowledgeRoutes(p string) {
	s.handle("GET "+p+"/knowledge/logs", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		lq := core.LogQuery{ProjectID: q.Get("project"), Scope: q.Get("scope"), Cat: q.Get("cat"), Q: q.Get("q"), Before: q.Get("before")}
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 200 {
				return core.ErrBadRequest
			}
			lq.Limit = n
		}
		es, next, err := s.M.KnowledgeLogs(r.Context(), lq)
		if err != nil {
			return err
		}
		var nx any
		if next != "" {
			nx = next
		}
		return writeJSON(w, map[string]any{"entries": es, "next": nx})
	})
	s.handle("POST "+p+"/knowledge/logs", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Text, Scope, Project string }
		if err := bind(r, &in); err != nil {
			return err
		}
		e, trunc, err := s.M.AddUserLog(r.Context(), in.Text, in.Scope, in.Project)
		if err != nil {
			return err
		}
		return writeStatusJSON(w, http.StatusCreated, map[string]any{"entry": e, "truncated": trunc})
	})
	s.handle("GET "+p+"/knowledge/manuals", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.ListManuals())
	})
	s.handle("GET "+p+"/knowledge/manuals/{name}", func(w http.ResponseWriter, r *http.Request) error {
		mi, err := s.M.GetManual(r.PathValue("name"))
		if err != nil {
			return err
		}
		return writeJSON(w, mi)
	})
	s.handle("PUT "+p+"/knowledge/manuals/{name}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Body string }
		if err := bind(r, &in); err != nil {
			return err
		}
		mi, created, err := s.M.PutManual(r.Context(), r.PathValue("name"), in.Body)
		if err != nil {
			return err
		}
		if created {
			return writeStatusJSON(w, http.StatusCreated, mi)
		}
		return writeJSON(w, mi)
	})
	s.handle("DELETE "+p+"/knowledge/manuals/{name}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DeleteManual(r.Context(), r.PathValue("name")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	s.handle("GET "+p+"/knowledge/cats", func(w http.ResponseWriter, r *http.Request) error {
		cats, err := s.M.KnowledgeCats(r.Context(), r.URL.Query().Get("project"))
		if err != nil {
			return err
		}
		return writeJSON(w, cats)
	})
}
