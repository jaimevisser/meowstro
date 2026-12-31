package api

import (
	"net/http"
	"strconv"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// workRoutes: Purrvisor work queues (docs/api.md "Work queue").
func (s *Server) workRoutes(p string) {
	s.handle("GET "+p+"/agents/{id}/work", func(w http.ResponseWriter, r *http.Request) error {
		q, err := s.M.Queue(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if n, err := strconv.Atoi(r.URL.Query().Get("history")); err == nil && n >= 0 && n < len(q.Finished) {
			q.Finished = q.Finished[:n]
		}
		return writeJSON(w, q)
	})
	s.handle("POST "+p+"/agents/{id}/work", func(w http.ResponseWriter, r *http.Request) error {
		var in core.WorkSpec
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.EnqueueWork(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("POST "+p+"/agents/{id}/work/reorder", func(w http.ResponseWriter, r *http.Request) error {
		var in postAgentsWorkReorderRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		q, err := s.M.ReorderWork(r.Context(), r.PathValue("id"), in.IDs)
		if err != nil {
			return err
		}
		return writeJSON(w, q)
	})
	s.handle("POST "+p+"/agents/{id}/work/pause", func(w http.ResponseWriter, r *http.Request) error {
		q, err := s.M.SetWorkPaused(r.Context(), r.PathValue("id"), true)
		if err != nil {
			return err
		}
		return writeJSON(w, q)
	})
	s.handle("POST "+p+"/agents/{id}/work/resume", func(w http.ResponseWriter, r *http.Request) error {
		q, err := s.M.SetWorkPaused(r.Context(), r.PathValue("id"), false)
		if err != nil {
			return err
		}
		return writeJSON(w, q)
	})
	s.handle("POST "+p+"/agents/{id}/work/next", func(w http.ResponseWriter, r *http.Request) error {
		it, err := s.M.NextWork(r.Context(), r.PathValue("id"), true, "")
		if err != nil {
			return err
		}
		return writeJSON(w, workNextResponse{Item: it})
	})
	s.handle("POST "+p+"/work/{id}/redeliver", func(w http.ResponseWriter, r *http.Request) error {
		it, queued, err := s.M.RedeliverWork(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, workRedeliverResponse{Item: it, Queued: queued})
	})
	s.handle("GET "+p+"/work/{id}", func(w http.ResponseWriter, r *http.Request) error {
		it, err := s.M.DB.GetWorkItem(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("PATCH "+p+"/work/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in core.WorkPatch
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.PatchWork(r.Context(), r.PathValue("id"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("DELETE "+p+"/work/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.RemoveWork(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, okResponse{OK: true})
	})
	s.handle("POST "+p+"/work/{id}/transfer", func(w http.ResponseWriter, r *http.Request) error {
		var in postWorkTransferRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.TransferWork(r.Context(), r.PathValue("id"), in.AgentID)
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
	s.handle("POST "+p+"/work/{id}/complete", func(w http.ResponseWriter, r *http.Request) error {
		var in postWorkCompleteRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		it, changed, err := s.M.CompleteWork(r.Context(), r.PathValue("id"), in.Receipt)
		if err != nil {
			return err
		}
		return writeJSON(w, workCompleteResponse{Item: it, Changed: changed})
	})
	s.handle("POST "+p+"/work/{id}/block", func(w http.ResponseWriter, r *http.Request) error {
		var in postWorkBlockRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		it, err := s.M.BlockWork(r.Context(), r.PathValue("id"), in.Reason)
		if err != nil {
			return err
		}
		return writeJSON(w, it)
	})
}
