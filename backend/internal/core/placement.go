package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Origin side of explicit placement (docs/work-nodes.md W-B). A placed task is a task row with node_id set and no
// local process: a driver submits the job to the worker, mirrors its output and ends the task from its result.
// An outcome that cannot be learned ends `unknown` and is never retried on its own.

const defaultPlacedGrace = 2 * time.Minute

// placedRun is the live driver of a placed task.
type placedRun struct{ cancel chan struct{} }

// SetPlacedGrace changes how long an unreachable worker may stay silent before a placed task ends unknown.
func (m *Manager) SetPlacedGrace(d time.Duration) {
	m.placedMu.Lock()
	m.placedGrace = d
	m.placedMu.Unlock()
}

func (m *Manager) graceOrDefault() time.Duration {
	m.placedMu.Lock()
	defer m.placedMu.Unlock()
	if m.placedGrace <= 0 {
		return defaultPlacedGrace
	}
	return m.placedGrace
}

// placementNode resolves node (name or id). local = this node (or "local"/"").
func (m *Manager) placementNode(ctx context.Context, ref string) (n store.Node, local bool, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.EqualFold(ref, "local") {
		return n, true, nil
	}
	ns, err := m.DB.ListNodes(ctx)
	if err != nil {
		return n, false, err
	}
	var names []string
	self := false
	for _, x := range ns {
		match := x.ID == ref || strings.EqualFold(x.Name, ref)
		switch {
		case x.IsSelf:
			self = self || match
		case match && n.ID == "":
			n = x
		default:
			names = append(names, x.Name)
		}
	}
	if n.ID == "" && self {
		return n, true, nil
	}
	if n.ID == "" {
		return n, false, badf("unknown node %q (paired nodes: %s)", ref, strings.Join(names, ", "))
	}
	if n.URL == "" || n.KeyChanged {
		return n, false, badf("node %s is not usable (not paired, or its key changed)", n.Name)
	}
	if k, err := m.DB.GetNodeKey(ctx, n.ID); err != nil || !k.RegSent {
		return n, false, badf("node %s is not paired with a pinned key yet", n.Name)
	}
	return n, false, nil
}

// startPlaced creates the task row of a task pinned to node n and starts its driver.
func (m *Manager) startPlaced(ctx context.Context, a store.Agent, spec TaskSpec, n store.Node, cwd string, asgID *string, head string, dirty int) (store.Task, error) {
	if spec.WakeOn.Match != "" || spec.WakeOn.IdleSecs > 0 || spec.WakeOn.TimeoutSecs > 0 {
		return store.Task{}, badf("a placed task supports wake_on exit only")
	}
	root := m.agentCwdPath(a)
	if a.WorktreePath == "" || agentSetting(a, "cwd") == "scratch" {
		return store.Task{}, badf("placement needs a worktree; this cat works in a scratch folder")
	}
	project := m.ProjectOf(ctx, a)
	if project == "" {
		return store.Task{}, badf("placement needs a project")
	}
	rel, err := filepath.Rel(root, cwd)
	if err != nil || strings.HasPrefix(rel, "..") {
		return store.Task{}, badf("cwd must be inside the worktree")
	}
	wake, _ := json.Marshal(spec.WakeOn)
	nt := store.Task{AgentID: a.ID, Name: spec.Name, Command: spec.Command, Cwd: cwd, WakeOn: wake, Detached: spec.Detached,
		AssignmentID: asgID, HeadStart: head, DirtyStart: dirty, NodeID: n.ID, Placement: "pinned"}
	var t store.Task
	if spec.retryOf != "" { // the replacement row, the unique retry_of guard and the old task's note: one transaction
		var created bool
		if t, created, err = m.DB.CreateRetryTask(ctx, spec.retryOf, nt); err == nil && !created {
			t.NodeName = n.Name
			return t, nil // somebody else's replacement already exists: never a second one
		}
	} else {
		t, err = m.DB.CreateTask(ctx, nt)
	}
	if err != nil {
		return t, err
	}
	m.Bus.Publish("task.updated", a.ID, a.ProjectID, events.TaskUpdate{TaskID: t.ID, State: "running", NodeID: n.ID})
	m.startDriver(t, a, project, rel, n, true)
	t.NodeName = n.Name
	return t, nil
}

// buildJob snapshots the cat's worktree and wraps it in the submit body.
func (m *Manager) buildJob(ctx context.Context, t store.Task, a store.Agent, project, rel string) ([]byte, error) {
	root := m.agentCwdPath(a)
	snap, err := gitx.Snapshot(ctx, root, t.ID, m.SnapshotExclude(ctx, project))
	if err != nil {
		return nil, err
	}
	defer gitx.DropSnapshot(ctx, root, t.ID)
	path, err := gitx.SnapshotBundle(ctx, root, t.ID, snap.Base)
	if err != nil {
		return nil, err
	}
	defer os.Remove(path)
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > maxJobBundleBytes {
		return nil, fmt.Errorf("snapshot too large: %d bytes of new objects (limit %d)", st.Size(), maxJobBundleBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := m.DB.SetTaskSnapshot(ctx, t.ID, snap.Commit, snap.Base, snap.Dirty); err != nil {
		return nil, err
	}
	return json.Marshal(JobRequest{JobID: t.ID, Project: project, BaseHead: snap.Base, Snapshot: snap.Commit, Dirty: snap.Dirty,
		Bundle: base64.StdEncoding.EncodeToString(raw), Command: t.Command, Cwd: filepath.ToSlash(rel)})
}

// peerCall is one signed call to a worker (node id peer): the HTTP status and the error message of an error body.
func (m *Manager) peerCall(ctx context.Context, peer string, method, path string, body []byte, out any) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := m.peerReq(ctx, peer, method, path, body)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(http.MaxBytesReader(nil, resp.Body, 16<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		json.Unmarshal(buf.Bytes(), &e)
		msg := e.Error.Message
		if msg == "" {
			msg = resp.Status
		}
		return resp.StatusCode, msg, nil
	}
	if out != nil {
		if err := json.Unmarshal(buf.Bytes(), out); err != nil {
			return resp.StatusCode, "", fmt.Errorf("unreadable answer: %w", err)
		}
	}
	return resp.StatusCode, "", nil
}

func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// drivePlaced runs a placed task to its end. submit=false re-attaches to a job submitted before (node restart).
func (m *Manager) startDriver(t store.Task, a store.Agent, project, rel string, n store.Node, submit bool) bool {
	run := &placedRun{cancel: make(chan struct{}, 1)}
	m.placedMu.Lock()
	if m.placed == nil {
		m.placed = map[string]*placedRun{}
	}
	if m.placed[t.ID] != nil { // one driver per task
		m.placedMu.Unlock()
		return false
	}
	m.placed[t.ID] = run
	m.placedMu.Unlock()
	go m.drivePlaced(run, t, a, project, rel, n, submit)
	return true
}

func (m *Manager) drivePlaced(run *placedRun, t store.Task, a store.Agent, project, rel string, n store.Node, submit bool) {
	defer func() {
		m.placedMu.Lock()
		delete(m.placed, t.ID)
		m.placedMu.Unlock()
	}()
	ctx := m.ctx
	end := func(state string, code *int, reason string) { m.endPlaced(t.ID, n, state, code, reason) }

	var body []byte
	if submit {
		var err error
		if body, err = m.buildJob(ctx, t, a, project, rel); err != nil {
			end("failed", nil, "snapshot: "+err.Error())
			return
		}
	}
	accepted := !submit
	var firstErr time.Time
	dialFails, ambiguous, cancelReq, cancelSent := 0, false, false, false
	seq := t.RemoteSeq
	flagged := false
	for ctx.Err() == nil {
		select {
		case <-run.cancel:
			cancelReq = true
		default:
		}
		var err error
		wait := 250 * time.Millisecond
		switch {
		case cancelReq && !cancelSent:
			var st int
			var old store.Job
			if st, _, err = m.peerCall(ctx, n.ID, "POST", "/mesh/jobs/"+t.ID+"/cancel", nil, &old); err == nil {
				cancelSent = true
				if st == 404 { // no tombstone support: nothing is confirmed, so nothing is claimed
					end("unknown", nil, fmt.Sprintf("worker %s could not confirm the cancel (unknown job); the job may still arrive", n.Name))
					return
				}
				if st >= 300 {
					end("unknown", nil, fmt.Sprintf("worker %s refused the cancel (%d); the job may still run", n.Name, st))
					return
				}
				accepted = true // the job (or its tombstone) exists now: the poll reports the positive state
			}
		case !accepted:
			var st int
			var msg string
			if st, msg, err = m.peerCall(ctx, n.ID, "POST", "/mesh/jobs", body, nil); err == nil {
				switch {
				case st < 300:
					accepted = true
				case st >= 500:
					err = fmt.Errorf("worker answered %d: %s", st, msg)
					ambiguous = true
				default:
					end("failed", nil, fmt.Sprintf("worker %s refused the job: %s", n.Name, msg))
					return
				}
			}
		default:
			var v JobView
			var st int
			var msg string
			path := fmt.Sprintf("/mesh/jobs/%s?since=%d", t.ID, seq)
			if st, msg, err = m.peerCall(ctx, n.ID, "GET", path, nil, &v); err == nil {
				switch {
				case st == 404:
					end("unknown", nil, fmt.Sprintf("worker %s does not know this job (restarted or pruned)", n.Name))
					return
				case st >= 500:
					err = fmt.Errorf("worker answered %d: %s", st, msg)
				case st >= 300:
					end("failed", nil, fmt.Sprintf("worker %s: %s", n.Name, msg))
					return
				default:
					for _, c := range v.Chunks {
						m.taskChunk(ctx, a, t, c.Data)
					}
					seq = v.LastSeq
					m.DB.SetTaskRemoteSeq(ctx, t.ID, seq)
					if !v.More {
						switch v.State {
						case "exited":
							state := "exited"
							if v.ExitCode != nil && *v.ExitCode != 0 {
								state = "failed"
							}
							end(state, v.ExitCode, v.Reason)
							return
						case "cancelled":
							end("killed", nil, "")
							return
						case "lost":
							end("unknown", nil, fmt.Sprintf("worker %s lost the job: %s", n.Name, v.Reason))
							return
						}
					} else {
						wait = 0
					}
				}
			}
		}
		if err != nil {
			if firstErr.IsZero() {
				firstErr = time.Now()
			}
			switch {
			case !accepted && isDialError(err):
				// "Nothing ran" is only true while no submit can have reached the worker
				if dialFails++; dialFails >= 3 && !ambiguous {
					end("failed", nil, fmt.Sprintf("worker %s unreachable: %v. Nothing ran.", n.Name, err))
					return
				}
			case !accepted && !isDialError(err):
				ambiguous = true
			}
			if time.Since(firstErr) > m.graceOrDefault() {
				if !accepted && !ambiguous {
					end("failed", nil, fmt.Sprintf("worker %s unreachable: %v. Nothing ran.", n.Name, err))
				} else {
					end("unknown", nil, fmt.Sprintf("lost contact with worker %s (%v); the job may have run or may still run", n.Name, err))
				}
				return
			}
			if accepted && !flagged {
				flagged = true
				m.DB.SetTaskReason(ctx, t.ID, fmt.Sprintf("worker %s unreachable since %s", n.Name, firstErr.Format("15:04:05")))
				m.Bus.Publish("task.updated", t.AgentID, a.ProjectID, events.TaskUpdate{TaskID: t.ID, State: "running", Reason: "worker unreachable"})
			}
			wait = 500 * time.Millisecond
		} else if !firstErr.IsZero() {
			firstErr, dialFails = time.Time{}, 0
			if flagged {
				flagged = false
				m.DB.SetTaskReason(ctx, t.ID, "")
			}
		}
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-run.cancel:
				cancelReq = true
			case <-ctx.Done():
			}
		}
	}
}

// endPlaced finishes a placed task once and tells the cat.
func (m *Manager) endPlaced(taskID string, n store.Node, state string, code *int, reason string) {
	ctx := context.Background()
	t, err := m.DB.GetTask(ctx, taskID)
	if err != nil || t.State != "running" {
		return
	}
	a, _ := m.DB.GetAgent(ctx, t.AgentID)
	if a.ID != "" { // the origin's own state at the end, recorded before the task shows as ended: a check passes
		// only if the cat's tree still is what was snapshotted
		h, d := m.revisionNow(ctx, a)
		m.DB.SetTaskEndRevision(ctx, t.ID, h, d)
	}
	// As for a local task (launchTask): from the finished row (TasksRunning drops) until the cat's wake is queued,
	// runner.finishing keeps loopBusy true, and task.updated goes out only after the wake, so no idle boop judges
	// the cat idle in between.
	r := m.runnerFor(t.AgentID)
	r.mu.Lock()
	r.finishing++
	r.mu.Unlock()
	done := func() {
		r.mu.Lock()
		r.finishing--
		r.mu.Unlock()
	}
	ok, err := m.DB.FinishPlacedTask(ctx, taskID, state, code, reason)
	if err != nil || !ok {
		done()
		return
	}
	if t, err = m.DB.GetTask(ctx, taskID); err != nil {
		done()
		return
	}
	if m.taskHook != nil {
		m.taskHook("finished", t.ID)
	}
	m.tellPlacedEnd(ctx, t, n, state, code, reason)
	done()
	payload := events.TaskUpdate{TaskID: t.ID, State: state, NodeID: n.ID, ExitCode: code, Reason: reason}
	m.Bus.Publish("task.updated", t.AgentID, a.ProjectID, payload)
	m.publishAssignment(ctx, t.AgentID, a.ProjectID, t.AssignmentID)
	if t.AssignmentID != nil && state != "exited" {
		m.maybeEscalate(ctx, a, *t.AssignmentID)
	}
}

// tellPlacedEnd queues the cat's wake for the end of a placed task, as its wake_on and outcome ask.
func (m *Manager) tellPlacedEnd(ctx context.Context, t store.Task, n store.Node, state string, code *int, reason string) {
	var w WakeOn
	json.Unmarshal(t.WakeOn, &w)
	ran := ""
	if t.Snapshot != "" {
		ran = fmt.Sprintf(" on %s against snapshot %s (%d uncommitted files)", n.Name, shortSha(t.Snapshot), t.SnapshotDirty)
	}
	switch state {
	case "exited", "failed":
		if code == nil { // never ran
			m.Poke(t.AgentID, fmt.Sprintf("Background task %q (%s) could not run on %s: %s", t.Name, t.ID, n.Name, reason))
		} else if w.Exit != nil && *w.Exit {
			m.Poke(t.AgentID, fmt.Sprintf("Background task %q (%s) finished with exit code %d%s.\nLast output:\n%s\n(Use task_output with task_id=%s for more.)",
				t.Name, t.ID, *code, ran, m.lastOutput(ctx, t.ID), t.ID))
		}
	case "unknown":
		m.Poke(t.AgentID, fmt.Sprintf("Background task %q (%s) has an UNKNOWN outcome%s: %s. It was not retried; retry it explicitly (POST /tasks/%s/retry) if running it again is safe.", t.Name, t.ID, ran, reason, t.ID))
	}
}

func (m *Manager) lastOutput(ctx context.Context, taskID string) string {
	out, _, _ := m.DB.TaskOutput(ctx, taskID, 0)
	return lastLines(StripANSI(string(out)), 40)
}

// stopPlaced asks the worker to cancel; the driver ends the task when the worker reports it.
func (m *Manager) stopPlaced(t store.Task) error {
	m.placedMu.Lock()
	run := m.placed[t.ID]
	m.placedMu.Unlock()
	if run == nil {
		return badf("task is not running")
	}
	select {
	case run.cancel <- struct{}{}:
	default:
	}
	return nil
}

// RetryTask runs a placed task whose outcome is unknown (or that failed) again, as a new task. The old job is first
// cancelled on its worker and must be CONFIRMED over (never guessed). The replacement row is created together with
// its retry_of link in one transaction before anything is dispatched; the unique index on retry_of makes a repeated,
// stale or concurrent retry return that same replacement (and resume its dispatch if it never got that far).
func (m *Manager) RetryTask(ctx context.Context, taskID string) (store.Task, error) {
	m.retryMu.Lock()
	defer m.retryMu.Unlock()
	t, err := m.DB.GetTask(ctx, taskID) // read only after the lock: never a stale view
	if err != nil {
		return t, err
	}
	if t.NodeID == "" || (t.State != "unknown" && t.State != "failed") {
		return t, fmt.Errorf("%w: only an unknown or failed placed task can be retried", ErrConflict)
	}
	n, err := m.DB.GetNode(ctx, t.NodeID)
	if err != nil {
		return t, err
	}
	if nt, err := m.DB.RetryReplacement(ctx, t.ID); err == nil { // retried before: the same replacement, dispatched if needed
		m.resumePlaced(ctx, nt)
		nt.NodeName = n.Name
		return nt, nil
	}
	if t.Snapshot != "" { // a job may exist on the worker: it must be confirmed over before another runs
		var old store.Job
		st, msg, err := m.peerCall(ctx, n.ID, "POST", "/mesh/jobs/"+t.ID+"/cancel", nil, &old)
		switch {
		case err != nil:
			return t, fmt.Errorf("%w: cannot confirm the old job on %s (%v); retry when it is reachable", ErrConflict, n.Name, err)
		case st == 404: // a worker without tombstones: an absence proves nothing (the submit may still be on its way)
			return t, fmt.Errorf("%w: worker %s cannot confirm the old job (it answered \"unknown job\"); not retried", ErrConflict, n.Name)
		case st >= 300:
			return t, fmt.Errorf("%w: worker %s refused to confirm the old job: %s", ErrConflict, n.Name, msg)
		case old.State == "lost" && old.Unconfirmed:
			return t, fmt.Errorf("%w: worker %s restarted; the old job may still be running there; not retried", ErrConflict, n.Name)
		case old.State != "cancelled" && old.State != "exited" && old.State != "lost":
			return t, fmt.Errorf("%w: the old job on %s is still %s; not retried", ErrConflict, n.Name, old.State)
		}
	}
	var w WakeOn
	json.Unmarshal(t.WakeOn, &w)
	return m.StartTask(ctx, t.AgentID, TaskSpec{Name: t.Name, Command: t.Command, Cwd: t.Cwd, WakeOn: w, Detached: t.Detached, Node: t.NodeID, retryOf: t.ID})
}

// resumePlaced dispatches a placed task whose row exists but whose job was never submitted (no snapshot recorded,
// no driver): a replacement created just before a crash. Safe to repeat: the job id is the task id, and a driver
// is started at most once per task.
func (m *Manager) resumePlaced(ctx context.Context, t store.Task) {
	if t.State != "running" || t.NodeID == "" || t.Snapshot != "" {
		return
	}
	a, err := m.DB.GetAgent(ctx, t.AgentID)
	if err != nil {
		return
	}
	n, err := m.DB.GetNode(ctx, t.NodeID)
	if err != nil {
		return
	}
	rel, err := filepath.Rel(m.agentCwdPath(a), t.Cwd)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	m.startDriver(t, a, m.ProjectOf(ctx, a), rel, n, true)
}

// ReattachPlaced resumes (at node start; exported so a test can run it without a restart) the drivers of placed tasks that were running when the node stopped. A task whose job was
// never submitted fails; the others poll their job (the worker keeps running it).
func (m *Manager) ReattachPlaced() {
	ctx := m.ctx
	ts, err := m.DB.RemoteTasks(ctx)
	if err != nil {
		return
	}
	for _, t := range ts {
		n, err := m.DB.GetNode(ctx, t.NodeID)
		if err != nil {
			m.endPlaced(t.ID, store.Node{ID: t.NodeID, Name: t.NodeID}, "unknown", nil, "the worker is no longer paired")
			continue
		}
		if t.Snapshot == "" {
			if t.RetryOf != "" { // a replacement created just before the stop: its dispatch resumes (nothing was submitted)
				m.resumePlaced(ctx, t)
				continue
			}
			m.endPlaced(t.ID, n, "failed", nil, "this node restarted before the job was submitted. Nothing ran.")
			continue
		}
		a, err := m.DB.GetAgent(ctx, t.AgentID)
		if err != nil {
			continue
		}
		m.startDriver(t, a, "", "", n, false)
	}
}

// SnapshotExclude is the project's extra snapshot exclude list (node-local setting snapshot_exclude.<project>).
func (m *Manager) SnapshotExclude(ctx context.Context, project string) []string {
	var l []string
	if raw, err := m.DB.GetSetting(ctx, "snapshot_exclude."+project); err == nil {
		json.Unmarshal([]byte(raw), &l)
	}
	return l
}

// SetSnapshotExclude replaces the project's extra snapshot excludes (git pathspec globs, e.g. "secrets/").
func (m *Manager) SetSnapshotExclude(ctx context.Context, project string, l []string) error {
	if _, err := m.DB.GetProject(ctx, project); err != nil {
		return err
	}
	if len(l) > 200 {
		return badf("at most 200 patterns")
	}
	b, _ := json.Marshal(l)
	return m.DB.SetSetting(ctx, "snapshot_exclude."+project, string(b))
}
