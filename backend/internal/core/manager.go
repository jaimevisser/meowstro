// Package core is the node's orchestration runtime: agents, tasks, feed, projects, commands.
package core

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/dirname"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/core/coreerr"
	"github.com/jaimevisser/meowstro/backend/internal/core/deploy"
	"github.com/jaimevisser/meowstro/backend/internal/core/issuesync"
	"github.com/jaimevisser/meowstro/backend/internal/core/keepawake"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel"
	"github.com/jaimevisser/meowstro/backend/internal/mesh"
	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/seal"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Config is node-level configuration.
type Config struct {
	DataDir  string
	NodeName string
	MCPBase  string // base URL agents use to reach this node's MCP endpoint, e.g. http://127.0.0.1:7777
	// ListenAddr is the address the node's HTTP server listens on (--listen). POST /mesh/register sends it to the peer
	// as this node's URL when it is a specific non-loopback address; else no URL is sent.
	ListenAddr string
	// AdvertiseURL overrides the URL sent in POST /mesh/register. For tests only (their nodes listen on loopback): it
	// is not exposed as a flag or setting.
	AdvertiseURL string
	DockerMode   string // none | host | isolated (explicit opt-in)
	Version      string

	// LocalModelHost overrides the local model server address. For tests only: it is not exposed as a flag or setting,
	// and the server's memory settings are never configurable.
	LocalModelHost string

	// Storage layout (see internal/storage). Empty values fall back to DataDir.
	StateDir     string         // pointer file and local token
	AccountsDir  string         // provider account homes
	DefaultDir   string         // the default data location
	Configurable bool           // the data dir can be changed from the UI
	StorageError string         // last failed move
	Restart      func()         // re-executes the node (set by main)
	App          AppControl     // quits/relaunches the desktop app around a node shutdown (set by main; nil = only the node exits)
	Exit         func(code int) // ends the process after a shutdown (set by main; tests fake it)
	StartBoops   bool           // fire the node_start boops shortly after start (main sets it; tests call FireStartBoops themselves)
	// WorktreeSweeper runs the periodic worktree sweep (worktree_sweep.go; main sets it, tests call SweepWorktrees).
	WorktreeSweeper bool
	// SecretHelper is a binary with the `secret` subcommand (the node binary; main sets it). The node puts a
	// `meowstro` wrapper for it on every cat's PATH; empty = no wrapper.
	SecretHelper string
	// Clock schedules the timers tests control (task wake-ups, ask timeouts, boops, retries, grace periods;
	// see internal/core/clock). Nil is the wall clock; tests pass a *clock.Fake.
	Clock clock.Clock
	// CatLoopLimit is a test seam: the messages between two cats, without outside input, before the pair is paused.
	// 0 is the default (the CatLoopLimit constant); no setting or API sets it.
	CatLoopLimit int
	// KeepAwake starts the idle-sleep assertion while the node is busy (main sets keepawake.Caffeinate(); nil, which
	// tests leave, never asserts). The timing is on Clock.
	KeepAwake keepawake.Starter
	// GitInfoHook is a test seam: it runs at the start of every git-info refresh (gitinfo.go) with the refresh's
	// context, so a test can make one cat's git slow or blocked.
	GitInfoHook func(ctx context.Context, agentID string)
	// LookCLI finds a provider CLI for the account readiness check (RefreshAccountReadiness); nil is LookCLI. Tests
	// pass one so the result does not depend on the CLIs installed on the machine.
	LookCLI func(name string) string
	// DockerProbe is a test seam: it answers whether a docker daemon answers (the capabilities probe, RefreshCapabilities);
	// nil runs `docker info` (dockerWorks). The test nodes pass one so each start skips that subprocess.
	DockerProbe func() bool
	// InstallRunner replaces running the fixed provider install command (tests; nil runs brew for real).
	InstallRunner InstallRunner
	// DeployHooks are the restart coordinator's test seams (installer, backup, gh auth check, pid probe); a nil
	// field does the real thing (internal/core/deploy).
	DeployHooks deploy.Hooks
	// MeshDialer opens the connections of every peer call (mesh.Deps.Dialer); nil dials directly. Tests pass a
	// meshtest.Net dialer to block pairs of nodes.
	MeshDialer mesh.Dialer
	// MeshWrapTransport, if set, wraps the transport of every peer call (mesh.Deps.WrapTransport); tests record or
	// fault-inject peer calls with it.
	MeshWrapTransport func(http.RoundTripper) http.RoundTripper
	// MeshLegacyV1 is a test seam: the node behaves like one built before mesh slice R1 (no capabilities.mesh, signs
	// v1 only, refuses v2), for the mixed-version e2e tests.
	MeshLegacyV1 bool
}

// catLoopLimit is Config.CatLoopLimit, or the CatLoopLimit default when it is 0.
func (m *Manager) catLoopLimit() int {
	if m.Cfg.CatLoopLimit > 0 {
		return m.Cfg.CatLoopLimit
	}
	return CatLoopLimit
}

// Clock is the node's timer clock (Config.Clock or the wall clock).
func (m *Manager) Clock() clock.Clock { return m.clk }

// AccountsRoot is where provider account homes live.
func (c Config) AccountsRoot() string {
	if c.AccountsDir != "" {
		return c.AccountsDir
	}
	return filepath.Join(c.DataDir, "accounts")
}

// StateRoot is where the storage pointer and local token live.
func (c Config) StateRoot() string {
	if c.StateDir != "" {
		return c.StateDir
	}
	return c.DataDir
}

// Manager owns all runtime state of a node.
type Manager struct {
	watch  watchState
	jan    janitorState
	wts    worktreeSweeper
	clk    clock.Clock // Cfg.Clock or the wall clock
	Cfg    Config
	DB     *store.DB
	Bus    *events.Bus
	NodeID string
	Caps   store.Capabilities

	// termLocks holds one *sync.Mutex per canvas terminal item: EnsureCanvasTerminal gets-or-creates the
	// shell under it, so two callers (a cat's terminal_send and the user opening the card) cannot both
	// find no shell and start one each, splitting the "shared" terminal in two.
	termLocks sync.Map

	installs installState // running provider CLI installs

	readyMu sync.Mutex // serialises RefreshAccountReadiness

	// backlogLookup overrides how the authoritative backlog link of a work item is read (tests inject failures).
	backlogLookup func(ctx context.Context, workID string) (store.BacklogItem, bool, error)

	// Vault is the credential vault service (secrets, secrets tokens, access log, mask values).
	Vault *vault.Service
	// Awake holds the macOS idle-sleep assertion while a turn or task runs (keepawake.go).
	Awake *keepawake.Service
	// Issues is the issue sync service (tracker issues -> backlog items, comment write-back).
	Issues *issuesync.Service
	// Mesh is the transport for every call to a paired node (internal/mesh).
	Mesh *mesh.Client
	// Deploy is the restart coordinator (request_deploy: batch, ask, back up, install, verify on the next start).
	Deploy *deploy.Service

	// ToolsOn returns the names of the toys (Meowstro tools and built-ins) an agent can use right now; the MCP
	// server sets it so instructions are built from the same list it offers.
	ToolsOn func(ctx context.Context, a store.Agent) map[string]bool

	usageState
	kn       knowledgeState
	sy       syncState
	mu       sync.Mutex
	turns    sync.WaitGroup // one per running agent turn loop (see loop); Close waits for them
	hq       slotQueue      // heavy-task scheduler
	closed   bool           // guarded by mu: no turn loop starts after Close begins
	runners  map[string]*runner
	turnAsg  sync.Map          // agent id -> assignment id active when its current turn started ("" = none)
	tokens   map[string]string // mcp token -> agent id
	agentTok map[string]string // agent id -> mcp token
	catMu    sync.Mutex        // serialises the rate/loop checks and counters of cat messages
	waiters  map[string]chan string
	ptys     map[string]*PTY
	ptyMask  map[string]ShellMask // per shell: whose vault masks its live output (outbound.go)
	logins   map[string]*Login
	git      gitState            // cached git-derived fields per cat (gitinfo.go)
	lands    map[string]*landRun // task id -> gated landing waiting on that check task (land.go)
	key      []byte
	ident    *seal.Identity // Ed25519 + X25519 node identity (docs/sync.md stage 4b)
	kmu      sync.Mutex
	keyBad   map[string]bool // peers whose advertised key differs from the pinned one
	// announced: peers that accepted our registration since this process started (peers.go). A peer paired before it
	// created node rows for registering nodes gets one signed re-registration, which heals a one-sided pair.
	announced map[string]bool
	ctx       context.Context
	cancel    context.CancelFunc
	jobHook   func(stage, id string) // test seam: called while a job is promoted ("promoted") and before it starts ("prepared")
	taskHook  func(stage, id string) // test seam: called when a task's row is finished, local or placed ("finished"), before its exit is told
	// test seams of the turn loop: selfCmdHook runs before the loop runs a queued self command, cancelHook after
	// Cancel has cancelled the turn and before it waits for it to end
	selfCmdHook, cancelHook func()

	jobMu    sync.Mutex
	jobRuns  map[string]*jobRun
	placed   map[string]*placedRun // origin side: drivers of placed tasks
	placedMu sync.Mutex
	retryMu  sync.Mutex // serializes task retries (the unique retry_of index is the durable guard)
	// PlacedGrace is how long an unreachable worker may stay silent before a placed task ends unknown.
	placedGrace time.Duration
	Notify      func(title, body string) // optional OS notification hook
	Local       *localmodel.Service      // the on-demand local model (inert without a local-llm account)
}

// ErrBadRequest marks user errors (HTTP 400).
var ErrBadRequest = coreerr.ErrBadRequest

// ErrConflict: the request clashes with the current state (HTTP 409).
var ErrConflict = coreerr.ErrConflict

// ErrKeyChanged: a peer presents a different key than the one pinned for it (HTTP 409 key_changed).
var ErrKeyChanged = errors.New("key_changed")

// ErrForbidden: the caller is authenticated but not allowed to do this.
var ErrForbidden = coreerr.ErrForbidden

// ErrImagesUnsupported: the agent's provider cannot take images (HTTP 400, code images_unsupported).
var ErrImagesUnsupported = errors.New("images unsupported")

type imagesUnsupportedError struct{ msg string }

func (e imagesUnsupportedError) Error() string { return ErrBadRequest.Error() + ": " + e.msg }
func (e imagesUnsupportedError) Is(target error) bool {
	return target == ErrImagesUnsupported || target == ErrBadRequest
}

func badf(format string, a ...any) error { return coreerr.Badf(format, a...) }

// New creates the manager, ensuring node identity, keys and directories exist.
func New(cfg Config, db *store.DB, bus *events.Bus) (*Manager, error) {
	for _, d := range []string{filepath.Join(cfg.DataDir, "repos"), filepath.Join(cfg.DataDir, "work"), filepath.Join(cfg.DataDir, "scratch"), cfg.AccountsRoot()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	db.Clock = cfg.Clock
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{Cfg: cfg, DB: db, Bus: bus, runners: map[string]*runner{}, tokens: map[string]string{}, agentTok: map[string]string{},
		waiters: map[string]chan string{}, ptys: map[string]*PTY{}, ptyMask: map[string]ShellMask{}, ctx: ctx, cancel: cancel, clk: clock.Or(cfg.Clock)}
	var err error
	if m.key, err = loadKey(filepath.Join(cfg.DataDir, "node.key")); err != nil {
		return nil, err
	}
	if m.ident, err = seal.LoadIdentity(filepath.Join(cfg.DataDir, "node-identity")); err != nil {
		return nil, err
	}
	m.keyBad = map[string]bool{}
	m.announced = map[string]bool{}
	id, err := db.GetSetting(ctx, "node_id")
	if errors.Is(err, store.ErrNotFound) {
		id = store.NewID()
		err = db.SetSetting(ctx, "node_id", id)
	}
	if err != nil {
		return nil, err
	}
	m.NodeID = id
	m.Mesh = m.newMesh()
	m.Vault = m.newVault()
	m.Issues = m.newIssueSync()
	m.Deploy = m.newDeploy()
	m.initKeepAwake()
	if err := db.SyncInstall(ctx, id); err != nil {
		return nil, fmt.Errorf("sync install: %w", err)
	}
	m.RefreshCapabilities()
	if err := m.upsertSelf(); err != nil {
		return nil, err
	}
	// Tasks that were running when the node stopped are gone.
	if ts, err := db.RunningTasks(ctx); err == nil {
		for _, t := range ts {
			code := -1
			db.FinishTask(ctx, t.ID, "failed", &code)
		}
	}
	m.reapJobs(ctx)
	m.migrateFetchRefspecs(ctx)
	go m.ReattachPlaced()
	m.initKnowledge()
	m.initLocalModel()
	m.reconcileInterrupted(ctx)
	go m.scheduler()
	if cfg.WorktreeSweeper {
		go m.runWorktreeSweeper()
	}
	go m.watchLoop()
	// node start: messages that waited in the previous run's in-memory queue were never delivered (before anything
	// new can be queued)
	db.DropQueuedMessages(context.Background())
	go m.ResumeQueues()
	m.loadCopilotModels()
	m.loadAgyModels()
	m.loadGrokModels()
	m.firstPoll.Add(1)
	go m.usagePoller()
	go m.balanceLoop()
	// the node started cleanly on this version (migrations applied): old pre-migration backups can go
	m.Deploy.PruneBackups(ctx)
	return m, nil
}

// Close stops background work and kills task terminals.
// Close cancels every turn and waits (up to a few seconds) for the turn loops to unwind, so their temp files and
// hooks are not still writing while a caller removes the data dir.
func (m *Manager) Close() {
	m.cancel()
	if m.Local != nil {
		m.Local.Shutdown()
	}
	m.mu.Lock()
	m.closed = true
	for _, p := range m.ptys {
		p.Kill()
	}
	for _, r := range m.runners {
		r.mu.Lock()
		if r.cancel != nil {
			r.cancel()
		}
		r.mu.Unlock()
	}
	m.mu.Unlock()
	m.closeGit()
	m.closeSync(5 * time.Second)
	done := make(chan struct{})
	go func() { m.turns.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		slog.Warn("close: turns still unwinding")
	}
	m.kFlush()
	m.Awake.Close() // last: the -w child would die with the node anyway
}

// startTurnLoop reports whether a new turn loop may run; it registers the loop with turns when it may.
func (m *Manager) startTurnLoop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	m.turns.Add(1)
	return true
}

func (m *Manager) upsertSelf() error {
	caps, _ := json.Marshal(m.Caps)
	name := m.Cfg.NodeName
	if v, err := m.DB.GetSetting(m.ctx, "node_name"); err == nil && v != "" {
		name = v // renamed by the user
	}
	return m.DB.UpsertNode(m.ctx, store.Node{ID: m.NodeID, Name: name, IsSelf: true, Capabilities: caps, LastSeenAt: store.Now()})
}

// NodeCaps is a node's advertised capabilities (store.Node.capabilities): the probed environment plus the live
// worker advertisement, present while the node works for others.
type NodeCaps struct {
	store.Capabilities
	Worker *WorkerAdvert `json:"worker,omitempty"`
}

// CapsNow is Caps plus the live worker advertisement.
func (m *Manager) CapsNow() NodeCaps {
	return NodeCaps{m.Caps, m.WorkerCaps()}
}

// RefreshCapabilities probes the environment (docker mode, git, gh, browser).
func (m *Manager) RefreshCapabilities() {
	c := store.Capabilities{OS: runtime.GOOS, Arch: runtime.GOARCH}
	c.InContainer = inContainer()
	c.Git = has("git")
	c.GH = has("gh")
	c.Browser = findBrowser() != ""
	if !m.Cfg.MeshLegacyV1 {
		c.Mesh = MeshVersion
	}
	mode := m.Cfg.DockerMode
	if mode == "" || mode == "auto" {
		mode = "none"
	}
	c.Docker.Mode = mode
	switch {
	case mode == "none" && m.dockerAvailable():
		c.Docker.Detail = "docker available but not enabled for agents (use --docker=host|isolated)"
	case mode == "none" && c.InContainer:
		c.Docker.Detail = "running in a container; no docker for agents"
	case mode == "host":
		c.Docker.Detail = "agents share the host docker daemon"
	case mode == "isolated":
		c.Docker.Detail = "each agent gets its own docker daemon (DOCKER_HOST)"
	}
	m.Caps = c
	m.RefreshAccountReadiness(m.ctx) // a provider CLI may have been installed or removed since the last probe
}

func has(bin string) bool { return LookCLI(bin) != "" }

// dockerAvailable is the docker probe of RefreshCapabilities: Cfg.DockerProbe when set, else the docker CLI is found
// and `docker info` succeeds.
func (m *Manager) dockerAvailable() bool {
	if m.Cfg.DockerProbe != nil {
		return m.Cfg.DockerProbe()
	}
	return has("docker") && dockerWorks()
}

func dockerWorks() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return cliCommand(ctx, "docker", "info").Run() == nil
}

func inContainer() bool {
	if os.Getenv("MEOWSTRO_IN_CONTAINER") != "" {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if b, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := string(b)
		return strings.Contains(s, "docker") || strings.Contains(s, "kubepods") || strings.Contains(s, "containerd")
	}
	return false
}

func findBrowser() string {
	for _, b := range []string{"chromium", "chromium-browser", "google-chrome", "chrome",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"} {
		if strings.HasPrefix(b, "/") {
			if _, err := os.Stat(b); err == nil {
				return b
			}
		} else if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

// ---------- secrets (AES-GCM with a per-node key) ----------

func loadKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) == 32 {
		return b, nil
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	return k, os.WriteFile(path, k, 0o600)
}

func (m *Manager) seal(plain []byte) ([]byte, error) {
	blk, err := aes.NewCipher(m.key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, plain, nil), nil
}

func (m *Manager) open(ct []byte) ([]byte, error) {
	blk, err := aes.NewCipher(m.key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	if len(ct) < g.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}
	return g.Open(nil, ct[:g.NonceSize()], ct[g.NonceSize():], nil)
}

// ---------- accounts ----------

// secretEnv is the env var a portable token is injected as, per provider.
func secretEnv(provider string) string {
	switch provider {
	case "claude":
		return "CLAUDE_CODE_OAUTH_TOKEN"
	case "copilot", "github":
		return "COPILOT_GITHUB_TOKEN"
	case "codex":
		return "OPENAI_API_KEY"
	}
	return "MEOWSTRO_TOKEN"
}

// NewAccount creates a provider account, its home directory on this node and (optionally) a portable token.
func (m *Manager) NewAccount(ctx context.Context, a store.Account, token string) (store.Account, error) {
	if a.Label == "" && a.Provider == "ollama" {
		a.Label = "Local model" // there is no login to name it after: the add flow need not ask
	}
	if a.Provider == "" || a.Label == "" {
		return a, badf("provider and label are required")
	}
	if err := checkLocalAccount(a); err != nil {
		return a, err
	}
	if a.Protocol == "" {
		a.Protocol = map[string]string{"fake": "fake", "claude": "claude-headless", "copilot": "copilot-cli", "agy": "agy-cli", "grok": "grok-cli", "ollama": provider.LocalLLMProtocol}[a.Provider]
		if a.Protocol == "" {
			a.Protocol = "claude-headless"
		}
	}
	if a.Command == "" {
		a.Command = provider.DefaultCommand(a.Provider)
	}
	if token != "" {
		a.CredentialKind = "token"
	}
	a, err := m.DB.CreateAccount(ctx, a)
	if err != nil {
		return a, err
	}
	// accounts/<provider>-<label>/home; existing accounts keep their folder (a login's keychain credential is tied to the path)
	accDir, err := dirname.Claim(m.Cfg.AccountsRoot(), dirname.Safe(a.Provider+"-"+a.Label, "account"), "")
	if err != nil {
		return a, err
	}
	home := filepath.Join(accDir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return a, err
	}
	status := "logged_out"
	if token != "" || a.Provider == "fake" || a.Protocol == provider.LocalLLMProtocol { // the local model needs no login
		status = "ready"
	}
	if err := m.DB.SetAccountNode(ctx, a.ID, m.NodeID, home, status); err != nil {
		return a, err
	}
	if token != "" {
		ct, err := m.seal([]byte(token))
		if err != nil {
			return a, err
		}
		if err := m.DB.PutSecret(ctx, a.ID, m.NodeID, secretEnv(a.Provider), ct); err != nil {
			return a, err
		}
	}
	m.refreshAccountReadiness(ctx, a.ID) // a token account is ready only where its CLI is installed
	m.Bus.Publish("account.updated", "", "", events.AccountUpdated{AccountID: a.ID})
	return m.DB.GetAccount(ctx, a.ID)
}

// AccountHome returns the isolated HOME of an account on this node.
func (m *Manager) AccountHome(ctx context.Context, accountID string) (string, error) {
	acc, err := m.DB.GetAccount(ctx, accountID)
	if err != nil {
		return "", err
	}
	for _, n := range acc.Nodes {
		if n.NodeID == m.NodeID {
			return n.HomePath, nil
		}
	}
	return "", badf("account %q has no login on this node", acc.Label)
}

// AccountEnv builds the process environment for an account: isolated HOME plus portable secrets.
func (m *Manager) AccountEnv(ctx context.Context, accountID string, withSecrets bool) ([]string, error) {
	acc, err := m.DB.GetAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	home, err := m.AccountHome(ctx, accountID)
	if err != nil {
		return nil, err
	}
	env := []string{}
	for _, kv := range os.Environ() {
		// never leak other accounts' tokens or node settings into agent processes
		if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "MEOWSTRO_") || strings.HasPrefix(kv, "CLAUDE_CODE_OAUTH_TOKEN=") || strings.HasPrefix(kv, "HOME=") ||
			strings.HasPrefix(kv, "XDG_") || strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") || strings.HasPrefix(kv, "CODEX_HOME=") ||
			strings.HasPrefix(kv, "COPILOT_HOME=") || strings.HasPrefix(kv, "GROK_HOME=") || strings.HasPrefix(kv, "XAI_API_KEY=") {
			continue
		}
		env = append(env, kv)
	}
	// macOS keeps CLI credentials in the login keychain, which lives under the real HOME; a fake HOME makes
	// the CLI fail with "keychain cannot be found". Isolation there relies on CLAUDE_CONFIG_DIR/COPILOT_HOME instead.
	cliHome := home
	if runtime.GOOS == "darwin" && (acc.Provider == "claude" || acc.Provider == "copilot") {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			cliHome = h
		}
	}
	env = append(env, "PATH="+CLIPath(), "HOME="+cliHome, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"), "CODEX_HOME="+filepath.Join(home, ".codex"))
	if acc.Provider == "copilot" {
		// Copilot keeps sessions, config and login state under COPILOT_HOME; without it every account shares ~/.copilot.
		env = append(env, "COPILOT_HOME="+filepath.Join(home, ".copilot"))
	}
	if acc.Provider == "agy" {
		// agy stores its OAuth token in the OS keyring by default; under the account's fake HOME macOS then offers to
		// "reset" a missing login keychain. This switch (found in the binary, see docs/providers.md) forces the
		// file-based store (<home>/.gemini/antigravity-cli/antigravity-oauth-token-unified) so the keychain is never touched.
		env = append(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
	}
	if acc.Provider == "grok" {
		// Grok keeps its config, login (auth.json), sessions and trusted folders under GROK_HOME; without it every
		// account shares ~/.grok. Credentials are plain files there, not the keychain, so the fake HOME is safe.
		env = append(env, "GROK_HOME="+filepath.Join(home, ".grok"))
	}
	var extra map[string]string
	if json.Unmarshal(acc.Env, &extra) == nil {
		for k, v := range extra {
			env = append(env, k+"="+v)
		}
	}
	if withSecrets {
		secs, err := m.DB.Secrets(ctx, accountID, m.NodeID)
		if err != nil {
			return nil, err
		}
		for k, ct := range secs {
			if v, err := m.open(ct); err == nil {
				env = append(env, k+"="+string(v))
			}
		}
		// the meter node runs on its browser login (meter.go), so the CLI keeps that login fresh for the meter; the
		// synced setup-token stays the fallback while there is no browser login here
		if m.isMeterHere(acc) {
			if tok, _ := claudeBrowserToken(env); tok != "" {
				env = withoutEnv(env, "CLAUDE_CODE_OAUTH_TOKEN")
			}
		}
	}
	return env, nil
}

// ---------- usage ----------

func (m *Manager) refreshAccountUsage(accountID string) {
	if a, err := m.DB.GetAccount(m.ctx, accountID); err == nil {
		switch a.Provider {
		case "claude":
			m.RefreshClaudeUsage(m.ctx, accountID)
		case "copilot":
			m.RefreshCopilotUsage(m.ctx, accountID)
		}
	}
}

// RecordUsage adds cost to the rolling 5h and weekly windows of an account.
func (m *Manager) RecordUsage(ctx context.Context, accountID string, cost float64) {
	if _, live := m.liveUsage.Load(accountID); live {
		// real percentages come from the provider; just re-read them soon after a turn
		go func() {
			time.Sleep(3 * time.Second)
			m.refreshAccountUsage(accountID)
		}()
		return
	}
	now := store.Now()
	for w, d := range map[string]time.Duration{"5h": 5 * time.Hour, "week": 7 * 24 * time.Hour} {
		used, quota, resets, ok := m.DB.GetUsage(ctx, accountID, w)
		if !ok || resets < now {
			used, resets = 0, now+d.Milliseconds()
		}
		if quota == 0 {
			quota = m.configuredQuota(ctx, accountID, w)
		}
		m.DB.PutUsage(ctx, accountID, w, used+cost, quota, resets)
	}
	m.Bus.Publish("usage.updated", "", "", events.UsageUpdated{AccountID: accountID})
}

// configuredQuota reads quota_5h / quota_week (in USD) from the account env JSON, if set.
func (m *Manager) configuredQuota(ctx context.Context, accountID, window string) float64 {
	acc, err := m.DB.GetAccount(ctx, accountID)
	if err != nil {
		return 0
	}
	var env map[string]string
	if json.Unmarshal(acc.Env, &env) != nil {
		return 0
	}
	var q float64
	fmt.Sscan(env["MEOWSTRO_QUOTA_"+strings.ToUpper(window)], &q)
	return q
}
