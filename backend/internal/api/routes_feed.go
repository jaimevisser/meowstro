package api

import (
	"io"
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func (s *Server) feedRoutes(p string) {
	// feed, attachments, search, commands
	s.handle("GET "+p+"/feed", func(w http.ResponseWriter, r *http.Request) error {
		fs, err := s.M.DB.ListFeed(r.Context(), r.URL.Query().Get("state"))
		if err != nil {
			return err
		}
		// Hairballs (default) never include Purrs; ?kind=purr returns only the Purrs, newest 100.
		wantPurr := r.URL.Query().Get("kind") == "purr"
		out := []store.FeedItem{}
		for _, f := range fs {
			if (f.Kind == "purr") == wantPurr && len(out) < 100 {
				out = append(out, f)
			}
		}
		return writeJSON(w, out)
	})
	s.handle("POST "+p+"/feed/{id}/answer", func(w http.ResponseWriter, r *http.Request) error {
		var in postFeedAnswerRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.AnswerFeed(r.Context(), r.PathValue("id"), in.Answer, in.Attachments...); err != nil {
			return err
		}
		f, _ := s.M.DB.GetFeedItem(r.Context(), r.PathValue("id"))
		return writeJSON(w, f)
	})
	s.handle("POST "+p+"/feed/{id}/dismiss", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DismissFeed(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		f, _ := s.M.DB.GetFeedItem(r.Context(), r.PathValue("id"))
		return writeJSON(w, f)
	})
	s.handle("GET "+p+"/attachments/{id}", func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.M.EnsureBlob(r.Context(), r.PathValue("id")) // a replicated image is fetched from a peer on first view
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", a.Mime)
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		_, err = w.Write(a.Data)
		return err
	})
	s.handle("POST "+p+"/attachments", func(w http.ResponseWriter, r *http.Request) error {
		b, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
		if err != nil || len(b) == 0 {
			return core.ErrBadRequest
		}
		mime := r.Header.Get("Content-Type")
		if mime == "" {
			mime = http.DetectContentType(b)
		}
		id, err := s.M.DB.PutAttachment(r.Context(), mime, b)
		if err != nil {
			return err
		}
		return writeJSON(w, idResponse{ID: id})
	})
	s.handle("GET "+p+"/search", func(w http.ResponseWriter, r *http.Request) error {
		hs, err := s.M.DB.Search(r.Context(), r.URL.Query().Get("q"), 30)
		if err != nil {
			return err
		}
		return writeJSON(w, hs)
	})
	s.handle("GET "+p+"/commands", func(w http.ResponseWriter, r *http.Request) error {
		kind := "agent"
		if id := r.URL.Query().Get("agent"); id != "" {
			if a, err := s.M.DB.GetAgent(r.Context(), id); err == nil {
				kind = a.Kind
			}
		}
		return writeJSON(w, core.Commands(kind))
	})
}
