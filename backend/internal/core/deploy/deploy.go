// Package deploy is the node's restart coordinator: Purrvisors ask for a deploy (request_deploy), the node batches
// the requests, asks the user once ("Restart now?") when no cat is mid-turn and the heavy queue is empty, then backs
// up the database, fast-forwards the deploy checkout and starts scripts/install-mac.sh detached; the next node start
// verifies the restart and tells every requester. See docs/architecture.md#restart-coordinator.
package deploy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/core/coreerr"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Answers of the "Restart now?" Hairball.
const (
	AnswerRestart = "Restart now"
	AnswerLater   = "Later"
)

// VerifyWait is how long a new node waits for the previous node's installer to finish (it prints the restart lines
// after the new node is already up) before it verifies anyway.
const VerifyWait = 5 * time.Minute

// ReasonMax caps a request's reason.
const ReasonMax = 500

var reSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Target is where a deploy installs from: the project's bare repo, its default branch and the checkout the
// installer runs in.
type Target struct {
	Project  string // project name, for messages
	Repo     string // the project's repo (bare) whose Branch is the local default branch land_work fast-forwards
	Branch   string
	Worktree string // the deploy checkout; created (detached) from Repo when missing
}

// InstallSpec is what the installer runs: Script (an absolute path, no shell) in Dir with exactly Env, output to
// LogPath.
type InstallSpec struct {
	Dir     string
	Script  string
	Env     []string
	LogPath string
}

// Process is a started installer. Done receives its exit (nil = exit 0) if it ends while this node still runs.
type Process struct {
	PID  int
	Done <-chan error
}

// Hooks are the test seams (core.Config.DeployHooks); a nil field does the real thing.
type Hooks struct {
	// Install starts the installer detached (own session, clean env) so it survives this node stopping.
	Install func(ctx context.Context, spec InstallSpec) (Process, error)
	// Backup writes a verified copy of the database to dst (default: VACUUM INTO, then PRAGMA integrity_check on it).
	Backup func(ctx context.Context, dst string) error
	// AuthCheck runs `gh auth status` without XDG_CONFIG_HOME; detail is shown in the result.
	AuthCheck func(ctx context.Context) (detail string, err error)
	// Alive reports whether a pid still runs (default: kill(pid, 0)).
	Alive func(pid int) bool
}

// Deps is what the service needs from the node.
type Deps struct {
	DB    *store.DB
	Clock clock.Clock
	Hooks Hooks
	// Version is the running node's version (main.version, "0.0.0-local.<short sha>" for scripts/install-mac.sh).
	Version func() string
	DataDir string // the backup goes next to meowstro.db
	LogDir  string // installer logs
	// Target resolves the deploy settings (core: deploy.project, deploy.worktree).
	Target func(ctx context.Context) (Target, error)
	// Git runs git with args (exec, no shell) and returns its trimmed stdout.
	Git func(ctx context.Context, dir string, args ...string) (string, error)
	// Idle reports whether a deploy may start now: no cat mid-turn and the heavy queue empty; why not otherwise.
	Idle func(ctx context.Context) (bool, string)
	// InstallEnv is the installer's whole environment (HOME, USER, LANG, PATH without hooks-bin, ...).
	InstallEnv func() []string
	// CatName names a cat for messages.
	CatName func(ctx context.Context, id string) string
	// Ask posts the "Restart now?" Hairball on a cat's feed without changing its status; returns the feed id.
	Ask func(ctx context.Context, agentID, title, body string, options []string) (string, error)
	// Alarm posts a loud Hairball (a failure the user must see).
	Alarm func(ctx context.Context, agentID, title, body string)
	// Purr posts a progress purr.
	Purr func(ctx context.Context, agentID, title, body string)
	// Poke wakes a cat with a notification; Note only adds it to its transcript (no turn, so it cannot delay a deploy).
	Poke func(agentID, text string)
	Note func(ctx context.Context, agentID, text string)
}

// Service is the coordinator. runMu serialises Tick, Answer and the installer's exit handling; it is a feature
// serialiser (held across store, git and Hairball calls, never while another lock is held).
type Service struct {
	d      Deps
	bootAt int64     // wall-clock unix ms (store.Now, like deploy.started_at) this process started: an installing deploy started before it belongs to the previous node
	bootCk time.Time // the same moment on the node clock, for VerifyWait
	runMu  sync.Mutex
	bg     sync.WaitGroup // the approved-run pass an answer starts and the installer-exit watchers
}

// Wait waits for the background work the service started (tests: the run after a yes, an installer's exit).
func (s *Service) Wait() { s.bg.Wait() }

// New builds the service.
func New(d Deps) *Service {
	if d.Clock == nil {
		d.Clock = clock.Real()
	}
	return &Service{d: d, bootAt: store.Now(), bootCk: d.Clock.Now()}
}

// RequestResult is the answer to request_deploy.
type RequestResult struct {
	Status  string        `json:"status"` // queued
	ID      string        `json:"id"`
	Pending int           `json:"pending"` // requests waiting for the next Hairball, this one included
	Note    string        `json:"note"`
	Last    *store.Deploy `json:"last,omitempty"` // the newest deploy, for context
}

// Request records a deploy request. Nothing runs yet: the scheduler asks the user once the node is idle.
func (s *Service) Request(ctx context.Context, agentID, reason string) (RequestResult, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return RequestResult{}, fmt.Errorf("%w: reason is required", coreerr.ErrBadRequest)
	}
	if r := []rune(reason); len(r) > ReasonMax {
		reason = string(r[:ReasonMax]) + "…"
	}
	r, err := s.d.DB.AddDeployRequest(ctx, agentID, reason)
	if err != nil {
		return RequestResult{}, err
	}
	pend, _ := s.d.DB.PendingDeployRequests(ctx)
	out := RequestResult{Status: "queued", ID: r.ID, Pending: len(pend),
		Note: "Queued. When no cat is mid-turn and the heavy queue is empty the user is asked once for all queued requests; " +
			"you are notified when the new build is verified (or fails). End your turn: a running turn holds the deploy back."}
	if open, _ := s.d.DB.DeploysIn(ctx, store.DeployAsking, store.DeployApproved, store.DeployInstalling); len(open) > 0 {
		out.Note = "Queued. A deploy is already " + open[0].State + "; requests made meanwhile are included in it (it installs the default branch tip). " +
			"You are notified with the result."
	}
	if last, err := s.d.DB.LatestDeploy(ctx); err == nil {
		out.Last = &last
	}
	return out, nil
}

// Tick runs one coordinator pass (the node scheduler calls it every few seconds): verify a deploy the previous
// node started, start an approved deploy when idle, and ask the user when requests are waiting and the node is idle.
func (s *Service) Tick(ctx context.Context) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	s.tick(ctx)
}

// TryTick is Tick unless a pass (or an answer) is already running; the scheduler uses it so passes never pile up.
func (s *Service) TryTick(ctx context.Context) {
	if !s.runMu.TryLock() {
		return
	}
	defer s.runMu.Unlock()
	s.tick(ctx)
}

func (s *Service) tick(ctx context.Context) {
	open, err := s.d.DB.DeploysIn(ctx, store.DeployAsking, store.DeployApproved, store.DeployInstalling)
	if err != nil {
		return
	}
	for _, d := range open {
		switch d.State {
		case store.DeployInstalling:
			if d.StartedAt < s.bootAt && s.readyToVerify(d) {
				s.verify(ctx, d)
			}
			return // one deploy at a time
		case store.DeployApproved:
			if ok, _ := s.d.Idle(ctx); ok {
				s.run(ctx, d)
			}
			return
		case store.DeployAsking:
			return
		}
	}
	s.maybeAsk(ctx)
}

// readyToVerify: the previous node's installer has exited (it prints the restart lines after this node started),
// or VerifyWait has passed since this node started.
func (s *Service) readyToVerify(d store.Deploy) bool {
	if s.d.Clock.Since(s.bootCk) >= VerifyWait {
		return true
	}
	return d.InstallerPID <= 0 || !s.alive(d.InstallerPID)
}

func (s *Service) alive(pid int) bool {
	if s.d.Hooks.Alive != nil {
		return s.d.Hooks.Alive(pid)
	}
	return pidAlive(pid)
}

// maybeAsk posts the "Restart now?" Hairball when a new request waits and the node is idle. It lists every pending
// request: the new ones and those put off by an earlier Later (a Later holds until someone asks again).
func (s *Service) maybeAsk(ctx context.Context) {
	fresh, err := s.d.DB.DeployRequests(ctx, "")
	if err != nil || len(fresh) == 0 {
		return
	}
	if ok, _ := s.d.Idle(ctx); !ok {
		return
	}
	pend, err := s.d.DB.PendingDeployRequests(ctx)
	if err != nil || len(pend) == 0 {
		return
	}
	version := s.d.Version()
	main, tgtErr := s.mainTip(ctx)
	title := fmt.Sprintf("Restart now? %d %s; main %s vs running %s", len(pend), plural(len(pend), "request", "requests"), short(main.sha), version)
	var body strings.Builder
	fmt.Fprintf(&body, "Deploying installs the local `%s` tip of %s from `%s` with `scripts/install-mac.sh`, which restarts the app (UI and node).\n\n",
		main.tgt.Branch, main.tgt.Project, main.tgt.Worktree)
	fmt.Fprintf(&body, "- main: `%s`\n- running: `%s`\n", short(main.sha), version)
	if tgtErr != nil {
		fmt.Fprintf(&body, "- **cannot resolve the deploy target: %v** (a yes will fail before anything is touched)\n", tgtErr)
	} else if versionMatches(version, main.sha) {
		body.WriteString("- the running node already is this commit; a restart reinstalls it\n")
	}
	fmt.Fprintf(&body, "\nRequests:\n")
	for _, r := range pend {
		fmt.Fprintf(&body, "- **%s**: %s\n", s.d.CatName(ctx, r.AgentID), r.Reason)
	}
	body.WriteString("\nBefore the install the database is backed up next to meowstro.db and integrity-checked; the next node start verifies the restart. Later keeps the requests queued until someone asks again.")
	feedID, err := s.d.Ask(ctx, pend[0].AgentID, title, body.String(), []string{AnswerRestart, AnswerLater})
	if err != nil {
		slog.Warn("deploy: could not ask", "err", err)
		return
	}
	if _, err := s.d.DB.CreateDeploy(ctx, store.Deploy{FeedID: feedID, SHA: main.sha, RunningVersion: version}); err != nil {
		slog.Warn("deploy: could not record the deploy", "err", err)
	}
}

type mainInfo struct {
	tgt Target
	sha string
}

// mainTip resolves the target and the commit its default branch points at (validated: 40 hex characters).
func (s *Service) mainTip(ctx context.Context) (mainInfo, error) {
	tgt, err := s.d.Target(ctx)
	if err != nil {
		return mainInfo{tgt: tgt}, err
	}
	if tgt.Branch == "" || strings.HasPrefix(tgt.Branch, "-") {
		return mainInfo{tgt: tgt}, fmt.Errorf("bad default branch %q", tgt.Branch)
	}
	sha, err := s.d.Git(ctx, tgt.Repo, "rev-parse", "--verify", "--end-of-options", "refs/heads/"+tgt.Branch+"^{commit}")
	if err != nil {
		return mainInfo{tgt: tgt}, fmt.Errorf("resolve %s: %w", tgt.Branch, err)
	}
	if !reSHA.MatchString(sha) {
		return mainInfo{tgt: tgt}, fmt.Errorf("resolve %s: unexpected output %q", tgt.Branch, short(sha))
	}
	return mainInfo{tgt: tgt, sha: sha}, nil
}

// Answer handles the user's answer to a deploy Hairball (dismissing it counts as Later). It reports whether feedID
// was one.
func (s *Service) Answer(ctx context.Context, feedID, answer string) bool {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	d, ok := s.d.DB.DeployByFeed(ctx, feedID)
	if !ok {
		return false
	}
	if d.State != store.DeployAsking {
		return true // already moved on (a second answer)
	}
	if answer == AnswerRestart {
		if ok, _ := s.d.DB.TransitionDeploy(ctx, d.ID, store.DeployAsking, store.DeployApproved); ok {
			_ = s.d.DB.AttachPendingDeployRequests(ctx, d.ID)
			if idle, why := s.d.Idle(ctx); !idle {
				s.tell(ctx, d, false, "The user approved the deploy; it starts as soon as the node is idle ("+why+").")
			}
			s.bg.Add(1)
			go func() { defer s.bg.Done(); s.Tick(context.WithoutCancel(ctx)) }() // runs it now when idle, outside the answering request
		}
		return true
	}
	if ok, _ := s.d.DB.TransitionDeploy(ctx, d.ID, store.DeployAsking, store.DeployLater); ok {
		d, _ = s.d.DB.GetDeploy(ctx, d.ID)
		d.FinishedAt = store.Now()
		_ = s.d.DB.UpdateDeploy(ctx, d)
		reqs, _ := s.d.DB.DeployRequests(ctx, d.ID) // they stay on it and join the next deploy (pendingWhere)
		for _, id := range requesters(reqs) {
			s.d.Poke(id, "The user said Later to the restart. Your deploy request stays queued; the user is asked again with the next request_deploy.")
		}
	}
	return true
}

// run performs an approved deploy: backup + integrity check, fast-forward the checkout, start the installer.
// Any failure before the installer starts ends the deploy failed with nothing installed.
func (s *Service) run(ctx context.Context, d store.Deploy) {
	fail := func(msg string) {
		d.State, d.Error, d.FinishedAt = store.DeployFailed, msg, store.Now()
		_ = s.d.DB.UpdateDeploy(ctx, d)
		s.alarm(ctx, d, "Deploy did not start: "+msg, msg+"\n\nNothing was installed; the running app is unchanged.")
	}
	_ = s.d.DB.AttachPendingDeployRequests(ctx, d.ID)
	m, err := s.mainTip(ctx)
	if err != nil {
		fail(err.Error())
		return
	}
	d.SHA, d.Worktree = m.sha, m.tgt.Worktree
	// 1. backup: must succeed (integrity ok) before anything else happens
	bak, err := s.backupPath(m.sha)
	if err != nil {
		fail("backup: " + err.Error())
		return
	}
	d.BackupPath = bak
	if err := s.backup(ctx, bak); err != nil {
		fail("backup failed: " + err.Error())
		return
	}
	// 2. fast-forward the deploy checkout (never discards anything: a dirty or diverged checkout stops the deploy)
	if err := s.fastForward(ctx, m.tgt, m.sha); err != nil {
		fail("deploy checkout: " + err.Error())
		return
	}
	script := filepath.Join(m.tgt.Worktree, "scripts", "install-mac.sh")
	if st, err := os.Stat(script); err != nil || st.IsDir() {
		fail("no scripts/install-mac.sh in " + m.tgt.Worktree)
		return
	}
	// 3. record before starting: the next node start finds this row and verifies it
	if err := os.MkdirAll(s.d.LogDir, 0o700); err != nil {
		fail("log dir: " + err.Error())
		return
	}
	d.LogPath = filepath.Join(s.d.LogDir, "deploy-"+d.ID+".log")
	d.State, d.StartedAt = store.DeployInstalling, store.Now()
	if err := s.d.DB.UpdateDeploy(ctx, d); err != nil {
		fail("record: " + err.Error())
		return
	}
	s.tell(ctx, d, false, fmt.Sprintf("Deploying %s now (backup %s). The app restarts; the next node start verifies it and notifies you.", short(m.sha), filepath.Base(bak)))
	if reqs, _ := s.d.DB.DeployRequests(ctx, d.ID); len(reqs) > 0 {
		s.d.Purr(ctx, reqs[0].AgentID, "Deploying "+short(m.sha), fmt.Sprintf("Installing `%s` from `%s` (running `%s`). Backup: `%s`. Log: `%s`.",
			short(m.sha), m.tgt.Worktree, s.d.Version(), bak, d.LogPath))
	}
	p, err := s.install(ctx, InstallSpec{Dir: m.tgt.Worktree, Script: script, Env: s.d.InstallEnv(), LogPath: d.LogPath})
	if err != nil {
		fail("start installer: " + err.Error())
		return
	}
	d.InstallerPID = p.PID
	_ = s.d.DB.UpdateDeploy(ctx, d)
	slog.Info("deploy: installer started", "deploy", d.ID, "sha", short(m.sha), "pid", p.PID, "log", d.LogPath)
	if p.Done != nil {
		s.bg.Add(1)
		go func() { defer s.bg.Done(); s.installerExited(d.ID, p.Done) }()
	}
}

// installerExited handles an installer that ended while this node still runs: it failed before the restart (build
// error, ...) or it finished without restarting this node. Either way the deploy failed.
func (s *Service) installerExited(id string, done <-chan error) {
	err := <-done
	ctx := context.Background()
	s.runMu.Lock()
	defer s.runMu.Unlock()
	d, gerr := s.d.DB.GetDeploy(ctx, id)
	if gerr != nil || d.State != store.DeployInstalling {
		return
	}
	msg := "the installer exited but this node was not restarted"
	if err != nil {
		msg = "the installer failed: " + err.Error()
	}
	d.State, d.Error, d.FinishedAt = store.DeployFailed, msg, store.Now()
	_ = s.d.DB.UpdateDeploy(ctx, d)
	s.alarm(ctx, d, "Deploy "+short(d.SHA)+" FAILED: "+msg, msg+".\n\nThe running app is still the old one. Last lines of the log (`"+d.LogPath+"`):\n\n```\n"+logTail(d.LogPath, 30)+"\n```")
}

// verify checks a deploy the previous node started (install log, version, schema, gh auth) and reports it.
func (s *Service) verify(ctx context.Context, d store.Deploy) {
	var checks []store.DeployCheck
	add := func(name string, ok bool, detail string) {
		checks = append(checks, store.DeployCheck{Name: name, OK: ok, Detail: detail})
	}
	// 1. the installer's own verification: "restarted node/UI: pid" lines, no FAILED
	log, lerr := os.ReadFile(d.LogPath)
	switch {
	case lerr != nil:
		add("install log", false, "cannot read "+d.LogPath+": "+lerr.Error())
	default:
		txt := string(log)
		var lines []string
		for _, l := range strings.Split(txt, "\n") {
			if strings.HasPrefix(l, "restarted node: pid") || strings.HasPrefix(l, "restarted UI: pid") {
				lines = append(lines, strings.TrimSpace(l))
			}
		}
		ok := strings.Contains(txt, "restarted node: pid") && strings.Contains(txt, "restarted UI: pid") && !strings.Contains(txt, "FAILED")
		detail := strings.Join(lines, "; ")
		if !ok {
			detail = "no clean restart in the log; last lines: " + strings.ReplaceAll(logTail(d.LogPath, 8), "\n", " | ")
		}
		add("install log", ok, detail)
	}
	// 2. the running version is the commit that was installed
	v := s.d.Version()
	add("version", versionMatches(v, d.SHA), fmt.Sprintf("running %s, installed %s", v, short(d.SHA)))
	// 3. schema_migrations is current
	if total, missing, err := s.d.DB.MigrationStatus(ctx); err != nil {
		add("schema", false, err.Error())
	} else {
		add("schema", len(missing) == 0, fmt.Sprintf("%d migrations, missing: %s", total, orNone(missing)))
	}
	// 4. gh still finds its login from the node's env
	if detail, err := s.authCheck(ctx); err != nil {
		add("gh auth", false, firstLine(err.Error()+" "+detail))
	} else {
		add("gh auth", true, firstLine(detail))
	}
	d.Checks = checks
	d.FinishedAt = store.Now()
	var report strings.Builder
	allOK := true
	for _, c := range checks {
		mark := "ok"
		if !c.OK {
			mark, allOK = "FAILED", false
		}
		fmt.Fprintf(&report, "- %s: %s (%s)\n", c.Name, mark, c.Detail)
	}
	if allOK {
		d.State = store.DeployVerified
	} else {
		d.State, d.Error = store.DeployFailed, "post-restart verification failed"
	}
	if err := s.d.DB.UpdateDeploy(ctx, d); err != nil {
		slog.Warn("deploy: could not record the verification", "err", err)
	}
	reqs, _ := s.d.DB.DeployRequests(ctx, d.ID)
	if allOK {
		s.tell(ctx, d, true, fmt.Sprintf("Deploy %s verified after the restart:\n%s", short(d.SHA), report.String()))
		if len(reqs) > 0 {
			s.d.Purr(ctx, reqs[0].AgentID, "Deployed "+short(d.SHA), "The restart is verified:\n\n"+report.String()+"\nBackup: `"+d.BackupPath+"`.")
		}
		slog.Info("deploy: verified", "deploy", d.ID, "sha", short(d.SHA))
		return
	}
	slog.Error("deploy: verification failed", "deploy", d.ID, "sha", short(d.SHA), "checks", report.String())
	s.alarm(ctx, d, "Deploy "+short(d.SHA)+" FAILED verification", "The restart after the deploy did not check out:\n\n"+report.String()+
		"\nInstaller log: `"+d.LogPath+"`. Backup from before the install: `"+d.BackupPath+"`.")
}

// tell notifies every requester of a deploy: poke (wakes them) or note (transcript only, no turn).
func (s *Service) tell(ctx context.Context, d store.Deploy, poke bool, text string) {
	reqs, _ := s.d.DB.DeployRequests(ctx, d.ID)
	for _, id := range requesters(reqs) {
		if poke {
			s.d.Poke(id, text)
		} else {
			s.d.Note(ctx, id, text)
		}
	}
}

// alarm is a failure: a loud Hairball on the first requester's feed and a poke to every requester.
func (s *Service) alarm(ctx context.Context, d store.Deploy, title, body string) {
	reqs, _ := s.d.DB.DeployRequests(ctx, d.ID)
	if len(reqs) > 0 {
		s.d.Alarm(ctx, reqs[0].AgentID, title, body)
	}
	s.tell(ctx, d, true, title+"\n\n"+body)
}

// backupPath is <data>/meowstro.db.pre-<short sha>.bak, with -2, -3, ... when it exists (never overwritten).
func (s *Service) backupPath(sha string) (string, error) {
	base := filepath.Join(s.d.DataDir, "meowstro.db.pre-"+short(sha))
	for i := 1; i < 100; i++ {
		p := base + ".bak"
		if i > 1 {
			p = fmt.Sprintf("%s-%d.bak", base, i)
		}
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
	}
	return "", fmt.Errorf("too many backups named %s*.bak", base)
}

func (s *Service) backup(ctx context.Context, dst string) error {
	if s.d.Hooks.Backup != nil {
		return s.d.Hooks.Backup(ctx, dst)
	}
	if err := s.d.DB.BackupTo(ctx, dst); err != nil {
		return err
	}
	bad, err := store.IntegrityCheck(ctx, dst)
	if err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if bad != "" {
		return fmt.Errorf("integrity check: %s", bad)
	}
	return nil
}

func (s *Service) install(ctx context.Context, spec InstallSpec) (Process, error) {
	if s.d.Hooks.Install != nil {
		return s.d.Hooks.Install(ctx, spec)
	}
	return startDetached(spec)
}

func (s *Service) authCheck(ctx context.Context) (string, error) {
	if s.d.Hooks.AuthCheck != nil {
		return s.d.Hooks.AuthCheck(ctx)
	}
	return ghAuthStatus(ctx)
}

// fastForward moves the deploy checkout to sha: creates it (detached) when missing; otherwise it must be clean and
// sha must contain its HEAD. A branch checkout is fast-forwarded with merge --ff-only, a detached one checked out.
func (s *Service) fastForward(ctx context.Context, t Target, sha string) error {
	if _, err := os.Stat(t.Worktree); errors.Is(err, os.ErrNotExist) {
		_, err := s.d.Git(ctx, t.Repo, "worktree", "add", "--detach", "--end-of-options", t.Worktree, sha)
		return err
	}
	if out, err := s.d.Git(ctx, t.Worktree, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return err
	} else if out != "" {
		return fmt.Errorf("%s has local changes; commit or clean them first", t.Worktree)
	}
	if _, err := s.d.Git(ctx, t.Worktree, "merge-base", "--is-ancestor", "HEAD", sha); err != nil {
		return fmt.Errorf("%s is not behind %s (not a fast-forward)", t.Worktree, short(sha))
	}
	if _, err := s.d.Git(ctx, t.Worktree, "symbolic-ref", "-q", "HEAD"); err == nil {
		_, err := s.d.Git(ctx, t.Worktree, "merge", "--ff-only", sha)
		return err
	}
	_, err := s.d.Git(ctx, t.Worktree, "checkout", "--detach", sha)
	return err
}

// versionMatches: scripts/install-mac.sh versions are "0.0.0-local.<git rev-parse --short HEAD>".
func versionMatches(version, sha string) bool {
	i := strings.LastIndex(version, ".")
	if i < 0 || sha == "" {
		return false
	}
	suf := version[i+1:]
	return len(suf) >= 7 && strings.HasPrefix(sha, suf)
}

func requesters(reqs []store.DeployRequest) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range reqs {
		if !seen[r.AgentID] {
			seen[r.AgentID] = true
			out = append(out, r.AgentID)
		}
	}
	return out
}

func short(sha string) string {
	if sha == "" {
		return "?"
	}
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func orNone(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return strings.Join(xs, ",")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// logTail is the last n lines of a log file ("" when unreadable).
func logTail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
