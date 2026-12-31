package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
)

// vaultRoutes: the access log of a secret (UI). The cats' own endpoint is catSecrets (outside the node auth).
func (s *Server) vaultRoutes(p string) {
	s.handle("GET "+p+"/secrets/{id}/access", func(w http.ResponseWriter, r *http.Request) error {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		out, err := s.M.Vault.AccessLog(r.Context(), r.PathValue("id"), limit)
		if err != nil {
			return err
		}
		return writeJSON(w, out)
	})
}

// catSecrets is POST /cat/secrets: a cat's `meowstro secret` helper fetches vault values on demand
// (docs/api.md "On-demand secrets"). Authenticated by the cat's secrets token (Authorization: Bearer), not the node
// token; fails closed. Values appear only in a 200 body, never in an error, a log or an event.
func (s *Server) catSecrets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		catErr(w, http.StatusMethodNotAllowed, "method", "POST only", "")
		return
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	agentID, found := s.M.Vault.AgentForToken(strings.TrimSpace(tok))
	if !ok || !found {
		catErr(w, http.StatusUnauthorized, "unauthorized", "unknown cat token (it changes when the node restarts: start a new task or turn)", "")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		catErr(w, http.StatusBadRequest, "bad_request", "unreadable body", "")
		return
	}
	var in vault.FetchRequest
	if err := json.Unmarshal(body, &in); err != nil {
		catErr(w, http.StatusBadRequest, "bad_request", "body must be JSON {names, reason?, command?, probe?}", "")
		return
	}
	if in.Probe {
		ask, err := s.M.Vault.AskNames(r.Context(), agentID, in.Names)
		if err != nil {
			catErr(w, http.StatusBadRequest, "bad_request", strings.TrimPrefix(strings.TrimPrefix(err.Error(), core.ErrBadRequest.Error()+": "), core.ErrForbidden.Error()+": "), "")
			return
		}
		writeJSON(w, map[string]any{"ask": ask})
		return
	}
	out, err := s.M.Vault.Fetch(r.Context(), agentID, in)
	var den vault.Denied
	switch {
	case errors.As(err, &den):
		catErr(w, http.StatusForbidden, den.Why, den.Error(), den.Name)
	case errors.Is(err, core.ErrBadRequest):
		catErr(w, http.StatusBadRequest, "bad_request", strings.TrimPrefix(err.Error(), core.ErrBadRequest.Error()+": "), "")
	case errors.Is(err, core.ErrForbidden):
		catErr(w, http.StatusForbidden, "forbidden", strings.TrimPrefix(err.Error(), core.ErrForbidden.Error()+": "), "")
	case err != nil:
		catErr(w, http.StatusInternalServerError, "internal", "could not fetch the secrets", "")
	default:
		writeJSON(w, map[string]any{"secrets": out})
	}
}

func catErr(w http.ResponseWriter, status int, code, msg, name string) {
	e := map[string]string{"code": code, "message": msg}
	if name != "" {
		e["name"] = name
	}
	writeStatusJSON(w, status, map[string]any{"error": e})
}
