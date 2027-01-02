package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// meshRoutes are the peer routes of docs/sync.md and the sync status for the UI.
func (s *Server) meshRoutes(p string) {
	s.handle("GET "+p+"/mesh/cursors", func(w http.ResponseWriter, r *http.Request) error {
		origins, err := s.M.DB.OpCursors(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, meshCursorsResponse{NodeID: s.M.NodeID, MemoryHead: s.M.MemoryHead(), Origins: origins})
	})
	s.handle("GET "+p+"/mesh/ops", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		origin := q.Get("origin")
		after, err1 := strconv.ParseInt(q.Get("after"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if origin == "" || len(origin) > 64 || err1 != nil || after < 0 {
			return fmt.Errorf("%w: origin and after are required", core.ErrBadRequest)
		}
		ops, more, err := s.M.ServeOps(r.Context(), origin, after, limit, q.Get("peer"))
		if err != nil {
			return err
		}
		if ops == nil {
			ops = []store.Op{}
		}
		next := after
		if len(ops) > 0 {
			next = ops[len(ops)-1].Seq
		}
		return writeJSON(w, meshOpsPage{Ops: ops, Next: next, More: more})
	})
	s.handle("GET "+p+"/mesh/snapshot", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if q.Get("table") == "" {
			return fmt.Errorf("%w: table is required", core.ErrBadRequest)
		}
		rows, next, more, err := s.M.ServeSnapshot(r.Context(), q.Get("table"), q.Get("after"), limit)
		if err != nil {
			return err
		}
		if rows == nil {
			rows = []store.SnapRow{}
		}
		return writeJSON(w, meshSnapshotPage{Rows: rows, Next: next, More: more})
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
	s.handle("GET "+p+"/mesh/blob/{sha}", func(w http.ResponseWriter, r *http.Request) error {
		data, mime, err := s.M.ServeBlob(r.Context(), r.PathValue("sha"))
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", mime)
		_, err = w.Write(data)
		return err
	})
	s.handle("GET "+p+"/mesh/repo/{id}/bundle", func(w http.ResponseWriter, r *http.Request) error {
		var have []string
		for _, h := range strings.Split(r.URL.Query().Get("have"), ",") {
			if h = strings.TrimSpace(h); h != "" {
				have = append(have, h)
			}
		}
		path, err := s.M.RepoBundle(r.Context(), r.PathValue("id"), have)
		if errors.Is(err, core.ErrNoBundle) {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		if errors.Is(err, core.ErrBundleTooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return nil
		}
		if err != nil {
			return err
		}
		defer os.Remove(path)
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/x-git-bundle")
		_, err = io.Copy(w, f)
		return err
	})
	// Placed tasks (docs/work-nodes.md W-B): only a paired node's signed call may submit, read or cancel a job.
	s.handle("POST "+p+"/mesh/jobs", func(w http.ResponseWriter, r *http.Request) error {
		var in core.JobRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		j, err := s.M.SubmitJob(r.Context(), auth.PeerOf(r.Context()), in)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		return json.NewEncoder(w).Encode(j)
	})
	s.handle("GET "+p+"/mesh/jobs/{id}", func(w http.ResponseWriter, r *http.Request) error {
		since, _ := strconv.Atoi(r.URL.Query().Get("since"))
		v, err := s.M.GetJob(r.Context(), auth.PeerOf(r.Context()), r.PathValue("id"), since)
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("POST "+p+"/mesh/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) error {
		j, err := s.M.CancelJob(r.Context(), auth.PeerOf(r.Context()), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, j)
	})
	// A node introduces itself with the pairing key; its key is pinned on first use (docs/sync.md stage 4b).
	s.handle("POST "+p+"/mesh/register", func(w http.ResponseWriter, r *http.Request) error {
		var in postMeshRegisterRequest
		if err := bind(r, &in); err != nil {
			return err
		}
		if in.Identity == nil {
			return fmt.Errorf("%w: identity required", core.ErrBadRequest)
		}
		// A signed register is a pinned node re-announcing itself (once per process start, it heals one-sided pairs):
		// v2 only, and only for its own id. A first registration still needs the pairing key (or the local token).
		if auth.KindOf(r.Context()) == auth.KindPeer {
			if auth.SigVersionOf(r.Context()) < 2 {
				return fmt.Errorf("%w: re-registration must be signed v2", core.ErrForbidden)
			}
			if auth.PeerOf(r.Context()) != in.NodeID {
				return fmt.Errorf("%w: a node can only register itself", core.ErrForbidden)
			}
		}
		if err := s.M.AcceptRegistration(r.Context(), in); err != nil {
			return err
		}
		return writeJSON(w, meshRegisterResponse{OK: true, Identity: s.M.IdentityDoc()})
	})
	// The envelopes this node sealed for the calling node, and nothing else. Only a registered node's signature opens it.
	s.handle("GET "+p+"/mesh/secrets", func(w http.ResponseWriter, r *http.Request) error {
		peer := auth.PeerOf(r.Context())
		if peer == "" {
			return core.ErrForbidden
		}
		es, err := s.M.EnvelopesFor(r.Context(), peer)
		if err != nil {
			return err
		}
		return writeJSON(w, meshSecretsResponse{NodeID: s.M.NodeID, Envelopes: es})
	})
	// the usage meter of a Claude account this node is the meter node of (core/meter.go); only signed peers
	s.handle("GET "+p+"/mesh/usage/{account_id}", func(w http.ResponseWriter, r *http.Request) error {
		if auth.PeerOf(r.Context()) == "" {
			return core.ErrForbidden
		}
		u, err := s.M.MeterUsage(r.Context(), r.PathValue("account_id"))
		if err != nil {
			return err
		}
		return writeJSON(w, u)
	})
	// a write another node forwarded (mesh slice F2; forward.go)
	s.handle("POST "+p+"/mesh/forward", s.meshForward)
	s.handle("POST "+p+"/mesh/nudge", func(w http.ResponseWriter, r *http.Request) error {
		var in postMeshNudgeRequest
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
