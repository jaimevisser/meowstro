package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// meshRoutes are the peer routes of docs/sync.md and the sync status for the UI.
func (s *Server) meshRoutes(p string) {
	s.handle("GET "+p+"/mesh/cursors", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, map[string]any{"node_id": s.M.NodeID, "memory_head": s.M.MemoryHead(), "origins": map[string]any{}})
	})
	s.handle("GET "+p+"/mesh/memory/bundle", func(w http.ResponseWriter, r *http.Request) error {
		var have []string
		for _, h := range strings.Split(r.URL.Query().Get("have"), ",") {
			if h = strings.TrimSpace(h); h != "" {
				have = append(have, h)
			}
		}
		b, err := s.M.MemoryBundle(r.Context(), have)
		if errors.Is(err, core.ErrBundleTooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return nil
		}
		if err != nil {
			return err
		}
		if b == nil {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		w.Header().Set("Content-Type", "application/x-git-bundle")
		_, err = w.Write(b)
		return err
	})
	s.handle("POST "+p+"/mesh/nudge", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			NodeID string `json:"node_id"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		s.M.NudgeFrom(in.NodeID)
		w.WriteHeader(http.StatusAccepted)
		return nil
	})
	s.handle("GET "+p+"/sync/status", func(w http.ResponseWriter, r *http.Request) error {
		st, err := s.M.SyncStatus(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, st)
	})
	s.handle("POST "+p+"/sync/run", func(w http.ResponseWriter, r *http.Request) error {
		s.M.SyncAllMemory(r.Context())
		st, err := s.M.SyncStatus(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, st)
	})
}
