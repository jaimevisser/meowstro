package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/storage"
)

func (s *Server) storageRoutes(p string) {
	s.handle("GET "+p+"/storage", func(w http.ResponseWriter, r *http.Request) error {
		c := s.M.Cfg
		return writeJSON(w, storageResponse{
			DataDir: c.DataDir, DefaultDir: c.DefaultDir, AccountsDir: c.AccountsRoot(), StateDir: c.StateRoot(),
			Configurable: c.Configurable && c.Restart != nil, LastError: c.StorageError,
			Moves: []string{"meowstro.db", "node.key", "repos", "work", "scratch"},
		})
	})
	// A dry run of the worktree sweeper: every worktree and orphan folder under <data>/work with why it stays
	// (reason "eligible": the next sweep removes it), plus what the last sweep removed. Nothing is deleted here.
	s.handle("GET "+p+"/storage/worktrees", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.WorktreeReport(r.Context()))
	})
	// Usage per category plus the clean-up plan: what POST /storage/cleanup would remove and why the rest stays.
	// Nothing is deleted here.
	s.handle("GET "+p+"/storage/usage", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.StorageUsage(r.Context()))
	})
	// Runs the backup prune and the worktree sweep now, with their usual safety rules.
	s.handle("POST "+p+"/storage/cleanup", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.CleanupStorage(r.Context()))
	})
	s.handle("PUT "+p+"/storage/settings", func(w http.ResponseWriter, r *http.Request) error {
		var in core.StorageSettings
		if err := bind(r, &in); err != nil {
			return err
		}
		out, err := s.M.SetStorageSettings(r.Context(), in)
		if err != nil {
			return err
		}
		return writeJSON(w, out)
	})
	// Schedules the move and restarts the node; the files move before anything is opened.
	s.handle("POST "+p+"/storage", func(w http.ResponseWriter, r *http.Request) error {
		c := s.M.Cfg
		if !c.Configurable || c.Restart == nil {
			return core.ErrBadRequest
		}
		var in postStorageRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if in.Reset {
			if c.DataDir == c.DefaultDir {
				return writeJSON(w, restartingResponse{Restarting: false})
			}
			if err := storage.ScheduleReset(c.StateRoot(), c.DataDir); err != nil {
				return err
			}
		} else {
			target, err := storage.Validate(c.DataDir, in.Path)
			if err != nil {
				return fmtBad(err)
			}
			if err := storage.Schedule(c.StateRoot(), c.DataDir, target); err != nil {
				return err
			}
		}
		go func() {
			time.Sleep(600 * time.Millisecond)
			s.M.Close() // stop agents and terminals
			_ = s.M.DB.Close()
			c.Restart()
		}()
		return writeJSON(w, restartingResponse{Restarting: true})
	})
}

func fmtBad(err error) error { return fmt.Errorf("%w: %s", core.ErrBadRequest, err.Error()) }
