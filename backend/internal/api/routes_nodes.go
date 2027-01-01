package api

import (
	"errors"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"net/http"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
)

func (s *Server) nodeRoutes(p string) {
	// nodes
	s.handle("GET "+p+"/nodes", func(w http.ResponseWriter, r *http.Request) error {
		ns, err := s.M.DB.ListNodes(r.Context())
		if err != nil {
			return err
		}
		for i := range ns {
			s.M.DecorateNode(r.Context(), &ns[i])
		}
		return writeJSON(w, ns)
	})
	s.handle("POST "+p+"/nodes", s.addNode)
	s.meshRoutes(p)
	// The pairing key other nodes use to pair with this one. A paired node (pairing credential) can neither read nor
	// rotate it, so a peer cannot extend its own access.
	s.handle("GET "+p+"/pairing", func(w http.ResponseWriter, r *http.Request) error {
		if auth.KindOf(r.Context()) == auth.KindPairing {
			return core.ErrForbidden
		}
		k := s.Auth.PairingKey()
		return writeJSON(w, pairingResponse{Enabled: k != "", Key: k})
	})
	s.handle("GET "+p+"/attribution", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, attributionResponse{Email: s.M.AttributionEmail(r.Context()), Default: gitx.DefaultAttributionEmail})
	})
	s.handle("PUT "+p+"/attribution", func(w http.ResponseWriter, r *http.Request) error {
		var in putAttributionRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetAttributionEmail(r.Context(), in.Email); err != nil {
			return err
		}
		return writeJSON(w, attributionResponse{Email: s.M.AttributionEmail(r.Context()), Default: gitx.DefaultAttributionEmail})
	})
	s.handle("GET "+p+"/settings/general-context", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, textResponse{Text: s.M.GeneralContext(r.Context())})
	})
	s.handle("PUT "+p+"/settings/general-context", func(w http.ResponseWriter, r *http.Request) error {
		var in putSettingsGeneralContextRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetGeneralContext(r.Context(), in.Text); err != nil {
			return err
		}
		return writeJSON(w, textResponse{Text: s.M.GeneralContext(r.Context())})
	})
	s.handle("PUT "+p+"/settings/primary-node", func(w http.ResponseWriter, r *http.Request) error {
		var in putSettingsPrimaryNodeRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetPrimaryNode(r.Context(), in.NodeID); err != nil {
			return err
		}
		return writeJSON(w, primaryNodeResponse{NodeID: s.M.PrimaryNode(r.Context())})
	})
	s.handle("GET "+p+"/settings/sync", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, syncSettingsResponse{HistoryDays: s.M.SyncHistoryDays(r.Context())})
	})
	s.handle("PUT "+p+"/settings/sync", func(w http.ResponseWriter, r *http.Request) error {
		var in putSettingsSyncRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetSyncHistoryDays(r.Context(), in.HistoryDays); err != nil {
			return err
		}
		return writeJSON(w, syncSettingsResponse{HistoryDays: s.M.SyncHistoryDays(r.Context())})
	})
	s.handle("GET "+p+"/settings/keep-awake", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, keepAwakeResponse{KeepAwake: s.M.KeepAwake(r.Context()), KeepingAwake: s.M.KeepingAwake()})
	})
	s.handle("PUT "+p+"/settings/keep-awake", func(w http.ResponseWriter, r *http.Request) error {
		var in putSettingsKeepAwakeRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetKeepAwake(r.Context(), in.KeepAwake); err != nil {
			return err
		}
		return writeJSON(w, keepAwakeResponse{KeepAwake: s.M.KeepAwake(r.Context()), KeepingAwake: s.M.KeepingAwake()})
	})
	// Mesh settings of this node (node-local). R1: mesh.accept_v1, whether signature v1 is still accepted from peers
	// that do not advertise capabilities.mesh = 2 (design/mesh-one-workspace.md §3).
	s.handle("GET "+p+"/settings/mesh", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, meshSettingsResponse{AcceptV1: s.M.MeshAcceptV1(r.Context())})
	})
	s.handle("PUT "+p+"/settings/mesh", func(w http.ResponseWriter, r *http.Request) error {
		var in putSettingsMeshRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if in.AcceptV1 != nil {
			if err := s.M.SetMeshAcceptV1(r.Context(), *in.AcceptV1); err != nil {
				return err
			}
		}
		return writeJSON(w, meshSettingsResponse{AcceptV1: s.M.MeshAcceptV1(r.Context())})
	})
	// The credential the local app uses to talk to a paired peer directly (its URL and the pairing key stored at
	// pairing). Only the local token may ask; the value is never logged, evented or cached.
	s.handle("GET "+p+"/nodes/{id}/credential", func(w http.ResponseWriter, r *http.Request) error {
		if auth.KindOf(r.Context()) != auth.KindLocal {
			return core.ErrForbidden
		}
		n, err := s.M.DB.GetNode(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if n.IsSelf || n.ID == s.M.NodeID {
			return core.ErrForbidden
		}
		if n.URL == "" || n.AuthToken == "" {
			return errors.Join(core.ErrConflict, errors.New("no credential for this node (not paired with a key)"))
		}
		w.Header().Set("Cache-Control", "no-store")
		return writeJSON(w, nodeCredentialResponse{URL: n.URL, Token: n.AuthToken})
	})
	s.handle("POST "+p+"/pairing/rotate", func(w http.ResponseWriter, r *http.Request) error {
		if auth.KindOf(r.Context()) == auth.KindPairing {
			return core.ErrForbidden
		}
		if s.Auth.PairingKey() == "" {
			return errors.Join(core.ErrBadRequest, errors.New("pairing is disabled on this node"))
		}
		k, err := s.Auth.RotatePairingKey()
		if err != nil {
			return err
		}
		return writeJSON(w, pairingResponse{Enabled: true, Key: k})
	})
	s.handle("PATCH "+p+"/nodes/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in patchNodesRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return errors.Join(core.ErrBadRequest, errors.New("name required"))
		}
		id := r.PathValue("id")
		if err := s.M.RenameNode(r.Context(), id, name); err != nil {
			return err
		}
		n, err := s.M.DB.GetNode(r.Context(), id)
		if err != nil {
			return err
		}
		s.M.Bus.Publish("node.status", "", "", n)
		return writeJSON(w, n)
	})
	s.handle("DELETE "+p+"/nodes/{id}", func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("id")
		if err := s.M.DeleteNode(r.Context(), id); err != nil {
			return err
		}
		if err := s.M.RevokeNodeSecrets(r.Context(), id); err != nil {
			return err
		}
		return writeJSON(w, okResponse{OK: true})
	})
}
