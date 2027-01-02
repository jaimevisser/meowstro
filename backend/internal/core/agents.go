package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/dirname"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	mrand "math/rand/v2"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// SpawnSpec describes a new agent or Purrvisor.
type SpawnSpec struct {
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	ProjectID  string          `json:"project_id"`
	ProjectIDs []string        `json:"project_ids"`
	AccountID  string          `json:"account_id"`
	NodeID     string          `json:"node_id"`
	Task       string          `json:"task"`
	TaskFrom   string          `json:"-"` // agent id the task comes from (a spawning Purrvisor); empty: the user
	Context    string          `json:"context"`
	Settings   json.RawMessage `json:"settings"`
	ParentID   string          `json:"parent_id"`
	Branch     string          `json:"branch"`
	AvatarSeed string          `json:"avatar_seed"`
	Model      string          `json:"model"`
	// AccountReason is why AccountID was chosen automatically (PickAccount run by the caller); it is shown with the spawn.
	AccountReason string `json:"-"`
	AccountQuiet  bool   `json:"-"` // the pick had no alternative: no feed item
	// Assignment, when set, is opened before the task is delivered; its goal defaults to Task.
	Assignment *AssignmentSpec `json:"assignment"`
	// Attachments are image attachment ids (POST /attachments) the first prompt carries, like a chat message's images.
	Attachments []string `json:"attachments"`
}

type runner struct {
	mu      sync.Mutex
	queue   []queuedPrompt
	running bool
	// finishing counts the cat's local tasks between their row going final (TasksRunning drops) and their exit
	// notification being queued: the cat has a wake turn coming, so loopBusy holds for that window.
	finishing int
	cancel    context.CancelFunc
	turn      uint64 // counts the turns started, so Cancel can tell the one it cancelled from a later one
	compact   bool   // the running turn is a /compact: nothing rides along (TakeMidTurn)
	after     string // slash command to run once the turn loop is idle (QueueSelfCommand)
	// held are turns stopped by an account usage limit with no account to switch to; holdTimer runs them again
	// when the limit resets (autoswitch.go)
	held      []queuedPrompt
	holdTimer clock.Timer
}

// SpawnAgent creates an agent (with a worktree for project agents) and optionally starts its first task.
func (m *Manager) SpawnAgent(ctx context.Context, s SpawnSpec) (store.Agent, error) {
	if s.Kind == "" {
		s.Kind = "agent"
	}
	if s.Kind != "agent" && s.Kind != "purrvisor" {
		return store.Agent{}, badf("kind must be agent or purrvisor")
	}
	opening, err := spawnAssignment(s)
	if err != nil {
		return store.Agent{}, err
	}
	if opening != nil {
		projectID := s.ProjectID
		if projectID == "" && len(s.ProjectIDs) > 0 {
			projectID = s.ProjectIDs[0]
		}
		if opening.Requirements, err = m.resolveReviewers(ctx, projectID, "", opening.Requirements); err != nil {
			return store.Agent{}, err
		}
	}
	if s.NodeID != "" && s.NodeID != m.NodeID {
		return store.Agent{}, badf("node %s is not this node; remote spawn is not available yet", s.NodeID)
	}
	var choice *store.AccountChoice
	quiet := false
	if s.AccountID == "" {
		c, err := m.PickAccount(ctx, "", s.Model)
		if err != nil {
			return store.Agent{}, err
		}
		s.AccountID, s.Model = c.AccountID, c.Model
		choice = &store.AccountChoice{AccountID: c.AccountID, Reason: c.Reason}
		quiet = c.Candidates < 2 // nothing was chosen between: no feed item
	} else if s.AccountReason != "" {
		choice = &store.AccountChoice{AccountID: s.AccountID, Reason: s.AccountReason}
		quiet = s.AccountQuiet
	}
	acc, err := m.DB.GetAccount(ctx, s.AccountID)
	if err != nil {
		return store.Agent{}, badf("unknown account")
	}
	if err := notAHarness(acc); err != nil {
		return store.Agent{}, err
	}
	ready := false
	for _, n := range acc.Nodes {
		if n.NodeID == m.NodeID && n.Status == "ready" {
			ready = true
		}
	}
	if !ready {
		return store.Agent{}, badf("account %q is not logged in on this node", acc.Label)
	}
	if len(s.Attachments) > 0 {
		task := strings.TrimSpace(s.Task)
		if task == "" || strings.HasPrefix(task, "/") || strings.HasPrefix(task, "!") {
			return store.Agent{}, badf("attachments need a task text that is not a slash command")
		}
		// checked before the agent exists: a refused image creates nothing
		if err := m.validateImages(ctx, store.Agent{SupportsImages: provider.SupportsImages(acc.Protocol)}, s.Attachments); err != nil {
			return store.Agent{}, err
		}
	}
	if s.Kind == "purrvisor" && s.ProjectID != "" {
		s.ProjectIDs = append([]string{s.ProjectID}, s.ProjectIDs...) // the primary project comes first
		s.ProjectID = ""
	}
	if s.Kind == "purrvisor" {
		if len(s.ProjectIDs) == 0 {
			return store.Agent{}, badf("a Purrvisor needs at least one project")
		}
		for _, id := range s.ProjectIDs {
			if _, err := m.DB.GetProject(ctx, id); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return store.Agent{}, badf("project %q does not exist", id)
				}
				return store.Agent{}, err
			}
		}
	}
	if s.Name == "" {
		s.Name = m.SuggestName(ctx)
	}
	// Agents without a project work in a scratch dir; a project worktree can be attached later (AttachProject).
	set := map[string]any{}
	if len(s.Settings) > 0 {
		_ = json.Unmarshal(s.Settings, &set)
	}
	if s.Model != "" {
		set["model"] = s.Model
	}
	if s.Kind == "agent" && s.ProjectID == "" {
		set["cwd"] = "scratch"
	}
	s.Settings, _ = json.Marshal(set)
	a, err := m.DB.CreateAgent(ctx, store.Agent{Name: s.Name, Kind: s.Kind, AvatarSeed: s.AvatarSeed, ProjectID: s.ProjectID, ProjectIDs: s.ProjectIDs,
		ParentID: s.ParentID, NodeID: m.NodeID, AccountID: s.AccountID, Context: s.Context, Settings: s.Settings})
	if err != nil {
		return a, err
	}
	if s.Kind == "purrvisor" {
		if a, err = m.ensurePrimaryWorktree(ctx, a); err != nil {
			m.DB.EndAgent(ctx, a.ID)
			return a, fmt.Errorf("create worktree: %w", err)
		}
	} else if s.ProjectID == "" {
		a = m.ensureScratch(a)
	}
	if s.Kind == "agent" && s.ProjectID != "" {
		if err := m.makeWorktree(ctx, a, s); err != nil {
			m.DB.EndAgent(ctx, a.ID)
			return a, fmt.Errorf("create worktree: %w", err)
		}
	}
	a, _ = m.DB.GetAgent(ctx, a.ID)
	m.index(ctx, a, "agent", a.ID, a.Name, a.Kind+" "+s.Task+" "+s.Context)
	m.Bus.Publish("agent.created", a.ID, a.ProjectID, a)
	if choice != nil {
		if !quiet {
			_, _ = m.PostFeed(ctx, FeedSpec{AgentID: a.ID, Kind: "purr", Title: a.Name + " runs on " + acc.Label, Body: "Account chosen automatically: " + choice.Reason})
		}
		a.AccountChoice = choice
	}
	task := strings.TrimSpace(s.Task)
	if opening != nil && task == "" {
		if _, err := m.OpenAssignment(ctx, a, *opening); err != nil {
			return a, err
		}
	}
	if task != "" {
		if from, err := m.DB.GetAgent(ctx, s.TaskFrom); s.TaskFrom != "" && err == nil {
			// the spawning Purrvisor's task is a cat message: the kitten's first chat message shows who sent it
			if _, err := m.SendCatMessage(ctx, CatSpec{From: from, To: a, Kind: "prompt", Text: task, Deliver: task, Assignment: opening, Attachments: s.Attachments}); err != nil {
				return a, err
			}
		} else if opening != nil {
			if err := m.SendAssigned(ctx, a.ID, task, s.Attachments, opening); err != nil {
				return a, err
			}
		} else if err := m.SendWithAttachments(ctx, a.ID, task, s.Attachments); err != nil {
			return a, err
		}
	}
	return a, nil
}

// spawnAssignment is the assignment a spawn opens: the one given, or a plain one named by the task. It is checked
// before the agent exists, so a bad spec creates nothing. A plain slash-command task opens none and runs as a command.
func spawnAssignment(s SpawnSpec) (*AssignmentSpec, error) {
	task := strings.TrimSpace(s.Task)
	var as AssignmentSpec
	switch {
	case s.Assignment != nil:
		as = *s.Assignment
		if strings.TrimSpace(as.Goal) == "" {
			as.Goal = task
		}
	case task != "":
		as = AssignmentSpec{Goal: task}
	default:
		return nil, nil
	}
	n, err := normalizeAssignment(as)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(task, "/") || strings.HasPrefix(task, "!") {
		if s.Assignment == nil {
			return nil, nil
		}
		return nil, badf("a slash command cannot carry an assignment")
	}
	return &n, nil
}

// SuggestName returns a random funny cat name that no live agent uses.
func (m *Manager) SuggestName(ctx context.Context) string {
	used := map[string]bool{}
	as, _ := m.DB.ListAgents(ctx, "", "", false)
	for _, a := range as {
		used[a.Name] = true
	}
	var free []string
	for _, n := range catNames {
		if !used[n] {
			free = append(free, n)
		}
	}
	if len(free) == 0 {
		return fmt.Sprintf("Cat-%d", len(as)+1)
	}
	return free[mrand.IntN(len(free))]
}

// effectiveModel combines the model setting with the context size ("1m" selects the 1M-token variant).
func effectiveModel(a store.Agent) string {
	model := agentSetting(a, "model")
	if model != "" && agentSetting(a, "context_size") == "1m" && !strings.HasSuffix(model, "[1m]") {
		model += "[1m]"
	}
	return model
}

// agentSetting reads a string key from the agent's settings JSON.
func agentSetting(a store.Agent, key string) string {
	var set map[string]any
	if json.Unmarshal(a.Settings, &set) != nil {
		return ""
	}
	v, _ := set[key].(string)
	return v
}

// AttachProject attaches a project-less agent to a project (creating a worktree) or detaches it ("").
// Only agents that started without a project can switch, because their provider session is tied to the scratch dir.
func (m *Manager) AttachProject(ctx context.Context, agentID, projectID string) (store.Agent, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return a, err
	}
	if a.Kind != "agent" || agentSetting(a, "cwd") != "scratch" {
		return a, badf("this agent is bound to its project; only agents started without a project can switch")
	}
	if projectID == a.ProjectID {
		return a, nil
	}
	if old, err := m.DB.AgentWorktree(ctx, agentID); err == nil {
		_ = m.DB.SetWorktreeState(ctx, old.ID, "abandoned") // directory and branch stay on disk
	}
	if projectID == "" {
		if err := m.DB.SetAgentProject(ctx, agentID, ""); err != nil {
			return a, err
		}
	} else {
		a.ProjectID = projectID
		if err := m.makeWorktree(ctx, a, SpawnSpec{}); err != nil {
			return a, err
		}
		if err := m.DB.SetAgentProject(ctx, agentID, projectID); err != nil {
			return a, err
		}
	}
	a, _ = m.DB.GetAgent(ctx, agentID)
	m.Bus.Publish("agent.updated", a.ID, a.ProjectID, a)
	return a, nil
}

func (m *Manager) makeWorktree(ctx context.Context, a store.Agent, s SpawnSpec) error {
	proj, err := m.DB.GetProject(ctx, a.ProjectID)
	if err != nil {
		return err
	}
	repo := ""
	for _, r := range proj.Replicas {
		if r.NodeID == m.NodeID {
			repo = r.RepoPath
		}
	}
	if repo == "" {
		return badf("project %q has no replica on this node", proj.Name)
	}
	branch := s.Branch
	if branch == "" {
		prefix := "agent/"
		var ps struct {
			BranchPrefix string `json:"branch_prefix"`
		}
		if json.Unmarshal(proj.Settings, &ps) == nil && ps.BranchPrefix != "" {
			prefix = ps.BranchPrefix
		}
		branch = prefix + Slug(a.Name, 20) + "-" + a.ID[len(a.ID)-6:]
		branch = strings.ToLower(branch)
	}
	pd := projectDirOf(repo)
	path, err := dirname.Claim(filepath.Join(m.Cfg.DataDir, "work", pd), DirName(a.Name), "")
	if err != nil {
		return err
	}
	base := proj.DefaultBranch
	if base == "" {
		base = gitx.DefaultBranch(ctx, repo)
	}
	// replicas made before the guard existed get it here: a cat's plain `git push origin` must not publish
	if err := gitx.GuardPush(ctx, repo); err != nil {
		slog.Warn("push guard", "repo", repo, "err", err)
	}
	sha, err := gitx.AddWorktree(ctx, repo, path, branch, base)
	if err != nil {
		os.Remove(path) // the claimed (still empty) folder
		return err
	}
	_, err = m.DB.CreateWorktree(ctx, store.Worktree{ProjectID: a.ProjectID, AgentID: a.ID, NodeID: m.NodeID, Path: path, Branch: branch, BaseRef: sha})
	if err != nil {
		return err
	}
	var ps struct {
		Setup string `json:"setup_command"`
	}
	if a.Kind == "agent" && json.Unmarshal(proj.Settings, &ps) == nil && ps.Setup != "" {
		go m.StartTask(m.ctx, a.ID, TaskSpec{Name: "setup", Command: ps.Setup, WakeOn: WakeOn{}})
	}
	return nil
}

func (m *Manager) agentCwd(a store.Agent) string {
	if a.WorktreePath == "" || agentSetting(a, "cwd") == "scratch" {
		a = m.ensureScratch(a)
	}
	dir := m.agentCwdPath(a)
	if a.WorktreePath == "" || agentSetting(a, "cwd") == "scratch" {
		os.MkdirAll(dir, 0o755)
	}
	return dir
}

// agentCwdPath is the directory a cat's provider runs in, without creating it.
func (m *Manager) agentCwdPath(a store.Agent) string {
	if a.WorktreePath != "" && agentSetting(a, "cwd") != "scratch" {
		return a.WorktreePath
	}
	if rel := agentSetting(a, "scratch_dir"); rel != "" {
		return filepath.Join(m.Cfg.DataDir, "scratch", filepath.FromSlash(rel))
	}
	return filepath.Join(m.Cfg.DataDir, "scratch", a.ID) // not named yet (see ensureScratch)
}

// ensureScratch gives a cat without a worktree its scratch folder scratch/<project>/<cat> (scratch/_no-project/<cat> without
// a project), claimed once and stored in the agent's settings as scratch_dir, so the name survives renames.
func (m *Manager) ensureScratch(a store.Agent) store.Agent {
	if agentSetting(a, "scratch_dir") != "" {
		return a
	}
	if _, err := os.Stat(filepath.Join(m.Cfg.DataDir, "scratch", a.ID)); err == nil {
		return a // legacy folder, moved by the startup migration
	}
	pd := NoProjectDir
	if a.ProjectID != "" {
		if p, err := m.DB.GetProject(m.ctx, a.ProjectID); err == nil {
			for _, r := range p.Replicas {
				if r.NodeID == m.NodeID && r.RepoPath != "" {
					pd = projectDirOf(r.RepoPath)
				}
			}
		}
	}
	dir, err := dirname.Claim(filepath.Join(m.Cfg.DataDir, "scratch", pd), DirName(a.Name), "")
	if err != nil {
		slog.Warn("scratch folder", "agent", a.ID, "err", err)
		return a
	}
	set := map[string]any{}
	_ = json.Unmarshal(a.Settings, &set)
	set["scratch_dir"] = pd + "/" + filepath.Base(dir)
	raw, _ := json.Marshal(set)
	if err := m.DB.UpdateAgent(m.ctx, a.ID, nil, nil, nil, raw); err != nil {
		slog.Warn("scratch folder: save", "agent", a.ID, "err", err)
		return a
	}
	a.Settings = raw
	return a
}

// NoProjectDir is the scratch parent of cats that have no project (purrvisors, project-less cats).
const NoProjectDir = "_no-project"

// projectDirOf is the project's folder name, taken from its stored repo path (<name>.git): the same name is used under work/ and scratch/.
func projectDirOf(repoPath string) string { return strings.TrimSuffix(filepath.Base(repoPath), ".git") }

// resolveInside joins rel to root and refuses to escape it.
func resolveInside(root, rel string) string {
	p := filepath.Join(root, rel)
	if filepath.IsAbs(rel) {
		p = filepath.Clean(rel)
	}
	if r, err := filepath.Rel(root, p); err != nil || strings.HasPrefix(r, "..") {
		return root
	}
	return p
}

// ---------- token for the per-agent MCP server ----------

// AgentToken returns (creating if needed) the MCP token of an agent.
func (m *Manager) AgentToken(agentID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.agentTok[agentID]; ok {
		return t
	}
	b := make([]byte, 24)
	rand.Read(b)
	t := hex.EncodeToString(b)
	m.agentTok[agentID] = t
	m.tokens[t] = agentID
	return t
}

// AgentForToken resolves an MCP token.
func (m *Manager) AgentForToken(token string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.tokens[token]
	return id, ok
}

func (m *Manager) mcpURL(agentID string) string {
	if m.Cfg.MCPBase == "" {
		return ""
	}
	return strings.TrimRight(m.Cfg.MCPBase, "/") + "/mcp/" + m.AgentToken(agentID)
}

// ---------- messaging and turns ----------

func (m *Manager) runnerFor(id string) *runner {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runners[id]
	if r == nil {
		r = &runner{}
		m.runners[id] = r
	}
	return r
}

// Send records a user message and queues it for the agent (slash commands and !shell are handled first).
func (m *Manager) Send(ctx context.Context, agentID, text, source string) error {
	return m.send(ctx, agentID, text, nil, source, "")
}

// Image limits for chat messages.
const (
	MaxChatImages     = 5
	MaxChatImageBytes = 5 << 20
)

var chatImageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// SendWithAttachments is the user's message to an agent with optional images (attachment ids from POST /attachments).
func (m *Manager) SendWithAttachments(ctx context.Context, agentID, text string, attachments []string) error {
	return m.send(ctx, agentID, text, attachments, "user", "")
}

// validateImages checks the attachments of a chat message against the limits and the agent's provider.
func (m *Manager) validateImages(ctx context.Context, a store.Agent, ids []string) error {
	if len(ids) > MaxChatImages {
		return badf("at most %d images per message", MaxChatImages)
	}
	if !a.SupportsImages {
		return imagesUnsupportedError{"this agent's provider cannot take images"}
	}
	for _, id := range ids {
		att, err := m.DB.GetAttachment(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return badf("unknown attachment %q", id)
		}
		if err != nil {
			return err
		}
		mt, _, perr := mime.ParseMediaType(att.Mime)
		if perr != nil || !chatImageTypes[mt] {
			return badf("attachment %q is %q: only png, jpeg, gif and webp images are accepted", id, att.Mime)
		}
		if len(att.Data) > MaxChatImageBytes {
			return badf("attachment %q is larger than %d MB", id, MaxChatImageBytes>>20)
		}
	}
	return nil
}

// send queues a user message. asgID is the assignment a structured message opens ("" for none); its turn binds to it.
func (m *Manager) send(ctx context.Context, agentID, text string, attachments []string, source, asgID string) error {
	text = strings.TrimSpace(text)
	if text == "" && len(attachments) == 0 {
		return badf("empty message")
	}
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return err
	}
	if a.NodeID != m.NodeID { // a replica: only its owner runs it
		return &ReplicaError{OwnerID: a.NodeID, OwnerName: a.NodeName}
	}
	if a.EndedAt != 0 {
		return badf("agent has ended")
	}
	if source == "user" && (strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!")) {
		handled, err := m.HandleCommand(ctx, a, text) // slash commands ignore attachments
		if handled || err != nil {
			return err
		}
	}
	if err := m.validateImages(ctx, a, attachments); err != nil {
		return err
	}
	blocks := []map[string]any{}
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	for _, id := range attachments {
		blocks = append(blocks, map[string]any{"type": "image", "attachment_id": id})
	}
	m.addMessage(ctx, a, "user", blocks)
	if text == "" {
		text = "See the attached image(s)."
	}
	if source == "user" {
		m.DB.ResetCatPairs(ctx, agentID, "") // the user wrote to this cat: outside input for its loop counters
	}
	m.enqueueWith(agentID, text, attachments, asgID)
	return nil
}

// Poke delivers a system notification to an agent (queued if it is mid-turn).
func (m *Manager) Poke(agentID, text string) {
	a, err := m.DB.GetAgent(m.ctx, agentID)
	if err != nil || a.EndedAt != 0 || a.NodeID != m.NodeID {
		return
	}
	m.addMessage(m.ctx, a, "system", []map[string]any{{"type": "text", "text": text}})
	m.enqueue(agentID, "[meowstro notification] "+text)
}

// SystemNote adds a system message to the transcript without prompting the agent.
func (m *Manager) SystemNote(ctx context.Context, a store.Agent, text string) {
	m.addMessage(ctx, a, "system", []map[string]any{{"type": "text", "text": text}})
}

func (m *Manager) session(ctx context.Context, agentID string) (store.Session, error) {
	s, err := m.DB.LatestSession(ctx, agentID)
	if errors.Is(err, store.ErrNotFound) {
		return m.DB.CreateSession(ctx, agentID)
	}
	return s, err
}

func (m *Manager) addMessage(ctx context.Context, a store.Agent, role string, content any) {
	m.addMessageFrom(ctx, a, role, content, "")
}

// addMessageFrom stores a transcript message, attributed to another cat when fromAgentID is set.
func (m *Manager) addMessageFrom(ctx context.Context, a store.Agent, role string, content any, fromAgentID string) (store.Message, bool) {
	s, err := m.session(ctx, a.ID)
	if err != nil {
		return store.Message{}, false
	}
	msg, err := m.storeMessage(ctx, a, s.ID, role, content, fromAgentID, "")
	if err != nil {
		return store.Message{}, false
	}
	m.Bus.Publish("message.created", a.ID, a.ProjectID, msg)
	return msg, true
}

type queuedPrompt struct {
	text   string
	images []string // attachment ids
	asgID  string   // structured assignment this prompt opens or runs under ("" for plain)
	workID string   // work queue item this prompt dispatches ("" for none): acknowledged when its turn starts
	// startedAt identifies which dispatch of the item the prompt belongs to (see store.AckWorkDispatch)
	startedAt int64
	msgID     string // transcript row whose delivery is tracked (store.Message.Delivery), "" for none
	// midTurn, when set, lets the prompt be delivered inside a running turn: it is the fenced text attached to the
	// result of the cat's next Meowstro tool call (see TakeMidTurn). Only an answer to the cat's own question and
	// a plain prompt from its live supervisor get one.
	midTurn string
	// switched marks the re-run of a turn after an automatic account switch: it never switches again (autoswitch.go)
	switched bool
}

func (m *Manager) enqueue(agentID, prompt string) { m.enqueueWith(agentID, prompt, nil, "") }

// enqueueWith queues a prompt with images and its assignment; plain queued prompts are merged into one turn, a
// structured one (see takeBatch) runs alone.
func (m *Manager) enqueueWith(agentID, prompt string, images []string, asgID string) {
	m.enqueuePrompt(agentID, queuedPrompt{text: prompt, images: images, asgID: asgID})
}

// enqueuePrompt queues one prompt and starts the turn loop when it is not running. false when the cat does not run
// on this node (nothing is queued).
func (m *Manager) enqueuePrompt(agentID string, q queuedPrompt) bool {
	if !m.isLocalAgent(m.ctx, agentID) { // a replica never runs here
		return false
	}
	r := m.runnerFor(agentID)
	r.mu.Lock()
	r.queue = append(r.queue, q)
	start := !r.running
	r.running = true
	r.mu.Unlock()
	if start && m.startTurnLoop() {
		go m.loop(agentID, r)
		m.Awake.Poke()
	}
	return true
}

// TakeMidTurn removes the queued prompts that may be delivered inside the running turn (see queuedPrompt.midTurn)
// and returns their fenced texts, to be attached to the result of the cat's current Meowstro tool call. Removal
// under the runner lock is the claim: a prompt is delivered exactly once, here or by the turn loop, never both,
// and two concurrent tool calls never both carry it.
func (m *Manager) TakeMidTurn(ctx context.Context, agentID string) []string {
	m.mu.Lock()
	r := m.runners[agentID]
	m.mu.Unlock()
	if r == nil {
		return nil
	}
	// fail closed: without the cat its values cannot be masked, so nothing rides along (the turn loop delivers the
	// prompt, masked like its stored row)
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return nil
	}
	k := m.catMask(ctx, a)
	var texts, ids []string
	r.mu.Lock()
	if r.running && !r.compact { // an MCP call only comes from a running turn; an idle loop has nothing queued anyway
		keep := r.queue[:0]
		for _, q := range r.queue {
			if q.midTurn == "" {
				keep = append(keep, q)
				continue
			}
			texts = append(texts, k.String(q.midTurn)) // outbound: the provider gets the masked text, as the stored row
			ids = append(ids, q.msgID)
		}
		clear(r.queue[len(keep):])
		r.queue = keep
	}
	r.mu.Unlock()
	m.markDelivered(ctx, ids, "mid_turn")
	return texts
}

// markDelivered moves queued transcript rows to their delivery state and tells clients (message.updated).
func (m *Manager) markDelivered(ctx context.Context, ids []string, delivery string) {
	for _, id := range ids {
		if id == "" {
			continue
		}
		if ok, err := m.DB.SetMessageDelivery(ctx, id, delivery); err != nil || !ok {
			continue
		}
		if msg, err := m.DB.GetMessage(ctx, id); err == nil {
			a, _ := m.DB.GetAgent(ctx, msg.AgentID)
			m.Bus.Publish("message.updated", msg.AgentID, a.ProjectID, msg)
		}
	}
}

func (m *Manager) loop(agentID string, r *runner) {
	defer m.turns.Done()
	defer m.Awake.Poke() // the loop is no longer busy (keepawake.go)
	for {
		r.mu.Lock()
		if len(r.queue) == 0 && r.after != "" {
			// running stays true: a message that arrives now is queued behind the command, never cancelled by it
			cmd := r.after
			r.after = ""
			r.mu.Unlock()
			if m.selfCmdHook != nil {
				m.selfCmdHook()
			}
			m.runSelfCommand(agentID, cmd)
			continue
		}
		if len(r.queue) == 0 {
			r.running = false
			r.mu.Unlock()
			// the turn's own "idle" status update was judged while this loop still counted as busy (loopBusy):
			// judge the idle boops again now that the loop really is idle
			if m.ctx.Err() == nil {
				m.evalWatchBoops(agentID)
				m.evalProjectIdleBoops()
			}
			return
		}
		batch, rest := takeBatch(r.queue)
		r.queue = rest
		// A work prompt joins the turn only if its atomic claim succeeds now (the item is still active and
		// unacknowledged); otherwise it was cancelled, blocked, completed or moved while it waited and is dropped.
		var texts, images []string
		var kept []queuedPrompt
		var lost [][2]string
		var retry []string
		acked := false
		for _, q := range batch {
			if q.workID != "" {
				// final consumption: the authoritative backlog project is checked right before the provider
				// would get the input (also covers re-delivery and restart recovery)
				if v, bl := m.backlogGate(m.ctx, agentID, q.workID); v == gateRetry {
					slog.Warn("backlog access lookup failed; message not sent (item stays dispatch_pending)", "item", q.workID)
					retry = append(retry, q.workID)
					continue
				} else if v == gateLost {
					lost = append(lost, [2]string{q.workID, bl.ProjectID})
					continue
				}
				ok, err := m.DB.AckWorkDispatch(m.ctx, q.workID, agentID, q.startedAt)
				if err != nil {
					slog.Warn("work dispatch ack failed; message not sent (item stays dispatch_pending)", "item", q.workID, "err", err)
					continue
				}
				if !ok {
					slog.Info("work dispatch dropped: item no longer active and unacknowledged", "item", q.workID)
					continue
				}
				acked = true
			}
			kept = append(kept, q)
			texts = append(texts, q.text)
			images = append(images, q.images...)
		}
		if len(lost) > 0 || len(retry) > 0 { // outside the runner lock: they cancel and dispatch
			r.mu.Unlock()
			for _, l := range lost {
				m.loseBacklogWork(m.ctx, agentID, l[0], l[1])
			}
			for _, id := range retry {
				m.retryDeliverLater(agentID, id)
			}
			r.mu.Lock()
		}
		if len(kept) == 0 { // nothing left to say: no provider turn
			r.mu.Unlock()
			continue
		}
		var delivered []string
		for _, q := range kept {
			delivered = append(delivered, q.msgID)
		}
		batch = kept
		prompt := strings.Join(texts, "\n\n")
		ctx, cancel := context.WithCancel(m.ctx) // one cancel context for the guard's reset and the prompt's turn
		r.cancel = cancel
		r.turn++
		if act, a := m.contextGuardFor(m.ctx, agentID, batch); act != guardNone {
			// between turns, never mid-turn: running stays true (loopBusy), the batch is held here (not in the
			// queue, so nothing merges into it) and a /compact turn takes no mid-turn riders (r.compact)
			r.compact = act == guardCompact
			r.mu.Unlock()
			if acked {
				m.publishWork(m.ctx, agentID)
				acked = false
			}
			m.runContextGuard(ctx, a, act)
			r.mu.Lock()
			r.compact = false
			if ctx.Err() != nil { // cancelled during the reset: the held prompt is dropped like the queue
				r.mu.Unlock()
				cancel()
				m.markDelivered(m.ctx, delivered, "dropped")
				continue
			}
		}
		r.compact = isCompact(prompt)
		r.mu.Unlock()
		if acked {
			m.publishWork(m.ctx, agentID) // the item is no longer dispatch_pending
		}
		m.markDelivered(m.ctx, delivered, "turn")
		hit := m.runTurn(ctx, agentID, prompt, images, batch[0].asgID)
		if hit != nil && ctx.Err() == nil { // between turns: the provider process is gone, running stays true
			switched := false
			for _, q := range batch {
				switched = switched || q.switched
			}
			m.onAccountLimit(agentID, r, *hit, queuedPrompt{text: prompt, images: images, asgID: batch[0].asgID}, switched)
		}
		cancel()
		r.mu.Lock()
		r.compact = false
		r.mu.Unlock()
	}
}

// runSelfCommand runs a queued "/new" or "/compact" (QueueSelfCommand) from inside the turn loop.
func (m *Manager) runSelfCommand(agentID, cmd string) {
	a, err := m.DB.GetAgent(m.ctx, agentID)
	if err != nil || a.EndedAt != 0 || m.ctx.Err() != nil {
		return
	}
	if cmd != "/new" {
		m.Send(m.ctx, agentID, cmd, "user") // queued: this loop runs it next
		return
	}
	// not through /new's handler: that cancels, and would wait for this very loop
	m.addMessage(m.ctx, a, "user", []map[string]any{{"type": "text", "text": cmd}})
	reply, err := m.freshSession(m.ctx, a)
	if err != nil {
		reply = "Error: " + err.Error()
	}
	m.SystemNote(m.ctx, a, reply)
}

// Cancel interrupts the agent's current turn and drops queued prompts. It is idempotent and always leaves a
// "working" agent idle: with no turn running (nothing to report the cancel) the status is reset here, and a turn
// that does not end within a few seconds of being cancelled is abandoned.
func (m *Manager) Cancel(agentID string) {
	r := m.runnerFor(agentID)
	r.mu.Lock()
	wasRunning := r.running
	turn := r.turn
	var dropped []string
	for _, q := range r.queue {
		dropped = append(dropped, q.msgID)
	}
	r.queue = nil
	r.after = ""
	held := len(r.held) > 0
	r.dropHeld()
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
	m.markDelivered(m.ctx, dropped, "dropped")
	if m.cancelHook != nil {
		m.cancelHook()
	}
	if wasRunning {
		for i := 0; i < cancelWaitSteps; i++ {
			r.mu.Lock()
			running, next := r.running, r.turn != turn
			r.mu.Unlock()
			if !running || next {
				return // the turn ended and set the status itself; a next turn (a message sent since) is left alone
			}
			time.Sleep(50 * time.Millisecond)
		}
		r.mu.Lock()
		r.running, r.cancel = false, nil // abandon the stuck turn
		r.mu.Unlock()
	}
	if a, err := m.DB.GetAgent(m.ctx, agentID); err == nil && a.EndedAt == 0 && (a.Status == "working" || (held && limitWaiting(a))) {
		m.SystemNote(m.ctx, a, "Turn cancelled.")
		m.setStatus(a, "idle", "cancelled")
	}
}

// limitWaiting: the cat waits for an account usage limit to reset (autoswitch.go).
func limitWaiting(a store.Agent) bool {
	return a.Status == "waiting" && strings.HasPrefix(a.StatusText, LimitStatusPrefix)
}

const cancelWaitSteps = 60 // x 50 ms

// reconcileInterrupted resets agents left "working" by a node restart: their turn died with the old process.
func (m *Manager) reconcileInterrupted(ctx context.Context) {
	as, err := m.DB.ListAgents(ctx, "", "", false)
	if err != nil {
		return
	}
	for _, a := range as {
		if (a.Status == "working" || limitWaiting(a)) && !a.Replica && a.NodeID == m.NodeID {
			m.SystemNote(ctx, a, "Interrupted by a restart.") // a turn held for an account limit is lost with it
			m.setStatus(a, "idle", "interrupted")
		}
	}
}

func (m *Manager) setStatus(a store.Agent, status, text string) {
	m.DB.SetAgentStatus(context.Background(), a.ID, status, text)
	if status == "working" && text == "" { // SetAgentStatus keeps the old text on ""; a running turn has none (not a stale "compacting")
		m.DB.SetAgentStatusText(context.Background(), a.ID, "")
	}
	m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{Status: events.Ptr(status), StatusText: events.Ptr(text)})
}

// isCompact: the prompt is the provider's /compact command, which must run as a turn of its own (the context ring
// spins for the whole turn, so merging it with queued work would keep it spinning after the compaction is done).
func isCompact(text string) bool { return strings.HasPrefix(strings.TrimSpace(text), "/compact") }

// takeBatch splits the head of the queue into the next turn: a structured prompt or a /compact runs alone (two
// briefs are never merged), and plain prompts queued together run as one turn.
func takeBatch(queue []queuedPrompt) (batch, rest []queuedPrompt) {
	n := 1
	if queue[0].asgID == "" && !isCompact(queue[0].text) {
		for n < len(queue) && queue[n].asgID == "" && !isCompact(queue[n].text) {
			n++
		}
	}
	return queue[:n], queue[n:]
}

// runTurn runs one turn. asgID is the structured assignment the turn carries ("" for plain work): the turn binds to
// it, and a fresh provider session is first given the active brief (see activeBrief).
func (m *Manager) runTurn(ctx context.Context, agentID, prompt string, imageIDs []string, asgID string) *limitHit {
	bg := context.Background()
	a, err := m.DB.GetAgent(bg, agentID)
	if err != nil || a.EndedAt != 0 || a.NodeID != m.NodeID {
		return nil
	}
	if asgID != "" {
		m.turnAsg.Store(a.ID, asgID)
	} else {
		m.noteTurnAssignment(bg, a.ID)
	}
	defer m.turnAsg.Delete(a.ID)
	acc, err := m.DB.GetAccount(bg, a.AccountID)
	if err != nil {
		m.fail(a, "account missing: "+err.Error())
		return nil
	}
	ad, err := provider.ForProtocol(acc.Protocol)
	if err != nil {
		m.fail(a, err.Error())
		return nil
	}
	if a.Kind == "purrvisor" { // primary project worktree (also for Purrvisors that predate it); never fails the turn
		if na, err := m.ensurePrimaryWorktree(bg, a); err != nil {
			slog.Warn("purrvisor worktree", "agent", a.ID, "err", err)
		} else {
			a = na
		}
	}
	env, err := m.AccountEnv(bg, a.AccountID, true)
	if err != nil {
		m.fail(a, err.Error())
		return nil
	}
	sess, err := m.session(bg, agentID)
	if err != nil {
		m.fail(a, err.Error())
		return nil
	}
	var images []provider.Image
	for _, id := range imageIDs {
		if att, err := m.DB.GetAttachment(bg, id); err == nil {
			images = append(images, provider.Image{ID: id, Mime: att.Mime, Data: att.Data})
		}
	}
	if len(images) > 0 && !provider.SupportsImages(acc.Protocol) {
		m.SystemNote(bg, a, "This agent's provider cannot take images; they were not sent.")
		images = nil
	}
	if sess.ProviderSessionID == "" && asgID == "" {
		if brief := m.activeBrief(bg, a); brief != "" {
			prompt = brief + "\n\n" + prompt
		}
	}
	if sess.RecapPending { // the first turn after an account switch: the new provider session has no memory
		prompt = m.recap(bg, a.ID, sess.ID) + prompt
	}
	env = m.withProjectCredential(bg, a, m.withAttribution(bg, a, env))
	m.ensureAttribution(bg, a)                // every turn: covers existing worktrees and a changed email
	ea := m.withDefaults(bg, a, acc.Provider) // explicit settings win over provider defaults
	spec := provider.Spec{Command: resolveCommand(acc.Command), Cwd: m.agentCwd(a), Env: env, Prompt: prompt, Images: images, ProviderSessionID: sess.ProviderSessionID,
		SystemPrompt: m.ComposeContext(bg, a), MCPURL: m.mcpURL(agentID), PermissionMode: m.permissionMode(bg, a), Model: effectiveModel(ea)}
	if acc.Provider == "claude" || acc.Provider == "copilot" {
		var missing []string
		spec.MCPServers, missing = m.agentMcpServers(bg, a)
		if len(missing) > 0 {
			m.SystemNote(bg, a, "MCP server(s) not defined on this node, skipped: "+strings.Join(missing, ", "))
		}
	}
	spec.ExcludeTools = ExcludedNativeTools(m.DisabledToys(bg, a, NativeToyIDs()), acc.Provider)
	if lvl := agentSetting(ea, "effort"); lvl != "" {
		switch acc.Provider {
		case "claude":
			spec.Env = append(spec.Env, "CLAUDE_CODE_EFFORT_LEVEL="+lvl)
		case "copilot", "agy", "grok":
			spec.Effort = lvl
		}
	}
	if a.WorktreePath != "" && agentSetting(a, "cwd") == "scratch" {
		spec.AddDirs = []string{a.WorktreePath}
	}
	if isCompact(prompt) {
		m.setStatus(a, "working", "compacting") // clients spin the context ring
	} else {
		m.setStatus(a, "working", "")
	}
	var final string
	var isErr bool
	tu := newTurnTokens()
	delta := m.delta(bg, a) // live text goes out through the sink (vault values masked)
	var compacted int64     // context size after a compaction, when the provider reports it
	err = ad.Run(ctx, spec, func(ev provider.Event) {
		switch ev.Kind {
		case provider.EvSession:
			if ev.SessionID != "" && ev.SessionID != sess.ProviderSessionID {
				sess.ProviderSessionID = ev.SessionID
				m.DB.SetProviderSession(bg, sess.ID, ev.SessionID)
			}
			if sess.RecapPending && ev.SessionID != "" { // the provider has the recap now
				sess.RecapPending = false
				m.DB.ClearRecap(bg, sess.ID)
			}
		case provider.EvText:
			delta.reset() // the whole message is stored (masked) next; a held-back tail is part of it
			m.addMessage(bg, a, "assistant", []map[string]any{{"type": "text", "text": ev.Text}})
			m.index(bg, a, "message", store.NewID(), a.Name, ev.Text)
		case provider.EvTextDelta:
			delta.push(ev.Text)
		case provider.EvToolUse:
			m.addMessage(bg, a, "tool_call", []map[string]any{{"type": "tool_use", "name": ev.Name, "input": json.RawMessage(orObj(ev.Input))}})
		case provider.EvToolResult:
			m.addToolResult(bg, a, ev.Text)
		case provider.EvUsage:
			m.RecordUsage(bg, a.AccountID, ev.CostUSD)
		case provider.EvTokens:
			tu.add(ev)
		case provider.EvCredits:
			tu.creditsSeen, tu.creditsOK, tu.nano, tu.callInput = true, ev.CreditsOK, ev.NanoAiu, ev.CallInput
		case provider.EvCompacted:
			compacted = ev.ContextTokens
			if isCompact(prompt) { // the compaction is over: stop the ring even if the turn goes on
				m.setStatus(a, "working", "")
			}
		case provider.EvDone:
			final, isErr = ev.Text, ev.IsError
		}
	})
	delta.close()
	m.recordTurnTokens(bg, a, sess, tu)
	if compacted > 0 && err == nil && !isErr && ctx.Err() == nil {
		m.setContextAfterCompact(bg, a, sess.ID, compacted)
	}
	switch {
	case ctx.Err() != nil:
		m.SystemNote(bg, a, "Turn cancelled.")
		m.setStatus(a, "idle", "cancelled")
	case err != nil || isErr:
		msg := final
		if err != nil {
			msg = err.Error()
		}
		if l, ok := provider.DetectLimit(acc.Provider, msg, m.clk.Now()); ok && !isCompact(prompt) {
			return &limitHit{acc: acc, lim: l} // the loop switches or waits (autoswitch.go), no "failed"
		}
		m.fail(a, msg)
	default:
		cur, _ := m.DB.GetAgent(bg, a.ID)
		if cur.Status == "done" {
			break // report_done was called during this turn
		}
		st := "idle"
		if m.hasOpenQuestion(bg, a.ID) {
			st = "waiting"
		}
		m.setStatus(a, st, "")
	}
	return nil
}

// setContextAfterCompact stores the post-compact context size (the turn itself reports none) and tells clients, so the
// context ring drops without waiting for the next turn.
func (m *Manager) setContextAfterCompact(ctx context.Context, a store.Agent, sessionID string, tokens int64) {
	cur, err := m.DB.GetAgent(ctx, a.ID)
	if err != nil || cur.ContextTokens == tokens {
		return
	}
	if err := m.DB.SetSessionContext(ctx, sessionID, tokens); err != nil {
		slog.Warn("set context after compact", "agent", a.ID, "err", err)
		return
	}
	m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{ContextTokens: events.Ptr(tokens)})
}

func orObj(b json.RawMessage) []byte {
	if len(b) == 0 {
		return []byte("{}")
	}
	return b
}

func (m *Manager) fail(a store.Agent, msg string) {
	m.SystemNote(context.Background(), a, "Error: "+truncate(msg, 2000))
	m.setStatus(a, "failed", truncate(msg, 200))
}

func (m *Manager) permissionMode(ctx context.Context, a store.Agent) string {
	var s struct {
		PermissionMode string `json:"permission_mode"`
	}
	if json.Unmarshal(a.Settings, &s) == nil && s.PermissionMode != "" {
		return s.PermissionMode
	}
	if a.ProjectID != "" {
		if p, err := m.DB.GetProject(ctx, a.ProjectID); err == nil && json.Unmarshal(p.Settings, &s) == nil && s.PermissionMode != "" {
			return s.PermissionMode
		}
	}
	return "bypass"
}

// ---------- lifecycle ----------

// ArchiveAgent stops an agent's work, ends it and keeps its worktree state recorded.
func (m *Manager) ArchiveAgent(ctx context.Context, id string) error {
	a, err := m.DB.GetAgent(ctx, id)
	if err != nil {
		return err
	}
	m.Cancel(id)
	m.killAgentTasks(ctx, id)
	if err := m.DB.EndAgent(ctx, id); err != nil {
		return err
	}
	m.Bus.Publish("agent.updated", id, a.ProjectID, events.AgentPatch{Status: events.Ptr("done"), Ended: events.Ptr(true)})
	return nil
}

// AgentView is the agent with its change summary (from the git-info cache, see gitinfo.go). It waits for git at
// most until ctx ends or GitInfoTimeout; then the last known summary is used.
func (m *Manager) AgentView(ctx context.Context, a store.Agent) store.Agent {
	a.Changes = m.agentChanges(ctx, a)
	a.ReadyToLand = m.ReadyToLand(a.ID)
	return a
}

// AgentViewFresh is AgentView without the GitInfoTTL cache, for decisions that must not act on stale counts
// (a kitten reporting done right after its last edit).
func (m *Manager) AgentViewFresh(ctx context.Context, a store.Agent) store.Agent {
	m.InvalidateGit(a.ID)
	return m.AgentView(ctx, a)
}

func (m *Manager) agentChanges(ctx context.Context, a store.Agent) store.Changes {
	if a.WorktreePath == "" {
		return store.Changes{}
	}
	return m.GitInfo(ctx, a).Changes
}

// ---------- git actions ----------

func (m *Manager) worktreeOf(ctx context.Context, agentID string) (store.Worktree, error) {
	wt, err := m.DB.AgentWorktree(ctx, agentID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && wt.Path == "") { // a replica's worktree row has no path
		return wt, badf("agent has no worktree")
	}
	return wt, err
}

// reviewTip is the ref work is reviewed and merged against: the project's default branch in this node's replica.
// "" when it cannot be determined (the spawn-time base is used then).
func (m *Manager) reviewTip(ctx context.Context, wt store.Worktree) string {
	proj, err := m.DB.GetProject(ctx, wt.ProjectID)
	if err != nil {
		return ""
	}
	if proj.DefaultBranch != "" {
		return proj.DefaultBranch
	}
	for _, r := range proj.Replicas {
		if r.NodeID == m.NodeID && r.RepoPath != "" {
			return gitx.DefaultBranch(ctx, r.RepoPath)
		}
	}
	return ""
}

// ReviewBranch is the name of the branch an agent's work is reviewed and merged against ("" when unknown).
func (m *Manager) ReviewBranch(ctx context.Context, agentID string) string {
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return ""
	}
	return m.reviewTip(ctx, wt)
}

func (m *Manager) AgentChanges(ctx context.Context, agentID string) ([]gitx.File, error) {
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return nil, err
	}
	files, err := gitx.EffectiveChanges(ctx, wt.Path, m.reviewTip(ctx, wt), wt.BaseRef)
	if files == nil {
		files = []gitx.File{}
	}
	return files, err
}

// AgentChangeLayers is the net changes plus the uncommitted and the committed-not-merged lists.
type AgentChangeLayers struct {
	Files       []gitx.File `json:"files"`
	Uncommitted []gitx.File `json:"uncommitted"`
	Committed   []gitx.File `json:"committed"`
}

// AgentChangeLayers computes each list from git on its own (a path can be in both layers and not in files).
func (m *Manager) AgentChangeLayers(ctx context.Context, agentID string) (AgentChangeLayers, error) {
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return AgentChangeLayers{}, err
	}
	tip := m.reviewTip(ctx, wt)
	out := AgentChangeLayers{}
	if out.Files, err = gitx.EffectiveChanges(ctx, wt.Path, tip, wt.BaseRef); err != nil {
		return out, err
	}
	if out.Uncommitted, err = gitx.UncommittedChanges(ctx, wt.Path); err != nil {
		return out, err
	}
	if out.Committed, err = gitx.CommittedChanges(ctx, wt.Path, tip, wt.BaseRef); err != nil {
		return out, err
	}
	for _, l := range []*[]gitx.File{&out.Files, &out.Uncommitted, &out.Committed} {
		if *l == nil {
			*l = []gitx.File{}
		}
	}
	return out, nil
}

// AgentDiffLayer is AgentDiff for layer all (default), uncommitted or committed.
func (m *Manager) AgentDiffLayer(ctx context.Context, agentID, path, layer string) (string, error) {
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return "", err
	}
	switch layer {
	case "", "all":
		return gitx.EffectiveDiff(ctx, wt.Path, m.reviewTip(ctx, wt), wt.BaseRef, path)
	case "uncommitted":
		return gitx.UncommittedDiff(ctx, wt.Path, path)
	case "committed":
		return gitx.CommittedDiff(ctx, wt.Path, m.reviewTip(ctx, wt), wt.BaseRef, path)
	}
	return "", badf("layer must be all, uncommitted or committed")
}

func (m *Manager) AgentDiff(ctx context.Context, agentID, path string) (string, error) {
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return "", err
	}
	return gitx.EffectiveDiff(ctx, wt.Path, m.reviewTip(ctx, wt), wt.BaseRef, path)
}

func (m *Manager) CommitAgent(ctx context.Context, agentID, msg string) (bool, error) {
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return false, err
	}
	m.InvalidateGit(agentID)
	ok, err := gitx.Commit(ctx, wt.Path, msg)
	if ok {
		if a, e := m.DB.GetAgent(ctx, agentID); e == nil {
			m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{Committed: events.Ptr(true)})
		}
	}
	return ok, err
}

// MergeAgent commits pending changes and merges the agent's branch into the project's default branch. It reports
// false (and does nothing more) when there is nothing left to merge: everything is already in the default branch.
func (m *Manager) MergeAgent(ctx context.Context, agentID string) (bool, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return false, err
	}
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return false, err
	}
	if _, err := m.CommitAgent(ctx, agentID, "Changes by "+a.Name); err != nil {
		return false, err
	}
	if files, err := m.AgentChanges(ctx, agentID); err == nil && len(files) == 0 {
		return false, nil
	}
	proj, err := m.DB.GetProject(ctx, wt.ProjectID)
	if err != nil {
		return false, err
	}
	repo := ""
	for _, r := range proj.Replicas {
		if r.NodeID == m.NodeID {
			repo = r.RepoPath
		}
	}
	if err := gitx.Merge(ctx, repo, proj.DefaultBranch, wt.Branch, m.AttributionEmail(ctx)); err != nil {
		return false, err
	}
	m.InvalidateGit(agentID)
	m.SystemNote(ctx, a, fmt.Sprintf("Merged %s into %s.", wt.Branch, proj.DefaultBranch))
	m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{Merged: events.Ptr(true)})
	return true, nil
}

// resolveCommand maps a bare CLI name to its absolute path (apps launched from Finder have a minimal PATH).
func resolveCommand(c string) string {
	if p := LookCLI(c); p != "" {
		return p
	}
	return c
}

// SetAgentProjects replaces the projects an agent may access. Every project must exist, and the project the agent
// works in (its worktree) must stay in the set.
func (m *Manager) SetAgentProjects(ctx context.Context, agentID string, projectIDs []string) error {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, id := range projectIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, err := m.DB.GetProject(ctx, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return badf("project %q does not exist", id)
			}
			return err
		}
		ids = append(ids, id)
	}
	if a.Kind == "purrvisor" && len(ids) == 0 && len(a.ProjectIDs) > 0 {
		return badf("a Purrvisor needs at least one project")
	}
	if a.ProjectID != "" && !seen[a.ProjectID] {
		return badf("%s works in project %s; change that with POST /agents/{id}/project, not project_ids", a.Name, a.ProjectID)
	}
	return m.DB.SetAgentProjects(ctx, agentID, ids, a.ProjectID)
}

// turnTokens collects one turn's usage events: one entry per model call (a call can span several stream lines).
type turnTokens struct {
	order []string
	calls map[string]*provider.Tokens
	model string
	final *provider.Tokens

	creditsSeen bool  // the provider reported credits this turn
	creditsOK   bool  // ... and says they are complete
	nano        int64 // cumulative nano AI credits of the provider session
	callInput   int64 // total input of the last model call (Copilot, when its session log gave no calls), 0 = unknown
	window      int64 // the model's context window as reported by the provider, 0 = unknown
}

func newTurnTokens() *turnTokens { return &turnTokens{calls: map[string]*provider.Tokens{}} }

func (t *turnTokens) add(ev provider.Event) {
	if ev.Tokens == nil {
		return
	}
	if ev.Final {
		t.final = ev.Tokens
		return
	}
	if _, ok := t.calls[ev.MsgID]; !ok {
		t.order = append(t.order, ev.MsgID)
	}
	t.calls[ev.MsgID] = ev.Tokens
	if ev.Model != "" {
		t.model = ev.Model
	}
	if ev.Window > 0 {
		t.window = ev.Window
	}
}

// recordTurnTokens stores the turn's totals and the last call's input as the context size; nothing reported = nothing
// stored. agent.updated goes out only when the context size changed.
func (m *Manager) recordTurnTokens(ctx context.Context, a store.Agent, sess store.Session, t *turnTokens) {
	sessionID := sess.ID
	var sum, last provider.Tokens
	switch {
	case len(t.order) > 0:
		for _, id := range t.order {
			c := t.calls[id]
			sum.Input += c.Input
			sum.Output += c.Output
			sum.CacheRead += c.CacheRead
			sum.CacheWrite += c.CacheWrite
		}
		last = *t.calls[t.order[len(t.order)-1]]
	case t.final != nil:
		sum, last = *t.final, *t.final
	case t.creditsSeen:
		// credits only (Copilot reports no per-turn tokens, only the last call's input = the context size)
		last = provider.Tokens{Input: t.callInput}
	default:
		return
	}
	cur, err := m.DB.GetAgent(ctx, a.ID)
	if err != nil {
		return
	}
	u := store.TurnUsage{AgentID: a.ID, SessionID: sessionID, Model: t.model, Input: sum.Input, Output: sum.Output, CacheRead: sum.CacheRead, CacheWrite: sum.CacheWrite, ContextWindow: t.window}
	if t.creditsSeen && t.creditsOK {
		// totalNanoAiu is cumulative for the provider session: this turn's share is the delta to the last seen value
		// (a lower value means the session restarted, so the whole figure is this turn's). Not "complete" = unknown:
		// no credits and the baseline stays, so the next complete figure covers this turn as well.
		d := t.nano - sess.CreditsNano
		if d < 0 {
			d = t.nano
		}
		c := float64(d) / 1e9
		u.Credits, u.CreditsNano = &c, t.nano
	}
	if err := m.DB.RecordTurnUsage(ctx, u, last.Context()); err != nil {
		slog.Warn("record turn usage", "agent", a.ID, "err", err)
		return
	}
	um := map[string]any{"type": "usage", "input": sum.Input, "output": sum.Output, "cache_read": sum.CacheRead,
		"cache_write": sum.CacheWrite, "context": last.Context(), "model": t.model}
	if u.Credits != nil {
		um["credits"] = *u.Credits
	}
	m.addMessage(ctx, a, "usage", []map[string]any{um})
	tok := last.Context()
	if (tok > 0 && cur.ContextTokens != tok) || (t.window > 0 && cur.ContextWindow != t.window) {
		p := events.AgentPatch{ContextTokens: events.Ptr(cur.ContextTokens)}
		if tok > 0 {
			p.ContextTokens = events.Ptr(tok)
		}
		if w := max(t.window, cur.ContextWindow); w > 0 {
			p.ContextWindow = events.Ptr(w)
		}
		m.Bus.Publish("agent.updated", a.ID, a.ProjectID, p)
	}
}

// QueueSelfCommand queues "/compact" or "/new" for the agent to run right after its current turn (and any queued
// prompts) ends. It refuses while the agent has a running task or a pending approval. Queueing twice keeps one.
func (m *Manager) QueueSelfCommand(ctx context.Context, agentID, cmd string) error {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return err
	}
	if a.TasksRunning > 0 {
		return badf("you have %d running task(s): stop them, commit and write your notes first, then call it again", a.TasksRunning)
	}
	items, _ := m.DB.ListFeed(ctx, "open")
	for _, f := range items {
		if f.AgentID == agentID && f.Kind == "approval" {
			return badf("an approval is pending: wait for it, commit and write your notes first, then call it again")
		}
	}
	r := m.runnerFor(agentID)
	r.mu.Lock()
	r.after = cmd
	r.mu.Unlock()
	return nil
}
