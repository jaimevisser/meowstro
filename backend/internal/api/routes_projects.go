package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/jaimevisser/meowstro/backend/internal/core"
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
			Name          string `json:"name"`
			UpstreamKind  string `json:"upstream_kind"`
			UpstreamURL   string `json:"upstream_url"`
			GitCredential string `json:"git_credential_id"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		pr, err := s.M.CreateProjectWith(r.Context(), in.Name, in.UpstreamKind, in.UpstreamURL, in.GitCredential)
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
			GitCredential json.RawMessage `json:"git_credential_id"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		credID, setCred := "", in.GitCredential != nil
		if setCred {
			json.Unmarshal(in.GitCredential, &credID) // null or "" clears
			if err := s.M.CheckGitCredential(r.Context(), credID); err != nil {
				return err
			}
		}
		if err := s.M.ValidateMcpSettings(r.Context(), in.Settings); err != nil {
			return err
		}
		if err := s.M.DB.UpdateProject(r.Context(), r.PathValue("id"), in.Name, in.DefaultBranch, in.Context, in.Settings); err != nil {
			return err
		}
		if setCred {
			if err := s.M.DB.SetProjectGitCredential(r.Context(), r.PathValue("id"), credID); err != nil {
				return err
			}
		}
		pr, err := s.M.DB.GetProject(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		s.M.Bus.Publish("project.updated", "", pr.ID, pr)
		return writeJSON(w, pr)
	})
	s.handle("DELETE "+p+"/projects/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DeleteProject(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	s.handle("POST "+p+"/projects/{id}/sync", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.SyncProject(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("GET "+p+"/projects/{id}/tree", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		res, err := s.M.ProjectTree(r.Context(), r.PathValue("id"), q.Get("ref"), q.Get("path"))
		if err != nil {
			return err
		}
		return writeJSON(w, res)
	})
	s.handle("GET "+p+"/projects/{id}/file", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		res, err := s.M.ProjectFile(r.Context(), r.PathValue("id"), q.Get("ref"), q.Get("path"))
		if err != nil {
			return err
		}
		return writeJSON(w, res)
	})
	s.handle("GET "+p+"/projects/{id}/git/graph", func(w http.ResponseWriter, r *http.Request) error {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		res, err := s.M.ProjectGraph(r.Context(), r.PathValue("id"), limit)
		if err != nil {
			return err
		}
		return writeJSON(w, res)
	})
	s.handle("GET "+p+"/projects/{id}/git/refs", func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.M.ProjectRefs(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, res)
	})
	s.handle("GET "+p+"/projects/{id}/git/commits/{sha}", func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.M.ProjectCommit(r.Context(), r.PathValue("id"), r.PathValue("sha"))
		if err != nil {
			return err
		}
		return writeJSON(w, res)
	})
	s.handle("GET "+p+"/projects/{id}/git/commits/{sha}/diff", func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.M.ProjectCommitDiff(r.Context(), r.PathValue("id"), r.PathValue("sha"), r.URL.Query().Get("path"))
		if err != nil {
			return err
		}
		return writeJSON(w, res)
	})
	s.handle("GET "+p+"/projects/{id}/search", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		res, err := s.M.ProjectSearch(r.Context(), r.PathValue("id"), q.Get("ref"), q.Get("q"), q.Get("mode"), limit)
		if err != nil {
			return err
		}
		return writeJSON(w, res)
	})
	s.handle("GET "+p+"/secrets", func(w http.ResponseWriter, r *http.Request) error {
		out, err := s.M.ListSecrets(r.Context(), r.URL.Query().Get("project"))
		if err != nil {
			return err
		}
		return writeJSON(w, out)
	})
	s.handle("POST "+p+"/secrets", func(w http.ResponseWriter, r *http.Request) error {
		var in core.SecretInput
		if err := bind(r, &in); err != nil {
			return err
		}
		v, err := s.M.CreateSecret(r.Context(), r.URL.Query().Get("project"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("PUT "+p+"/secrets/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in core.SecretInput
		if err := bind(r, &in); err != nil {
			return err
		}
		v, err := s.M.UpdateSecret(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("DELETE "+p+"/secrets/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DeleteSecret(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	s.handle("GET "+p+"/git-credentials", func(w http.ResponseWriter, r *http.Request) error {
		cs, err := s.M.ListGitCredentials(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, cs)
	})
	s.handle("POST "+p+"/git-credentials", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Kind, Label, Host, Token string }
		if err := bind(r, &in); err != nil {
			return err
		}
		c, err := s.M.AddGitCredential(r.Context(), in.Kind, in.Label, in.Host, in.Token)
		if err != nil {
			return err
		}
		return writeJSON(w, c)
	})
	s.handle("PATCH "+p+"/git-credentials/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Label, Token *string }
		if err := bind(r, &in); err != nil {
			return err
		}
		c, err := s.M.UpdateGitCredential(r.Context(), r.PathValue("id"), in.Label, in.Token)
		if err != nil {
			return err
		}
		return writeJSON(w, c)
	})
	s.handle("DELETE "+p+"/git-credentials/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DeleteGitCredential(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	s.handle("GET "+p+"/git-credentials/{id}/repos", func(w http.ResponseWriter, r *http.Request) error {
		rs, err := s.M.ListCredentialRepos(r.Context(), r.PathValue("id"), r.URL.Query().Get("q"))
		if err != nil {
			return err
		}
		return writeJSON(w, rs)
	})
	s.handle("GET "+p+"/github/repos", func(w http.ResponseWriter, r *http.Request) error {
		rs, err := s.M.ListGitHubRepos(r.Context(), r.URL.Query().Get("q"))
		if err != nil {
			return err
		}
		return writeJSON(w, rs)
	})
}
