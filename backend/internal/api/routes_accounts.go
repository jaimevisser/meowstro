package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func (s *Server) accountRoutes(p string) {
	// accounts
	s.handle("GET "+p+"/accounts", func(w http.ResponseWriter, r *http.Request) error {
		as, err := s.M.DB.ListAccounts(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, as)
	})
	s.handle("POST "+p+"/accounts", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			store.Account
			Token string `json:"token"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		a, err := s.M.NewAccount(r.Context(), in.Account, in.Token)
		if err != nil {
			return err
		}
		return writeJSON(w, a)
	})
	s.handle("PATCH "+p+"/accounts/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Label, Command *string
			Settings       json.RawMessage
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.DB.UpdateAccount(r.Context(), r.PathValue("id"), in.Label, in.Command); err != nil {
			return err
		}
		if len(in.Settings) > 0 {
			if err := s.M.DB.SetAccountSettings(r.Context(), r.PathValue("id"), in.Settings); err != nil {
				return err
			}
		}
		a, err := s.M.DB.GetAccount(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, a)
	})
	s.handle("DELETE "+p+"/accounts/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.DeleteAccount(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	// the on-demand local model (Ollama): status and manual start/stop
	s.handle("GET "+p+"/local-model", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.Local.Status(r.Context()))
	})
	s.handle("GET "+p+"/local-model/setup", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.Local.Setup(r.Context()))
	})
	s.handle("POST "+p+"/local-model/pull", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Model string }
		if err := bind(r, &in); err != nil {
			return err
		}
		st, err := s.M.Local.StartPull(r.Context(), in.Model)
		if err != nil {
			if errors.Is(err, localmodel.ErrPullBusy) {
				return err
			}
			return localModelErr(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		return json.NewEncoder(w).Encode(st)
	})
	s.handle("DELETE "+p+"/local-model/pull", func(w http.ResponseWriter, r *http.Request) error {
		st, err := s.M.Local.CancelPull()
		if err != nil {
			return err
		}
		return writeJSON(w, st)
	})
	s.handle("POST "+p+"/local-model/start", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.Local.Start(r.Context()); err != nil {
			return localModelErr(err)
		}
		return writeJSON(w, s.M.Local.Status(r.Context()))
	})
	s.handle("POST "+p+"/local-model/stop", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.Local.Stop(r.Context()); err != nil {
			return localModelErr(err)
		}
		return writeJSON(w, s.M.Local.Status(r.Context()))
	})
	s.handle("POST "+p+"/accounts/{id}/login", func(w http.ResponseWriter, r *http.Request) error {
		acc, err := s.M.DB.GetAccount(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		env, err := s.M.AccountEnv(r.Context(), acc.ID, false)
		if err != nil {
			return err
		}
		home, _ := s.M.AccountHome(r.Context(), acc.ID)
		argv := []string{"sh"}
		if acc.Command != "" {
			argv = []string{acc.Command}
		}
		id, err := s.M.StartShell(env, home, argv...)
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]string{"ws": "/ws/pty/" + id, "id": id})
	})
	s.handle("POST "+p+"/accounts/{id}/status", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Status string }
		if err := bind(r, &in); err != nil {
			return err
		}
		if in.Status != "ready" && in.Status != "logged_out" && in.Status != "error" {
			return core.ErrBadRequest
		}
		home, err := s.M.AccountHome(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := s.M.DB.SetAccountNode(r.Context(), r.PathValue("id"), s.M.NodeID, home, in.Status); err != nil {
			return err
		}
		a, _ := s.M.DB.GetAccount(r.Context(), r.PathValue("id"))
		s.M.Bus.Publish("account.updated", "", "", nil)
		return writeJSON(w, a)
	})
	s.handle("GET "+p+"/providers", func(w http.ResponseWriter, r *http.Request) error {
		s.M.RefreshCapabilities()
		return writeJSON(w, s.M.Providers())
	})
	s.handle("PUT "+p+"/providers/{id}/defaults", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Kind        string `json:"kind"`
			Model       string `json:"model"`
			Effort      string `json:"effort"`
			ContextSize string `json:"context_size"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetDefaults(r.Context(), r.PathValue("id"), in.Kind, core.AgentDefaults{Model: in.Model, Effort: in.Effort, ContextSize: in.ContextSize}); err != nil {
			return err
		}
		return writeJSON(w, s.M.DefaultsFor(r.Context(), r.PathValue("id")))
	})
	s.handle("POST "+p+"/logins", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Provider  string `json:"provider"`
			Label     string `json:"label"`
			Method    string `json:"method"`
			AccountID string `json:"account_id"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		l, err := s.M.StartLogin(r.Context(), in.Provider, in.Label, in.Method, in.AccountID)
		if err != nil {
			return err
		}
		return writeJSON(w, l)
	})
	s.handle("GET "+p+"/logins/{id}", func(w http.ResponseWriter, r *http.Request) error {
		l, err := s.M.GetLogin(r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, l)
	})
	s.handle("POST "+p+"/logins/{id}/input", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Text string }
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.InputLogin(r.PathValue("id"), in.Text); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("DELETE "+p+"/logins/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.CancelLogin(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("GET "+p+"/usage", func(w http.ResponseWriter, r *http.Request) error {
		u, err := s.M.DB.ListUsage(r.Context())
		if err != nil {
			return err
		}
		for i := range u {
			u[i].Error = s.M.UsageError(u[i].AccountID)
		}
		return writeJSON(w, u)
	})
	s.handle("GET "+p+"/usage/suggestions", func(w http.ResponseWriter, r *http.Request) error {
		sg, sk, err := s.M.UsageSuggestions(r.Context(), "")
		if err != nil {
			return err
		}
		if sg == nil {
			sg = []core.Suggestion{}
		}
		if r.URL.Query().Get("explain") == "" {
			return writeJSON(w, sg)
		}
		if sk == nil {
			sk = []core.Skipped{}
		}
		return writeJSON(w, map[string]any{"suggestions": sg, "skipped": sk})
	})
	s.handle("GET "+p+"/settings/balance", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.BalanceConfig(r.Context()))
	})
	s.handle("PUT "+p+"/settings/balance", func(w http.ResponseWriter, r *http.Request) error {
		in := s.M.BalanceConfig(r.Context())
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetBalanceConfig(r.Context(), in); err != nil {
			return err
		}
		return writeJSON(w, s.M.BalanceConfig(r.Context()))
	})
}

// localModelErr turns a local model failure into a 400 with its one-sentence message.
func localModelErr(err error) error { return fmt.Errorf("%w: %s", core.ErrBadRequest, err.Error()) }
