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
		return writeJSON(w, map[string]any{
			"data_dir": c.DataDir, "default_dir": c.DefaultDir, "accounts_dir": c.AccountsRoot(), "state_dir": c.StateRoot(),
			"configurable": c.Configurable && c.Restart != nil, "last_error": c.StorageError,
			"moves": []string{"meowstro.db", "node.key", "repos", "work", "scratch"},
		})
	})
	// Schedules the move and restarts the node; the files move before anything is opened.
	s.handle("POST "+p+"/storage", func(w http.ResponseWriter, r *http.Request) error {
		c := s.M.Cfg
		if !c.Configurable || c.Restart == nil {
			return core.ErrBadRequest
		}
		var in struct {
			Path  string `json:"path"`
			Reset bool   `json:"reset"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if in.Reset {
			if c.DataDir == c.DefaultDir {
				return writeJSON(w, map[string]any{"restarting": false})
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
		return writeJSON(w, map[string]any{"restarting": true})
	})
}

func fmtBad(err error) error { return fmt.Errorf("%w: %s", core.ErrBadRequest, err.Error()) }
