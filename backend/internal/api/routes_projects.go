package api

import (
	"encoding/json"
	"net/http"
)

func (s *Server) projectRoutes(p string) {
	// projects
	s.handle("GET "+p+"/projects", func(w http.ResponseWriter, r *http.Request) error {
		ps, err := s.M.DB.ListProjects(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, ps)
	})
	s.handle("POST "+p+"/projects", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name         string `json:"name"`
			UpstreamKind string `json:"upstream_kind"`
			UpstreamURL  string `json:"upstream_url"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		pr, err := s.M.CreateProject(r.Context(), in.Name, in.UpstreamKind, in.UpstreamURL)
		if err != nil {
			return err
		}
		return writeJSON(w, pr)
	})
	s.handle("GET "+p+"/projects/{id}", func(w http.ResponseWriter, r *http.Request) error {
		pr, err := s.M.DB.GetProject(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, pr)
	})
	s.handle("PATCH "+p+"/projects/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name          *string         `json:"name"`
			DefaultBranch *string         `json:"default_branch"`
			Context       *string         `json:"context"`
			Settings      json.RawMessage `json:"settings"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.DB.UpdateProject(r.Context(), r.PathValue("id"), in.Name, in.DefaultBranch, in.Context, in.Settings); err != nil {
			return err
		}
		pr, err := s.M.DB.GetProject(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		s.M.Bus.Publish("project.updated", "", pr.ID, pr)
		return writeJSON(w, pr)
	})
	s.handle("POST "+p+"/projects/{id}/sync", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.SyncProject(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("GET "+p+"/github/repos", func(w http.ResponseWriter, r *http.Request) error {
		rs, err := s.M.ListGitHubRepos(r.Context(), r.URL.Query().Get("q"))
		if err != nil {
			return err
		}
		return writeJSON(w, rs)
	})
}
