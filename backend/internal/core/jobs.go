package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Worker side of explicit placement (docs/work-nodes.md W-B): a paired node submits a job (a command plus an exact
// snapshot of a cat's worktree); this node runs it in a disposable workspace and serves output and state back.

const (
	workerKey         = "worker" // node-local setting {"enabled", "projects", "heavy_slots"}
	maxJobBundleBytes = 5 << 20  // the bundle travels inline in a signed call (8 MiB cap, base64)
	maxJobOutputBytes = 32 << 20
	defaultJobTimeout = 30 * time.Minute
	maxJobTimeout     = 24 * time.Hour
	jobOutputPage     = 256 << 10
	jobRetention      = 24 * time.Hour
	jobIDLen          = 64
)

var jobIDRE = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// WorkerConfig is the opt-in of this node to run jobs of paired nodes.
type WorkerConfig struct {
	Enabled    bool     `json:"enabled"`
	Projects   []string `json:"projects"`
	HeavySlots int      `json:"heavy_slots,omitempty"`
}

func (m *Manager) WorkerConfig() WorkerConfig {
	var c WorkerConfig
	if raw, err := m.DB.GetSetting(context.Background(), workerKey); err == nil {
		json.Unmarshal([]byte(raw), &c)
	}
	if c.Projects == nil {
		c.Projects = []string{}
	}
	c.HeavySlots = m.HeavySlots() // inbound jobs share the node's heavy slots with local tasks
	return c
}

func (m *Manager) SetWorkerConfig(ctx context.Context, c WorkerConfig) (WorkerConfig, error) {
	if c.HeavySlots != 0 { // an alias of the node-wide limit (PUT /settings/task-limits): jobs and local tasks share it
		if err := m.SetHeavySlots(ctx, c.HeavySlots); err != nil {
			return c, err
		}
	}
	c.HeavySlots = 0
	if c.Projects == nil {
		c.Projects = []string{}
	}
	for _, p := range c.Projects {
		if _, err := m.DB.GetProject(ctx, p); err != nil {
			return c, badf("unknown project %q", p)
		}
	}
	b, _ := json.Marshal(c)
	if err := m.DB.SetSetting(ctx, workerKey, string(b)); err != nil {
		return c, err
	}
	return m.WorkerConfig(), nil
}

// WorkerCaps is what a node advertises in node.capabilities.worker (nil when it is not a worker).
func (m *Manager) WorkerCaps() *WorkerAdvert {
	c := m.WorkerConfig()
	if !c.Enabled {
		return nil
	}
	_, running, queued := m.hq.positions()
	return &WorkerAdvert{Enabled: true, Projects: c.Projects, SlotsFree: max(0, c.HeavySlots-running), Queued: queued}
}

// WorkerAdvert is the worker part of a node's capabilities. Its keys are in sorted order (it replaced a map).
type WorkerAdvert struct {
	Enabled   bool     `json:"enabled"`
	Projects  []string `json:"projects"`
	Queued    int      `json:"queued"`
	SlotsFree int      `json:"slots_free"`
}

// JobRequest is POST /mesh/jobs.
type JobRequest struct {
	JobID       string `json:"job_id"`
	Project     string `json:"project"`
	BaseHead    string `json:"base_head"`
	Snapshot    string `json:"snapshot"`
	Dirty       int    `json:"dirty"`
	Bundle      string `json:"bundle"` // base64 git bundle of base_head..snapshot
	Command     string `json:"command"`
	Cwd         string `json:"cwd"`
	TimeoutSecs int    `json:"timeout_secs"`
}

// JobView is GET /mesh/jobs/{id}.
type JobView struct {
	store.Job
	Chunks  []store.JobChunk `json:"chunks"`
	LastSeq int              `json:"last_seq"`
	More    bool             `json:"more"`
}

type jobRun struct {
	cancel    func()
	cancelled bool
}

func jobDir(m *Manager, id string) string { return filepath.Join(m.Cfg.DataDir, "jobs", id) }

// SubmitJob accepts a job from a paired node. Idempotent on JobID: a repeat returns the existing job and never
// starts a second run.
func (m *Manager) SubmitJob(ctx context.Context, peer string, req JobRequest) (store.Job, error) {
	if peer == "" {
		return store.Job{}, ErrForbidden
	}
	if !jobIDRE.MatchString(req.JobID) || !shaRE.MatchString(req.BaseHead) || !shaRE.MatchString(req.Snapshot) || strings.TrimSpace(req.Command) == "" || req.Project == "" {
		return store.Job{}, badf("job_id, project, base_head, snapshot and command are required")
	}
	if j, err := m.DB.GetJob(ctx, req.JobID); err == nil {
		if j.Origin != peer {
			return store.Job{}, ErrForbidden
		}
		return j, nil
	}
	c := m.WorkerConfig()
	if !c.Enabled {
		return store.Job{}, fmt.Errorf("%w: this node is not a worker", ErrForbidden)
	}
	allowed := false
	for _, p := range c.Projects {
		allowed = allowed || p == req.Project
	}
	if !allowed {
		return store.Job{}, fmt.Errorf("%w: project not authorized on this worker", ErrForbidden)
	}
	if _, err := m.DB.GetNode(ctx, peer); err != nil {
		return store.Job{}, fmt.Errorf("%w: unknown node", ErrForbidden)
	}
	bundle, err := base64.StdEncoding.DecodeString(req.Bundle)
	if err != nil || len(bundle) == 0 {
		return store.Job{}, badf("bundle is required (base64 git bundle)")
	}
	if len(bundle) > maxJobBundleBytes {
		return store.Job{}, fmt.Errorf("%w: snapshot bundle over %d bytes", ErrTooLarge, maxJobBundleBytes)
	}
	m.DB.PruneJobs(ctx, store.Now()-int64(jobRetention/time.Millisecond))
	if err := os.MkdirAll(filepath.Join(m.Cfg.DataDir, "jobs"), 0o700); err != nil {
		return store.Job{}, err
	}
	bp := filepath.Join(m.Cfg.DataDir, "jobs", req.JobID+".bundle")
	if err := os.WriteFile(bp, bundle, 0o600); err != nil {
		return store.Job{}, err
	}
	timeout := req.TimeoutSecs
	if timeout <= 0 || time.Duration(timeout)*time.Second > maxJobTimeout {
		timeout = int(defaultJobTimeout / time.Second)
	}
	m.hook("submit", req.JobID) // test seam: a submit paused right before it is recorded
	j, created, err := m.DB.CreateJob(ctx, store.Job{ID: req.JobID, Origin: peer, ProjectID: req.Project, BaseHead: req.BaseHead, Snapshot: req.Snapshot,
		Dirty: req.Dirty, Command: req.Command, Cwd: req.Cwd, TimeoutSecs: timeout})
	if err != nil {
		os.Remove(bp)
		return j, err
	}
	if !created { // lost the race with an identical submit, or with a cancel that left a tombstone
		if j.State != "queued" && j.State != "running" {
			os.Remove(bp) // (a live job keeps the bundle it is about to read)
		}
		return j, nil
	}
	id := j.ID
	m.hq.add(&queuedTask{taskID: id, agentID: "node:" + peer,
		claim: func() (bool, error) { return m.DB.StartJob(context.Background(), id) },
		start: func() error {
			// registered here, under the launch lock, so a cancel never sees a running job without its runner
			jr := &jobRun{}
			m.jobMu.Lock()
			if m.jobRuns == nil {
				m.jobRuns = map[string]*jobRun{}
			}
			m.jobRuns[id] = jr
			m.jobMu.Unlock()
			go m.runJob(id, jr)
			return nil
		}})
	m.pumpHeavy()
	return m.DB.GetJob(ctx, id)
}

// failJob ends a job that never ran (workspace or snapshot problems): exit code absent, reason says why.
func (m *Manager) failJob(id, reason string) {
	m.DB.FinishJob(context.Background(), id, "lost", nil, reason)
}

func (m *Manager) runJob(id string, jr *jobRun) {
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	m.jobMu.Lock()
	jr.cancel = cancel
	pre := jr.cancelled
	m.jobMu.Unlock()
	ws := jobDir(m, id)
	defer func() {
		m.jobMu.Lock()
		delete(m.jobRuns, id)
		m.jobMu.Unlock()
		os.RemoveAll(ws)
		os.Remove(filepath.Join(m.Cfg.DataDir, "jobs", id+".bundle"))
		m.hq.release(id)
		m.pumpHeavy()
	}()
	m.hook("promoted", id)
	j, err := m.DB.GetJob(context.Background(), id) // (not ctx: a cancel must not hide the job)
	if err != nil {
		return
	}
	m.jobMu.Lock()
	pre = pre || jr.cancelled
	m.jobMu.Unlock()
	if pre {
		m.DB.FinishJob(context.Background(), id, "cancelled", nil, "cancelled before it started")
		return
	}
	src, err := m.prepareJobWorkspace(ctx, j, ws)
	if err != nil {
		m.jobMu.Lock()
		was := jr.cancelled
		m.jobMu.Unlock()
		if was {
			m.DB.FinishJob(context.Background(), id, "cancelled", nil, "cancelled")
		} else {
			m.failJob(id, err.Error())
		}
		return
	}
	m.hook("prepared", id)
	code, timedOut, runErr := m.execJob(ctx, j, ws, src)
	m.jobMu.Lock()
	wasCancelled := jr.cancelled
	m.jobMu.Unlock()
	switch {
	case wasCancelled:
		m.DB.FinishJob(context.Background(), id, "cancelled", nil, "cancelled")
	case runErr != nil:
		m.failJob(id, runErr.Error())
	case timedOut:
		c := 124
		m.DB.FinishJob(context.Background(), id, "exited", &c, fmt.Sprintf("timed out after %ds", j.TimeoutSecs))
	case ctx.Err() != nil:
		m.failJob(id, "worker stopped")
	default:
		m.DB.FinishJob(context.Background(), id, "exited", &code, "")
	}
}

// prepareJobWorkspace builds <data>/jobs/<id>/ws at the snapshot: the project replica supplies the history
// (fetched from the origin when this worker has none or lacks base_head), the bundle the snapshot itself.
func (m *Manager) prepareJobWorkspace(ctx context.Context, j store.Job, dir string) (string, error) {
	repo, err := m.workerRepo(ctx, j)
	if err != nil {
		return "", err
	}
	src := filepath.Join(dir, "ws")
	for _, d := range []string{src, filepath.Join(dir, "home"), filepath.Join(dir, "tmp")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
	}
	if _, err := gitx.Run(ctx, src, "init", "-q"); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(src, ".git", "objects", "info", "alternates"), []byte(filepath.Join(repo, "objects")+"\n"), 0o600); err != nil {
		os.MkdirAll(filepath.Join(src, ".git", "objects", "info"), 0o700)
		if err := os.WriteFile(filepath.Join(src, ".git", "objects", "info", "alternates"), []byte(filepath.Join(repo, "objects")+"\n"), 0o600); err != nil {
			return "", err
		}
	}
	bundle := filepath.Join(m.Cfg.DataDir, "jobs", j.ID+".bundle")
	if _, err := gitx.Run(ctx, src, "fetch", "-q", bundle, gitx.SnapRef(j.ID)+":refs/meowstro/snapshot"); err != nil {
		return "", fmt.Errorf("base_missing: the snapshot does not apply to this worker's history of the project (%v)", err)
	}
	if got, err := gitx.Run(ctx, src, "rev-parse", "refs/meowstro/snapshot"); err != nil || got != j.Snapshot {
		return "", errors.New("snapshot mismatch: the bundle does not hold the announced snapshot")
	}
	if _, err := gitx.Run(ctx, src, "-c", "advice.detachedHead=false", "checkout", "-q", "-f", "--detach", j.Snapshot); err != nil {
		return "", err
	}
	return src, nil
}

// workerRepo is this node's replica of the job's project with base_head in it.
func (m *Manager) workerRepo(ctx context.Context, j store.Job) (string, error) {
	p, err := m.DB.GetProject(ctx, j.ProjectID)
	if err != nil {
		return "", fmt.Errorf("base_missing: this worker does not know the project yet (sync first)")
	}
	origin, err := m.DB.GetNode(ctx, j.Origin)
	if err != nil {
		return "", err
	}
	has := func() (string, bool) {
		repo, err := m.localRepo(ctx, p.ID)
		if err != nil {
			return "", false
		}
		_, err = gitx.Run(ctx, repo, "cat-file", "-e", j.BaseHead+"^{commit}")
		return repo, err == nil
	}
	if repo, ok := has(); ok {
		return repo, nil
	}
	if _, err := m.localRepo(ctx, p.ID); err != nil { // no replica yet: clone it from the origin
		if err := m.cloneReplica(ctx, origin, p); err != nil {
			return "", fmt.Errorf("base_missing: cannot fetch the project from %s: %v", origin.Name, err)
		}
	} else if p.UpstreamKind == "none" {
		if err := m.refreshReplica(ctx, origin, p); err != nil {
			return "", fmt.Errorf("base_missing: cannot refresh the project from %s: %v", origin.Name, err)
		}
	}
	if repo, ok := has(); ok {
		return repo, nil
	}
	return "", fmt.Errorf("base_missing: commit %s is not in this worker's replica of the project", shortSha(j.BaseHead))
}

func shortSha(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// jobEnv is the scrubbed environment of a job: its own PATH, HOME and TMPDIR inside the job dir, no provider
// variables, no git credential, no node token.
func jobEnv(dir, id string) []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	return []string{"PATH=" + path, "HOME=" + filepath.Join(dir, "home"), "TMPDIR=" + filepath.Join(dir, "tmp"), "TERM=xterm-256color",
		"LANG=C.UTF-8", "CI=1", "MEOWSTRO_JOB_ID=" + id, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
}

// execJob runs the command in its own process group, mirrors the output into the job and enforces the timeout.
func (m *Manager) execJob(ctx context.Context, j store.Job, dir, src string) (code int, timedOut bool, err error) {
	cwd := resolveInside(src, j.Cwd)
	cmd := exec.Command("sh", "-c", j.Command)
	cmd.Dir = cwd
	cmd.Env = jobEnv(dir, j.ID)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	m.jobMu.Lock()
	cancelled := m.jobRuns[j.ID] != nil && m.jobRuns[j.ID].cancelled
	m.jobMu.Unlock()
	if cancelled || ctx.Err() != nil { // cancelled while the workspace was prepared: nothing is ever started
		return -1, false, errors.New("cancelled before it started")
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return 0, false, err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return 0, false, err
	}
	pw.Close()
	kill := func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	m.jobMu.Lock()
	if jr := m.jobRuns[j.ID]; jr != nil {
		jr.cancel = kill
		if jr.cancelled { // cancelled between the check and the start
			kill()
		}
	}
	m.jobMu.Unlock()
	var pmu sync.Mutex
	var pending []byte
	total := 0
	flush := func() {
		pmu.Lock()
		data := pending
		pending = nil
		pmu.Unlock()
		if len(data) > 0 {
			m.DB.AppendJobOutput(context.Background(), j.ID, data)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 32<<10)
		for {
			n, rerr := pr.Read(buf)
			if n > 0 {
				pmu.Lock()
				if total < maxJobOutputBytes {
					pending = append(pending, buf[:n]...)
					total += n
				}
				big := len(pending) > 64<<10
				pmu.Unlock()
				if big {
					flush()
				}
			}
			if rerr != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(200 * time.Millisecond)
	stopTick := make(chan struct{})
	go func() {
		for {
			select {
			case <-tick.C:
				flush()
			case <-stopTick:
				return
			}
		}
	}()
	timer := m.clk.AfterFunc(time.Duration(j.TimeoutSecs)*time.Second, func() {
		m.jobMu.Lock()
		timedOut = true
		m.jobMu.Unlock()
		kill()
	})
	go func() { // a stopped node kills its jobs
		select {
		case <-ctx.Done():
			kill()
		case <-done:
		}
	}()
	werr := cmd.Wait()
	timer.Stop()
	<-done
	pr.Close()
	tick.Stop()
	close(stopTick)
	flush()
	m.jobMu.Lock()
	to := timedOut
	m.jobMu.Unlock()
	var ee *exec.ExitError
	switch {
	case werr == nil:
		return 0, to, nil
	case errors.As(werr, &ee):
		return ee.ExitCode(), to, nil
	default:
		return -1, to, werr
	}
}

// GetJob serves GET /mesh/jobs/{id}?since=: state and the output chunks after since. Only the origin may ask.
func (m *Manager) GetJob(ctx context.Context, peer, id string, since int) (JobView, error) {
	j, err := m.DB.GetJob(ctx, id)
	if err != nil {
		return JobView{}, err
	}
	if peer == "" || j.Origin != peer {
		return JobView{}, ErrForbidden
	}
	chunks, err := m.DB.JobOutput(ctx, id, since, jobOutputPage)
	if err != nil {
		return JobView{}, err
	}
	v := JobView{Job: j, Chunks: chunks, LastSeq: since}
	if n := len(chunks); n > 0 {
		v.LastSeq = chunks[n-1].Seq
	}
	more, _ := m.DB.JobOutput(ctx, id, v.LastSeq, 1)
	v.More = len(more) > 0
	return v, nil
}

// CancelJob serves POST /mesh/jobs/{id}/cancel and returns the job once its fate is confirmed: queued jobs end
// cancelled at once; for a running job the call waits (a few seconds) for the runner to report the end, and a
// job still not ended is returned as it is (the caller must not treat that as confirmed).
func (m *Manager) CancelJob(ctx context.Context, peer, id string) (store.Job, error) {
	j, err := m.DB.GetJob(ctx, id)
	if errors.Is(err, store.ErrNotFound) && peer != "" && jobIDRE.MatchString(id) {
		// Unknown id: leave a tombstone, atomically (unique id). A submit of this id that is still on its way finds
		// the row and never starts; the caller gets a positive `cancelled`, not an absence it would have to guess from.
		j, _, err = m.DB.CreateJobTombstone(ctx, id, peer)
	}
	if err != nil {
		return j, err
	}
	if peer == "" || j.Origin != peer {
		return j, ErrForbidden
	}
	m.hq.launch.Lock() // serialized with promotion: a job is either still queued here or already has its runner
	j, err = m.DB.GetJob(ctx, id)
	if err == nil {
		switch j.State {
		case "queued":
			m.hq.remove(id)
			if ok, _ := m.DB.FinishJob(ctx, id, "cancelled", nil, "cancelled while queued"); ok {
				os.Remove(filepath.Join(m.Cfg.DataDir, "jobs", id+".bundle"))
			}
		case "running":
			m.jobMu.Lock()
			jr := m.jobRuns[id]
			if jr != nil {
				jr.cancelled = true
				if jr.cancel != nil {
					jr.cancel()
				}
			}
			m.jobMu.Unlock()
			if jr != nil {
				m.hook("cancel", id) // test seam: the runner is marked cancelled
			}
			if jr == nil { // a running row without a runner: left by a node that restarted; its process may live on
				m.DB.FinishJobLost(ctx, id, "worker restarted; the job may still be running", true)
			}
		}
	}
	m.hq.launch.Unlock()
	if err != nil {
		return j, err
	}
	for i := 0; i < 100; i++ {
		if j, err = m.DB.GetJob(ctx, id); err != nil || (j.State != "queued" && j.State != "running") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.pumpHeavy()
	return j, err
}

func (m *Manager) hook(stage, id string) {
	if m.jobHook != nil {
		m.jobHook(stage, id)
	}
}

// SetJobHook installs a test seam called while a job is promoted ("promoted", runner registered, workspace not
// built yet), right before its process would start ("prepared"), and when CancelJob has marked a running job's
// runner cancelled ("cancel").
func (m *Manager) SetJobHook(f func(stage, id string)) { m.jobHook = f }

// reapJobs settles the jobs a previous run of this node left behind. A queued job never started: lost, confirmed.
// A running one is lost but UNCONFIRMED: the node cannot prove its process group is gone (its own death does not
// kill it), so the origin is told "may still be running" and refuses to retry it. (A worker could instead record
// pid + start time and kill the orphan at start; this slice takes the simpler, safer report.)
func (m *Manager) reapJobs(ctx context.Context) {
	js, err := m.DB.ActiveJobs(ctx)
	if err != nil {
		return
	}
	for _, j := range js {
		if j.State == "running" {
			m.DB.FinishJobLost(ctx, j.ID, "worker restarted; the job may still be running", true)
		} else {
			m.DB.FinishJobLost(ctx, j.ID, "worker restarted before the job started", false)
		}
		os.RemoveAll(jobDir(m, j.ID))
		os.Remove(filepath.Join(m.Cfg.DataDir, "jobs", j.ID+".bundle"))
		slog.Warn("job lost at restart", "job", j.ID, "was", j.State)
	}
}
