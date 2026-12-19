package api

import (
	"net/http"
)

func (s *Server) assignmentRoutes(p string) {
	s.handle("GET "+p+"/agents/{id}/assignments", func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.M.DB.ListAssignments(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]any{"assignments": list})
	})
	s.handle("GET "+p+"/agents/{id}/verification", func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.M.AssignmentVerification(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("POST "+p+"/agents/{id}/assignments/{aid}/ack", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Note string `json:"note"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		asg, err := s.M.AckAssignment(r.Context(), r.PathValue("id"), r.PathValue("aid"), "user", in.Note)
		if err != nil {
			return err
		}
		return writeJSON(w, asg)
	})
}
