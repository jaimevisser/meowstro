package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func (s *Server) agentRoutes(p string) {
	s.handle("GET "+p+"/agents", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		as, err := s.M.DB.ListAgents(r.Context(), q.Get("kind"), q.Get("project_id"), q.Get("include_ended") == "true")
		if err != nil {
			return err
		}
		for i := range as {
			as[i] = s.M.AgentView(r.Context(), as[i])
		}
		return writeJSON(w, as)
	})
	s.handle("POST "+p+"/agents", func(w http.ResponseWriter, r *http.Request) error {
		var in core.SpawnSpec
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.ValidateMcpSettings(r.Context(), in.Settings); err != nil {
			return err
		}
		a, err := s.M.SpawnAgent(r.Context(), in)
		if err != nil {
			return err
		}
		return writeJSON(w, s.M.AgentView(r.Context(), a))
	})
	s.handle("GET "+p+"/agents/suggest-name", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, map[string]string{"name": s.M.SuggestName(r.Context())})
	})
	s.handle("POST "+p+"/agents/{id}/project", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ProjectID string `json:"project_id"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		a, err := s.M.AttachProject(r.Context(), r.PathValue("id"), in.ProjectID)
		if err != nil {
			return err
		}
		return writeJSON(w, s.M.AgentView(r.Context(), a))
	})
	s.handle("GET "+p+"/agents/{id}", func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.M.DB.GetAgent(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		v := s.M.AgentView(r.Context(), a)
		if a.EndedAt == 0 {
			adv := s.M.ReuseAdvice(r.Context(), a)
			v.Reuse = &adv
		}
		return writeJSON(w, v)
	})
	s.handle("PATCH "+p+"/agents/{id}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name       *string         `json:"name"`
			Context    *string         `json:"context"`
			AvatarSeed *string         `json:"avatar_seed"`
			Settings   json.RawMessage `json:"settings"`
			ProjectIDs *[]string       `json:"project_ids"`
			AccountID  *string         `json:"account_id"`
			KeepModel  bool            `json:"keep_model"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		id := r.PathValue("id")
		if in.ProjectIDs != nil { // validated first, so a bad list changes nothing
			if err := s.M.SetAgentProjects(r.Context(), id, *in.ProjectIDs); err != nil {
				return err
			}
		}
		if in.AccountID != nil {
			if err := s.M.SwitchAccountKeep(r.Context(), id, *in.AccountID, in.KeepModel); err != nil {
				return err
			}
		}
		if len(in.Settings) > 0 { // merge into existing settings; null values delete a key
			cur, err := s.M.DB.GetAgent(r.Context(), id)
			if err != nil {
				return err
			}
			merged := map[string]any{}
			_ = json.Unmarshal(cur.Settings, &merged)
			var patch map[string]any
			if err := json.Unmarshal(in.Settings, &patch); err != nil {
				return core.ErrBadRequest
			}
			for k, v := range patch {
				if v == nil {
					delete(merged, k)
				} else {
					merged[k] = v
				}
			}
			in.Settings, _ = json.Marshal(merged)
			if err := s.M.ValidateMcpSettings(r.Context(), in.Settings); err != nil {
				return err
			}
		}
		if err := s.M.DB.UpdateAgent(r.Context(), id, in.Name, in.Context, in.AvatarSeed, in.Settings); err != nil {
			return err
		}
		a, err := s.M.DB.GetAgent(r.Context(), id)
		if err != nil {
			return err
		}
		s.M.Bus.Publish("agent.updated", a.ID, a.ProjectID, a)
		return writeJSON(w, s.M.AgentView(r.Context(), a))
	})
	s.handle("DELETE "+p+"/agents/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.ArchiveAgent(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("GET "+p+"/agents/{id}/messages", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		num := func(name string, min, max int) (*int, error) {
			v := q.Get(name)
			if v == "" {
				return nil, nil
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < min || (max > 0 && n > max) {
				return nil, fmt.Errorf("%w: %s must be an integer between %d and %d", core.ErrBadRequest, name, min, max)
			}
			return &n, nil
		}
		after, err := num("after_seq", 0, 1<<62)
		if err != nil {
			return err
		}
		before, err := num("before_seq", 0, 1<<62)
		if err != nil {
			return err
		}
		limit, err := num("limit", 1, 500)
		if err != nil {
			return err
		}
		if limit == nil {
			a := 0
			if after != nil {
				a = *after
			}
			ms, _, err := s.M.DB.MessagePage(r.Context(), r.PathValue("id"), &a, before, 0)
			if err != nil {
				return err
			}
			return writeJSON(w, ms)
		}
		ms, more, err := s.M.DB.MessagePage(r.Context(), r.PathValue("id"), after, before, *limit)
		if err != nil {
			return err
		}
		w.Header().Set("X-Has-More-Before", strconv.FormatBool(more))
		return writeJSON(w, ms)
	})
	s.handle("GET "+p+"/agents/{id}/cat-messages", func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("id")
		if _, err := s.M.DB.GetAgent(r.Context(), id); err != nil {
			return err
		}
		q := r.URL.Query()
		kind := q.Get("kind")
		if kind != "" && !store.CatMessageKinds[kind] {
			return core.ErrBadRequest
		}
		limit := 50
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 200 {
				return core.ErrBadRequest
			}
			limit = n
		}
		items, err := s.M.DB.ListCatMessages(r.Context(), id, q.Get("with"), kind, q.Get("before"), limit+1)
		if err != nil {
			return err
		}
		more := len(items) > limit
		if more {
			items = items[:limit]
		}
		return writeJSON(w, map[string]any{"items": items, "has_more": more})
	})
	s.handle("POST "+p+"/agents/{id}/messages", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Text        string
			Attachments []string
			Assignment  *core.AssignmentSpec `json:"assignment"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SendAssigned(r.Context(), r.PathValue("id"), in.Text, in.Attachments, in.Assignment); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("POST "+p+"/agents/{id}/cancel", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := s.M.DB.GetAgent(r.Context(), r.PathValue("id")); err != nil {
			return err
		}
		s.M.Cancel(r.PathValue("id"))
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("GET "+p+"/agents/{id}/changes", func(w http.ResponseWriter, r *http.Request) error {
		l, err := s.M.AgentChangeLayers(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, l)
	})
	s.handle("GET "+p+"/agents/{id}/diff", func(w http.ResponseWriter, r *http.Request) error {
		path := r.URL.Query().Get("path")
		d, err := s.M.AgentDiffLayer(r.Context(), r.PathValue("id"), path, r.URL.Query().Get("layer"))
		if err != nil {
			return err
		}
		u, trunc, total := gitx.CapDiff(d, gitx.MaxDiffBytes)
		return writeJSON(w, map[string]any{"path": path, "unified": u, "truncated": trunc, "total_bytes": total})
	})
	s.handle("POST "+p+"/agents/{id}/commit", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Message string }
		bind(r, &in)
		ok, err := s.M.CommitAgent(r.Context(), r.PathValue("id"), in.Message)
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"committed": ok})
	})
	s.handle("POST "+p+"/agents/{id}/merge", func(w http.ResponseWriter, r *http.Request) error {
		merged, err := s.M.MergeAgent(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"merged": merged, "nothing_to_merge": !merged})
	})
	s.handle("POST "+p+"/agents/{id}/pr", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Title, Body string }
		bind(r, &in)
		url, err := s.M.OpenPR(r.Context(), r.PathValue("id"), in.Title, in.Body)
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]string{"url": url})
	})
	s.handle("POST "+p+"/agents/{id}/terminal", func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.M.DB.GetAgent(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		if a.WorktreePath == "" {
			return core.ErrBadRequest
		}
		env, err := s.M.AccountEnv(r.Context(), a.AccountID, false)
		if err != nil {
			return err
		}
		id, err := s.M.StartShell(env, a.WorktreePath, "sh")
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]string{"ws": "/ws/pty/" + id, "id": id})
	})

	// tasks
	s.handle("GET "+p+"/agents/{id}/context", func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.M.AgentContext(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, v)
	})
	s.handle("GET "+p+"/agents/{id}/tasks", func(w http.ResponseWriter, r *http.Request) error {
		ts, err := s.M.DB.ListTasks(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, s.M.DecorateTasks(ts))
	})
	s.handle("GET "+p+"/tasks", func(w http.ResponseWriter, r *http.Request) error {
		states := []string{"queued", "running"}
		if q := r.URL.Query().Get("state"); q != "" {
			states = strings.Split(q, ",")
		}
		ts, err := s.M.DB.TasksInStates(r.Context(), states)
		if err != nil {
			return err
		}
		return writeJSON(w, s.M.DecorateTasks(ts))
	})
	s.handle("GET "+p+"/node/task-slots", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.TaskSlots())
	})
	s.handle("GET "+p+"/settings/task-limits", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, map[string]int{"heavy_slots": s.M.HeavySlots()})
	})
	s.handle("PUT "+p+"/settings/task-limits", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			HeavySlots int `json:"heavy_slots"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetHeavySlots(r.Context(), in.HeavySlots); err != nil {
			return err
		}
		return writeJSON(w, map[string]int{"heavy_slots": s.M.HeavySlots()})
	})
	s.handle("GET "+p+"/settings/worker", func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, s.M.WorkerConfig())
	})
	s.handle("PUT "+p+"/settings/worker", func(w http.ResponseWriter, r *http.Request) error {
		var in core.WorkerConfig
		if err := bind(r, &in); err != nil {
			return err
		}
		c, err := s.M.SetWorkerConfig(r.Context(), in)
		if err != nil {
			return err
		}
		return writeJSON(w, c)
	})
	s.handle("GET "+p+"/projects/{id}/snapshot-exclude", func(w http.ResponseWriter, r *http.Request) error {
		l := s.M.SnapshotExclude(r.Context(), r.PathValue("id"))
		if l == nil {
			l = []string{}
		}
		return writeJSON(w, map[string]any{"exclude": l})
	})
	s.handle("PUT "+p+"/projects/{id}/snapshot-exclude", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Exclude []string `json:"exclude"`
		}
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.SetSnapshotExclude(r.Context(), r.PathValue("id"), in.Exclude); err != nil {
			return err
		}
		return writeJSON(w, map[string]any{"exclude": in.Exclude})
	})
	s.handle("POST "+p+"/tasks/{id}/retry", func(w http.ResponseWriter, r *http.Request) error {
		t, err := s.M.RetryTask(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, s.M.DecorateTasks([]store.Task{t})[0])
	})
	s.handle("GET "+p+"/tasks/{id}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := s.M.DB.GetTask(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		return writeJSON(w, s.M.DecorateTasks([]store.Task{t})[0])
	})
	s.handle("GET "+p+"/tasks/{id}/output", func(w http.ResponseWriter, r *http.Request) error {
		since, _ := strconv.Atoi(r.URL.Query().Get("since"))
		t, err := s.M.DB.GetTask(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		out, cur, err := s.M.DB.TaskOutput(r.Context(), t.ID, since)
		if err != nil {
			return err
		}
		return writeJSON(w, map[string]any{"output": string(out), "next": cur, "cursor": cur, "state": t.State, "exit_code": t.ExitCode})
	})
	s.handle("POST "+p+"/tasks/{id}/input", func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Text string }
		if err := bind(r, &in); err != nil {
			return err
		}
		if err := s.M.TaskInput(r.PathValue("id"), in.Text); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
	s.handle("POST "+p+"/tasks/{id}/stop", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.M.StopTask(r.PathValue("id")); err != nil {
			return err
		}
		return writeJSON(w, map[string]bool{"ok": true})
	})
}

var _ = store.Now
