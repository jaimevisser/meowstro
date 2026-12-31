package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/issuesync"
)

// backlogRoutes: the shared project backlog (docs/api.md "Shared backlog").
func (s *Server) backlogRoutes(p string) {
	s.handle("GET "+p+"/projects/{id}/backlog", func(w http.ResponseWriter, r *http.Request) error {
		var statuses []string
		if v := r.URL.Query().Get("status"); v != "" {
			statuses = strings.Split(v, ",")
		}
		history := 20
		if n, err := strconv.Atoi(r.URL.Query().Get("history")); err == nil && n >= 0 {
			history = n
		}
		b, err := s.M.Backlog(r.Context(), r.PathValue("id"), statuses, history)
		if err != nil {
			return err
		}
		return writeJSON(w, b)
	})
	s.handle("POST "+p+"/projects/{id}/backlog", func(w http.ResponseWriter, r *http.Request) error {
		var in core.BacklogSpec
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.AddBacklog(r.Context(), r.PathValue("id"), "user", in)
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("GET "+p+"/backlog/{id}", func(w http.ResponseWriter, r *http.Request) error {
		it, err := s.M.DB.GetBacklog(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("PATCH "+p+"/backlog/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in core.BacklogPatch
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.PatchBacklog(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("DELETE "+p+"/backlog/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.RemoveBacklog(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, okResponse{OK: true})
	})
	s.handle("POST "+p+"/backlog/{id}/deps", func(w http.ResponseWriter, r *http.Request) error {
		var in postBacklogDepsRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.AddBacklogDep(r.Context(), r.PathValue("id"), in.DependsOn)
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("DELETE "+p+"/backlog/{id}/deps/{dep}", func(w http.ResponseWriter, r *http.Request) error {
		it, err := s.M.RemoveBacklogDep(r.Context(), r.PathValue("id"), r.PathValue("dep"))
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("POST "+p+"/backlog/{id}/move", func(w http.ResponseWriter, r *http.Request) error {
		var in postBacklogMoveRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.MoveBacklog(r.Context(), r.PathValue("id"), core.BacklogMove(in))
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("POST "+p+"/backlog/{id}/release", func(w http.ResponseWriter, r *http.Request) error {
		var in postBacklogReleaseRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.ReleaseBacklog(r.Context(), r.PathValue("id"), in.Intent, "")
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("POST "+p+"/backlog/{id}/claim", func(w http.ResponseWriter, r *http.Request) error {
		var in postBacklogClaimRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		it, wk, err := s.M.ClaimBacklog(r.Context(), r.PathValue("id"), in.AgentID, false)
		if err != nil {
			return err
		}
		return writeJSON(w, backlogClaimResponse{Item: it, WorkItem: wk})
	})
	s.handle("GET "+p+"/agents/{id}/backlog/next", func(w http.ResponseWriter, r *http.Request) error {
		it, reason, err := s.M.NextBacklog(r.Context(), r.PathValue("id"), false)
		if err != nil {
			return err
		}
		return writeJSON(w, backlogNextResponse{Item: it, Reason: reason})
	})
}

// issueSyncRoutes: tracker issues -> backlog items (docs/api.md "Issue sync").
func (s *Server) issueSyncRoutes(p string) {
	s.handle("GET "+p+"/projects/{id}/issue-sync", func(w http.ResponseWriter, r *http.Request) error {
		st, err := s.M.Issues.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, st)
	})
	s.handle("PUT "+p+"/projects/{id}/issue-sync", func(w http.ResponseWriter, r *http.Request) error {
		var in issuesync.Patch
		if err := bind(r, &in); err != nil {
			return err
		}
		st, err := s.M.Issues.Put(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, st)
	})
	s.handle("POST "+p+"/projects/{id}/issue-sync/run", func(w http.ResponseWriter, r *http.Request) error {
		st, err := s.M.Issues.Run(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, st)
	})
}
