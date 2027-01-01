package core

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// deliveryProviderNative marks context the provider loads from disk itself (repo files, provider memory).
const deliveryProviderNative = "provider-native"

// toolSet answers "does this agent have toy X" for the text builders. It is the effective set (see
// Manager.ToolsOn), so the instructions never mention a toy the agent cannot use.
type toolSet func(names ...string) bool

// allToys is used when no resolver is wired (no MCP server): every toy counts as on.
func allToys(...string) bool { return true }

// lines keeps the non-empty parts, one per line.
func lines(parts ...string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}

func when(ok bool, text string) string {
	if ok {
		return text
	}
	return ""
}

// baseInstructions is the base layer for an agent with the toys `has` reports. A missing capability gets a
// fallback ("ask your supervisor") instead of a directive the agent could not follow.
func baseInstructions(has toolSet) string {
	var longRun string
	switch {
	case has("task_start") && has("task_output"):
		longRun = "- Never block, sleep or poll on long-running commands (builds, tests, dev servers): start them with task_start, then continue or end your turn; Meowstro notifies you on exit or trigger. Read results with task_output."
	case has("task_start"):
		longRun = "- Never block, sleep or poll on long-running commands (builds, tests, dev servers): start them with task_start, then continue or end your turn; Meowstro notifies you on exit or trigger."
	default:
		longRun = "- You cannot start background tasks. Do not run long-running commands (builds, tests, dev servers) yourself: ask_user for your supervising Purrvisor (else the user) to run them and report the result, then continue from that."
	}
	var progress string
	switch {
	case has("post_purr") && has("screenshot"):
		progress = " Share progress or screenshots with post_purr;"
	case has("post_purr"):
		progress = " Share progress with post_purr;"
	}
	ask := "- Nobody approves your commands or edits; just do the work. Unsure about a decision: ask_user (a supervising Purrvisor answers, else the user; the answer arrives as a notification)." + progress + " call report_done when finished."
	var work string
	canGit := has("builtin_shell") || has("terminal_send") || has("task_start")
	publish := when(canGit && has("push_branch"), " A plain `git push origin` is refused on purpose; publish with push_branch or open_pr.")
	switch {
	case canGit && has("checkpoint"):
		work = "- Work only in your worktree. Commit with normal git; checkpoint saves work in progress." + publish
	case canGit:
		work = "- Work only in your worktree. Commit with normal git." + publish
	default:
		work = "- Work only in your worktree. You cannot run git commands: ask_user for your supervising Purrvisor (else the user) to commit or run any git step for you, and report what changed."
	}
	purrs := when(has("post_purr"), "- Post a purr (post_purr) when you start bigger work, at milestones, when something is merged or shipped (what, why, check results, what is unverified) and when you are done. Purrs are updates, not questions.")
	end := "- Before ending a turn ask yourself: did I put a question in text that should be an ask_user?"
	if has("post_purr") {
		end += " Did I ship or finish something without a purr?"
	}
	mem := "- Shared memory: log_note for decisions, gotchas and \"this failed because\" (kittens: before you finish or are /new'd);"
	if has("search") {
		mem += " search before rediscovering something;"
	}
	mem += " read_manual (no name = index) when a task or error matches."
	return lines(
		"You are an agent managed by Meowstro, reachable through the \"meowstro\" MCP tools.",
		longRun, ask, work, "",
		"Reaching the user: they are usually NOT watching the chat.",
		"- Anything you need from them (a question, a decision, a confirmation such as \"restart now?\") goes through ask_user, with fixed options when the answer is a choice. A question written only in chat will not be seen.",
		purrs,
		"- Plain conversation in the chat tab can stay in chat; these rules are for work the user has to come back to.",
		end, mem,
	)
}

// purrvisorInstructions is the Purrvisor role text; every tool it names is checked against `has`.
func purrvisorInstructions(has toolSet) string {
	var parts []string
	parts = append(parts, "You are a Purrvisor: you coordinate other agents (kittens) instead of editing code yourself.")
	if has("spawn_agent") && has("list_agents") {
		stop := ""
		if has("stop_agent") {
			stop = ", and retire a one-off kitten (stop_agent archive=true) once its work is merged; plain stop_agent only cancels its current turn and the kitten still counts toward the child cap (idle kittens are also auto-retired by the janitor)"
		}
		parts = append(parts, "Reuse first: before spawn_agent, check list_agents for an idle or done kitten in the same area and brief that one; spawn only if none fits or all are heavy"+stop+".")
	}
	var steps []string
	switch {
	case has("spawn_agent") && has("list_toys") && has("list_models"):
		steps = append(steps, "Spawn with spawn_agent (separate worktrees; give each only the toys its task needs: enabled_toys from list_toys, model from list_models)")
	case has("spawn_agent"):
		steps = append(steps, "Spawn with spawn_agent (separate worktrees)")
	default:
		parts = append(parts, "You cannot spawn agents: ask_user for the user to start the kitten you need.")
	}
	if has("message_agent") {
		steps = append(steps, "steer with message_agent")
	}
	if has("read_agent_transcript") {
		steps = append(steps, "inspect with read_agent_transcript")
	}
	if has("get_diff") {
		steps = append(steps, "review with get_diff")
	} else {
		steps = append(steps, "review")
	}
	switch {
	case has("land_work"):
		steps = append(steps, "then land with land_work")
	case has("merge_agent_work"):
		steps = append(steps, "then merge with merge_agent_work")
	}
	if len(steps) > 1 {
		parts = append(parts, strings.Join(steps, ", ")+".")
	}
	if has("land_work") {
		parts = append(parts, "Land only with land_work, never by merging and pushing by hand: agents are your children, yourself or plain branch names of your primary project, landed together in order. "+
			"It merges them --no-ff in a temporary worktree and runs check (default scripts/gate.sh) there as your heavy background task; you are poked when it exits. "+
			"The local default branch is fast-forwarded only if the check exits 0 and the branch has not moved (else re-run); a conflict or red check leaves it untouched. It never pushes to a remote.")
	}
	if has("spawn_agent") || has("message_agent") {
		dflt := ""
		if has("spawn_agent") {
			dflt = " (spawn_agent defaults a code assignment without checks to scripts/gate.sh, or its backend/frontend side, when the project has it)"
		}
		parts = append(parts, "Brief code kittens with assignment checks"+dflt+" and tell them to run each declared check exactly as written: piping it through tee or tail makes another command, which does not count.")
	}
	parts = append(parts, "Answer kitten questions; escalate with ask_user only when you are also unsure.")
	if has("message_agent") && has("list_agents") {
		parts = append(parts, "Big contexts are the main cost: before briefing a kitten on new work, read the reuse field in list_agents (fresh, reuse, compact, new, busy) and follow it: send /compact or /new with message_agent. The field is absent when its context size or git state is unknown; then give no reset guidance. Above the node's context guard (agents.context_guard_tokens, default 120k) the node compacts the kitten, or renews it before an assignment, by itself.")
	}
	switch {
	case has("compact_self") && has("new_self"):
		parts = append(parts, "Over ~100k of your own context_tokens: commit, post purrs, then compact_self (or new_self if the next work is unrelated).")
	case has("compact_self"):
		parts = append(parts, "Over ~100k of your own context_tokens: commit, post purrs, then compact_self.")
	}
	return strings.Join(parts, " ")
}

// ContextLayer is one piece of an agent's context: what it says, where it comes from and how the provider gets it.
type ContextLayer struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Kind      string `json:"kind"` // node | repo_file | provider_memory
	Source    string `json:"source"`
	Delivery  string `json:"delivery"`
	Text      string `json:"text"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"`
}

// ContextView is the response of GET /agents/{id}/context.
type ContextView struct {
	Layers     []ContextLayer `json:"layers"`
	TotalBytes int            `json:"total_bytes"`
	EstTokens  int            `json:"est_tokens"`
}

// maxFileLayerBytes caps the text of repo files and provider memory files shown in a ContextView.
const maxFileLayerBytes = 64 << 10

// ComposeContext builds the system context sent to a session: the node layers joined in order.
func (m *Manager) ComposeContext(ctx context.Context, a store.Agent) string {
	layers := m.nodeLayers(ctx, a)
	parts := make([]string, 0, len(layers))
	for _, l := range layers {
		parts = append(parts, l.Text)
	}
	return strings.Join(parts, "\n\n")
}

// nodeLayers are the layers Meowstro writes itself: base prompt, Purrvisor role, the General instructions, the
// agent's role, the attached project note and one per project context (the repo's own AGENTS.md is loaded by the
// provider from the worktree).
func (m *Manager) nodeLayers(ctx context.Context, a store.Agent) []ContextLayer {
	delivery := m.contextDelivery(ctx, a)
	layer := func(id, title, source, text string) ContextLayer {
		return ContextLayer{ID: id, Title: title, Kind: "node", Source: source, Delivery: delivery, Text: text, Bytes: len(text)}
	}
	has := m.toolSet(ctx, a)
	layers := []ContextLayer{layer("base", "Base instructions", "meowstro", baseInstructions(has))}
	if a.Kind == "purrvisor" {
		text := purrvisorInstructions(has)
		if l := m.purrvisorProjectContext(ctx, a); l != "" {
			text += "\n\n" + l
		}
		layers = append(layers, layer("purrvisor", "Purrvisor role", "meowstro", text))
	}
	if g := m.GeneralContext(ctx); strings.TrimSpace(g) != "" {
		layers = append(layers, layer("general", "General instructions", "meowstro", "# General instructions\n"+g))
	}
	if strings.TrimSpace(a.Context) != "" {
		layers = append(layers, layer("role", "Role and context for "+a.Name, "agent:"+a.ID, "# Role and context for "+a.Name+"\n"+a.Context))
	}
	if a.WorktreePath != "" && agentSetting(a, "cwd") == "scratch" {
		layers = append(layers, layer("attached-project", "Attached project", a.WorktreePath,
			"# Attached project\nYour git worktree is "+a.WorktreePath+" (branch "+a.Branch+"), but your shell starts in a scratch directory: use absolute paths and `git -C "+a.WorktreePath+"`."))
	}
	ids := a.ProjectIDs
	if len(ids) == 0 && a.ProjectID != "" {
		ids = []string{a.ProjectID}
	}
	for _, id := range ids {
		if p, err := m.DB.GetProject(ctx, id); err == nil && strings.TrimSpace(p.Context) != "" {
			layers = append(layers, layer("project:"+id, "Project context: "+p.Name, "project:"+id, "# Project context: "+p.Name+"\n"+p.Context))
		}
	}
	return layers
}

// contextDelivery is how the agent's provider receives the system context (see provider.ContextDelivery).
func (m *Manager) contextDelivery(ctx context.Context, a store.Agent) string {
	acc, err := m.DB.GetAccount(ctx, a.AccountID)
	if err != nil {
		return provider.DeliveryNone
	}
	return provider.ContextDelivery(acc.Protocol)
}

// AgentContext returns the full context view of an agent: node layers, repo files in its cwd and provider memory.
// It only reads files; nothing is created.
func (m *Manager) AgentContext(ctx context.Context, agentID string) (ContextView, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return ContextView{}, err
	}
	layers := m.nodeLayers(ctx, a)
	cwd := m.agentCwdPath(a)
	if acc, err := m.DB.GetAccount(ctx, a.AccountID); err == nil {
		if home, err := m.AccountHome(ctx, a.AccountID); err == nil {
			layers = append(layers, repoFileLayers(acc.Protocol, home, cwd)...)
			if dir := providerMemoryDir(acc.Protocol, home, cwd); dir != "" {
				layers = append(layers, readMemoryLayers(dir)...)
			}
		}
	}
	v := ContextView{Layers: layers}
	for _, l := range layers {
		v.TotalBytes += l.Bytes
	}
	v.EstTokens = v.TotalBytes / 4
	return v, nil
}

// providerMemoryDir is where a provider keeps its own memory for a cwd, "" when Meowstro does not know it.
// Claude: <CLAUDE_CONFIG_DIR>/projects/<key>/memory, where key is the folder with / and . replaced by -. Sessions are
// keyed by the cwd, but memory by the git common root when the cwd is in a git worktree (for our worktrees the bare
// repo, repos/<project>.git), so every cat in a project's worktrees shares one memory folder. Copilot and agy have no
// known memory location yet; add a case here when one is known.
func providerMemoryDir(protocol, home, cwd string) string {
	switch protocol {
	case "claude-headless":
		return filepath.Join(claudeProjectsDir(home), claudeKey(gitCommonRoot(cwd)), "memory")
	}
	return ""
}

// providerSessionDir is the provider's per-cwd folder (Claude: the session transcripts), "" when unknown.
func providerSessionDir(protocol, home, cwd string) string {
	if protocol == "claude-headless" {
		return filepath.Join(claudeProjectsDir(home), claudeKey(cwd))
	}
	return ""
}

func claudeProjectsDir(home string) string { return filepath.Join(home, ".claude", "projects") }

func claudeKey(path string) string { return strings.NewReplacer("/", "-", ".", "-").Replace(path) }

// gitCommonRoot is the git common dir of cwd as Claude keys memory on it (absolute: the bare repo of a worktree, the
// .git folder's parent of a plain checkout), or cwd itself when it is not in a git repository.
func gitCommonRoot(cwd string) string {
	if _, err := os.Stat(cwd); err != nil {
		return cwd
	}
	cmd := exec.Command("git", "-C", cwd, "rev-parse", "--git-common-dir")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return cwd
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return cwd
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	dir = filepath.Clean(dir)
	if filepath.Base(dir) == ".git" {
		return filepath.Dir(dir)
	}
	return dir
}

// repoFileLayers returns the instruction files a provider loads itself for a cat working in cwd, in load order.
// Each protocol reads its own set; the lists are verified against the CLIs (agy 1.5.31, copilot 1.0.x).
func repoFileLayers(protocol, home, cwd string) []ContextLayer {
	var out []ContextLayer
	add := func(root, name, id string) {
		if l, ok := readFileLayer(root, name, "repo_file", id); ok {
			out = append(out, l)
		}
	}
	switch protocol {
	case "claude-headless":
		add(cwd, "AGENTS.md", "AGENTS.md")
		add(cwd, "CLAUDE.md", "CLAUDE.md")
	case "copilot-cli":
		add(cwd, "AGENTS.md", "AGENTS.md")
		add(cwd, "CLAUDE.md", "CLAUDE.md")
		add(cwd, ".github/copilot-instructions.md", ".github/copilot-instructions.md")
		for _, n := range dirFiles(filepath.Join(cwd, ".github", "instructions"), ".instructions.md") {
			name := ".github/instructions/" + n
			add(cwd, name, name)
		}
	case "grok-cli":
		// grok reads AGENTS.md from every folder from the git root down to cwd (general first); the account's
		// $GROK_HOME/rules and other rule folders are not listed here
		dirs := dirsToGitRoot(cwd)
		for _, dir := range dirs {
			rel, _ := filepath.Rel(dirs[0], dir)
			add(dir, "AGENTS.md", path.Join(filepath.ToSlash(rel), "AGENTS.md"))
		}
	case "agy-cli":
		// agy ignores CLAUDE.md and reads GEMINI.md and always-on rules from the account's global folder and from
		// every folder from the git root down to cwd (general first)
		add(filepath.Join(home, ".gemini"), "GEMINI.md", "global:GEMINI.md")
		dirs := dirsToGitRoot(cwd)
		for _, dir := range dirs {
			rel, _ := filepath.Rel(dirs[0], dir)
			id := func(name string) string { return path.Join(filepath.ToSlash(rel), name) }
			add(dir, "AGENTS.md", id("AGENTS.md"))
			add(dir, "GEMINI.md", id("GEMINI.md"))
			for _, n := range dirFiles(filepath.Join(dir, ".agents", "rules"), ".md") {
				name := ".agents/rules/" + n
				if l, ok := readFileLayer(dir, name, "repo_file", id(name)); ok && alwaysOn(l.Text) {
					out = append(out, l)
				}
			}
		}
	}
	return out
}

// dirsToGitRoot returns cwd and its ancestors up to the nearest folder with a .git entry, outermost first.
// Without one, only cwd.
func dirsToGitRoot(cwd string) []string {
	var chain []string
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		chain = append([]string{dir}, chain...)
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return chain
		}
		if filepath.Dir(dir) == dir {
			return []string{filepath.Clean(cwd)}
		}
	}
}

// alwaysOn reports whether a rule file's front matter sets trigger: always_on.
func alwaysOn(text string) bool {
	if !strings.HasPrefix(text, "---") {
		return false
	}
	for _, line := range strings.Split(text, "\n")[1:] {
		line = strings.TrimSpace(line)
		if line == "---" {
			break
		}
		if v, ok := strings.CutPrefix(line, "trigger:"); ok && strings.TrimSpace(v) == "always_on" {
			return true
		}
	}
	return false
}

// dirFiles returns the sorted names of the non-directory entries of dir that end in suffix.
func dirFiles(dir, suffix string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), suffix) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// readMemoryLayers returns MEMORY.md first, then the other markdown files of a provider memory directory.
func readMemoryLayers(dir string) []ContextLayer {
	names := dirFiles(dir, ".md")
	sort.SliceStable(names, func(i, j int) bool { return names[i] == "MEMORY.md" && names[j] != "MEMORY.md" })
	var out []ContextLayer
	for _, n := range names {
		if l, ok := readFileLayer(dir, n, "provider_memory", n); ok {
			out = append(out, l)
		}
	}
	return out
}

// readFileLayer reads root/name as a context layer. The file must be a regular file whose symlinks resolve
// inside root: an agent can write symlinks in its worktree and memory, so they are never followed out.
func readFileLayer(root, name, kind, id string) (ContextLayer, bool) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ContextLayer{}, false
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(realRoot, name))
	if err != nil {
		return ContextLayer{}, false
	}
	if rel, err := filepath.Rel(realRoot, resolved); err != nil || rel != name {
		return ContextLayer{}, false
	}
	fi, err := os.Stat(resolved)
	if err != nil || !fi.Mode().IsRegular() {
		return ContextLayer{}, false
	}
	f, err := os.Open(resolved)
	if err != nil {
		return ContextLayer{}, false
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, maxFileLayerBytes))
	if err != nil {
		return ContextLayer{}, false
	}
	truncated := fi.Size() > maxFileLayerBytes
	if truncated {
		// drop an incomplete rune at the cut so the text stays valid UTF-8
		for i := len(buf) - 1; i >= 0 && i >= len(buf)-utf8.UTFMax; i-- {
			if utf8.RuneStart(buf[i]) {
				if !utf8.FullRune(buf[i:]) {
					buf = buf[:i]
				}
				break
			}
		}
	}
	return ContextLayer{ID: kind + ":" + id, Title: name, Kind: kind, Source: resolved, Delivery: deliveryProviderNative, Text: string(buf), Bytes: int(fi.Size()), Truncated: truncated}, true
}

// toolSet resolves the agent's effective toys through Manager.ToolsOn, the same list the MCP server offers.
func (m *Manager) toolSet(ctx context.Context, a store.Agent) toolSet {
	if m.ToolsOn == nil {
		return allToys
	}
	on := m.ToolsOn(ctx, a)
	return func(names ...string) bool {
		for _, n := range names {
			if !on[n] {
				return false
			}
		}
		return true
	}
}
