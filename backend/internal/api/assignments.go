package api

import (
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

func (s *Server) assignmentRoutes(p string) {
	s.handle("GET "+p+"/agents/{id}/assignments", func(w http.ResponseWriter, r *http.Request) error {
		list, err := s.M.DB.ListAssignments(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, assignmentsResponse{Assignments: list})
	})
	s.handle("GET "+p+"/agents/{id}/verification", func(w http.ResponseWriter, r *http.Request) error {
		var v core.Verification
		var err error
		if aid := r.URL.Query().Get("assignment"); aid != "" {
			v, err = s.M.AssignmentVerificationOf(r.Context(), r.PathValue("id"), aid)
		} else {
			v, err = s.M.AssignmentVerification(r.Context(), r.PathValue("id"))
		}
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("POST "+p+"/agents/{id}/assignments/{aid}/ack", func(w http.ResponseWriter, r *http.Request) error {
		var in postAgentsAssignmentsAckRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		asg, err := s.M.AckAssignment(r.Context(), r.PathValue("id"), r.PathValue("aid"), "user", in.Note)
		if err != nil {
			return err
		}
		return writeJSON(w, asg)
	})
	s.handle("POST "+p+"/agents/{id}/assignments/{aid}/review", func(w http.ResponseWriter, r *http.Request) error {
		var in postAgentsAssignmentsReviewRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		rv, err := s.M.ReviewAssignment(r.Context(), nil, r.PathValue("id"), r.PathValue("aid"), in.Submission, in.Requirement, in.Decision, in.Note)
		if err != nil {
			return err
		}
		return writeJSON(w, rv)
	})
	s.handle("POST "+p+"/agents/{id}/assignments/{aid}/signoff", func(w http.ResponseWriter, r *http.Request) error {
		var in postAgentsAssignmentsSignoffRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		rv, err := s.M.SignOffAssignment(r.Context(), r.PathValue("id"), r.PathValue("aid"), in.Submission, in.Requirement, in.Decision, in.Note)
		if err != nil {
			return err
		}
		return writeJSON(w, rv)
	})
}
