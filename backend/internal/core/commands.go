package core

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"sort"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Command describes a slash command (see docs/slash-commands.md).
type Command struct {
	Name        string `json:"name"`
	Args        string `json:"args"`
	Description string `json:"description"`
	Scope       string `json:"scope"`   // both | agent | purrvisor
	Handler     string `json:"handler"` // ui | node | provider | prompt
	run         func(m *Manager, ctx context.Context, a store.Agent, args string) (reply, prompt string, err error)
}

var commands []Command

func init() {
	commands = []Command{
		{"help", "", "Show commands", "both", "node", cmdHelp},
		{"status", "", "Agent state, tasks, usage", "both", "node", cmdStatus},
		{"stop", "", "Cancel the current turn", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			m.Cancel(a.ID)
			return "Stopped.", "", nil
		}},
		{"cancel", "", "Alias for /stop", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			m.Cancel(a.ID)
			return "Stopped.", "", nil
		}},
		{"new", "", "Fresh session with the same worktree and context", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			m.Cancel(a.ID)
			reply, err := m.freshSession(ctx, a)
			return reply, "", err
		}},
		{"compact", "[focus]", "Summarize history to free context", "both", "provider", nil},
		{"resume", "", "Pick a previous session", "both", "node", nil},
		{"model", "[name]", "Show or switch model", "both", "provider", cmdModel},
		{"account", "[name]", "Switch provider account", "both", "node", cmdAccount},
		{"tasks", "", "List background tasks (/tasks kill <n>)", "both", "node", cmdTasks},
		{"context", "", "Show the composed context", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			return m.ComposeContext(ctx, a), "", nil
		}},
		{"attach", "<file>", "Attach a file or image", "both", "ui", nil},
		{"pin", "", "Pin the last reply to the project canvas", "both", "node", cmdPin},
		{"fork", "[task]", "Branch this conversation into a new agent", "both", "node", cmdFork},
		{"usage", "", "Account credit/limits", "both", "node", cmdUsage},
		{"rename", "<name>", "Rename", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
			if strings.TrimSpace(args) == "" {
				return "", "", badf("usage: /rename <name>")
			}
			n := strings.TrimSpace(args)
			m.DB.UpdateAgent(ctx, a.ID, &n, nil, nil, nil)
			m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{Name: events.Ptr(n)})
			return "Renamed to " + n + ".", "", nil
		}},
		{"reroll", "", "New cat face", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			seed := store.NewID()
			m.DB.UpdateAgent(ctx, a.ID, nil, nil, &seed, nil)
			m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{AvatarSeed: events.Ptr(seed)})
			return "New face rolled.", "", nil
		}},
		{"pause", "", "Stop work but keep state", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			m.Cancel(a.ID)
			return "Paused.", "", nil
		}},
		{"archive", "", "Archive this agent", "both", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			return "Archived.", "", m.ArchiveAgent(ctx, a.ID)
		}},
		{"copy", "", "Copy last reply", "both", "ui", nil},

		{"diff", "", "Open changes in the right pane", "agent", "ui", nil},
		{"checkpoint", "[msg]", "WIP commit (pushes to a peer when connected)", "agent", "node", func(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
			ok, err := m.CommitAgent(ctx, a.ID, firstNonEmpty(args, "WIP checkpoint"))
			if err != nil {
				return "", "", err
			}
			if !ok {
				return "Nothing to checkpoint.", "", nil
			}
			return "Checkpoint committed.", "", nil
		}},
		{"review", "", "Send changes to the feed for review", "agent", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			_, err := m.RequestReview(ctx, a.ID, "")
			return "Sent for review.", "", err
		}},
		{"commit", "[msg]", "Commit changes", "agent", "node", func(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
			ok, err := m.CommitAgent(ctx, a.ID, args)
			if err != nil {
				return "", "", err
			}
			if !ok {
				return "Nothing to commit.", "", nil
			}
			return "Committed.", "", nil
		}},
		{"pr", "[title]", "Open a pull request", "agent", "node", func(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
			url, err := m.OpenPR(ctx, a.ID, args, "Opened by Meowstro agent "+a.Name)
			return "Pull request: " + url, "", err
		}},
		{"merge", "", "Merge the branch into the default branch", "agent", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			merged, err := m.MergeAgent(ctx, a.ID)
			if err == nil && !merged {
				return "Nothing to merge (all merged already).", "", nil
			}
			return "Merged.", "", err
		}},
		{"sync", "", "Fetch upstream", "agent", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			res, err := m.SyncProjectReport(ctx, m.ProjectOf(ctx, a))
			if err != nil {
				return "", "", err
			}
			if s := res.Summary(); s != "" {
				return "Synced (" + s + ").", "", nil
			}
			return "Synced.", "", nil
		}},
		{"terminal", "", "Open a shell in the worktree", "agent", "ui", nil},
		{"handoff", "<node>", "Move this agent to another node", "agent", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			return "", "", badf("handoff needs a connected peer node (not available yet)")
		}},
		{"finish", "", "Ask the agent to wrap up and report", "agent", "prompt", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			return "", "Wrap up: make sure the work is complete, run the project's tests (as a background task), then call report_done with a short summary.", nil
		}},
		{"test", "", "Run the project's test command as a task", "agent", "node", cmdTest},

		{"spawn", "<project> <task>", "Spawn an agent", "purrvisor", "node", cmdSpawn},
		{"agents", "", "List agents it manages", "purrvisor", "node", cmdAgents},
		{"tell", "<agent> <msg>", "Message a child agent", "purrvisor", "node", cmdTell},
		{"stop-agent", "<agent>", "Cancel a child", "purrvisor", "node", cmdStopAgent},
		{"nodes", "", "Nodes, capabilities, load", "purrvisor", "node", cmdNodes},
		{"projects", "", "Show project access", "purrvisor", "node", cmdProjects},
		{"summary", "", "Status report of all agents to the feed", "purrvisor", "prompt", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			return "", "Review all agents you manage (list_agents, read_agent_transcript) and post a concise status report to the feed with post_to_feed.", nil
		}},
		{"plan", "<goal>", "Draft a plan before spawning", "purrvisor", "prompt", func(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
			return "", "Draft a plan for: " + args + "\nList tasks, which project/node/account for each, and ask me with ask_user before spawning anything.", nil
		}},
		{"schedule", "<when> <note>", "Wake me later (e.g. 30m, 2h)", "purrvisor", "node", cmdSchedule},
		{"limits", "", "Show spawn limits", "purrvisor", "node", func(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
			mc, md := m.limits(a)
			return fmt.Sprintf("max_children=%d max_depth=%d", mc, md), "", nil
		}},
	}
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// Commands lists commands available to an agent kind.
func Commands(kind string) []Command {
	out := []Command{}
	for _, c := range commands {
		if c.Scope == "both" || c.Scope == kind {
			out = append(out, c)
		}
	}
	return out
}

// HandleCommand handles "/cmd args" and "!shell". It returns handled=false when the text should go to the provider.
func (m *Manager) HandleCommand(ctx context.Context, a store.Agent, text string) (bool, error) {
	if strings.HasPrefix(text, "!") {
		cmd := strings.TrimSpace(text[1:])
		if cmd == "" {
			return true, badf("usage: !<shell command>")
		}
		m.addMessage(ctx, a, "user", []map[string]any{{"type": "text", "text": text}})
		t, err := m.StartTask(ctx, a.ID, TaskSpec{Name: "shell", Command: cmd})
		if err != nil {
			m.SystemNote(ctx, a, "Error: "+err.Error())
			return true, err
		}
		m.SystemNote(ctx, a, fmt.Sprintf("Started task %s: %s", t.ID, cmd))
		return true, nil
	}
	name, args, _ := strings.Cut(text[1:], " ")
	name = strings.ToLower(name)
	args = strings.TrimSpace(args)
	for _, c := range commands {
		if c.Name != name || !(c.Scope == "both" || c.Scope == a.Kind) {
			continue
		}
		if c.Handler == "provider" && c.run == nil {
			return false, nil // pass through to the provider
		}
		if c.run == nil {
			m.SystemNote(ctx, a, "/"+name+" is handled by the app.")
			return true, nil
		}
		m.addMessage(ctx, a, "user", []map[string]any{{"type": "text", "text": text}})
		reply, prompt, err := c.run(m, ctx, a, args)
		if err != nil {
			m.SystemNote(ctx, a, "Error: "+err.Error())
			return true, err
		}
		if reply != "" {
			m.SystemNote(ctx, a, reply)
		}
		if prompt != "" {
			m.enqueue(a.ID, prompt)
		}
		return true, nil
	}
	return false, nil // unknown: let the provider decide
}

// freshSession is /new without the cancel: the cat's next turn starts a new session.
func (m *Manager) freshSession(ctx context.Context, a store.Agent) (string, error) {
	if _, err := m.DB.CreateSession(ctx, a.ID); err != nil {
		return "", err
	}
	if a.ContextTokens != 0 || a.ContextWindow != 0 {
		m.Bus.Publish("agent.updated", a.ID, a.ProjectID, events.AgentPatch{ContextTokens: events.Ptr[int64](0), ContextWindow: events.Ptr[int64](0)})
	}
	return "Started a new session.", nil
}

func cmdHelp(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	var sb strings.Builder
	for _, c := range Commands(a.Kind) {
		sb.WriteString(fmt.Sprintf("/%s %s — %s\n", c.Name, c.Args, c.Description))
	}
	sb.WriteString("@mention files/agents, !cmd runs a shell command as a task.")
	return sb.String(), "", nil
}

func cmdStatus(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	cur, _ := m.DB.GetAgent(ctx, a.ID)
	ts, _ := m.DB.ListTasks(ctx, a.ID)
	running := 0
	for _, t := range ts {
		if t.State == "running" {
			running++
		}
	}
	return fmt.Sprintf("%s · %s · node %s · account %s · branch %s · %d running task(s)", cur.Name, cur.Status, cur.NodeName, cur.AccountLabel, firstNonEmpty(cur.Branch, "-"), running), "", nil
}

func cmdModel(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	return "", "", badf("/model is passed to the provider; not supported for this account")
}

func cmdAccount(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	accs, _ := m.DB.ListAccounts(ctx)
	if strings.TrimSpace(args) == "" {
		var names []string
		for _, ac := range accs {
			names = append(names, ac.Label)
		}
		return "Current: " + a.AccountLabel + ". Available: " + strings.Join(names, ", "), "", nil
	}
	for _, ac := range accs {
		if strings.EqualFold(ac.Label, args) || ac.ID == args {
			if err := notAHarness(ac); err != nil {
				return "", "", err
			}
			for _, n := range ac.Nodes {
				if n.NodeID == m.NodeID && n.Status == "ready" {
					if ac.ID == a.AccountID {
						return "Already on " + ac.Label + ".", "", nil
					}
					if err := m.SwitchAccount(ctx, a.ID, ac.ID); err != nil { // the same checks, recap and model reset as the API
						return "", "", err
					}
					return "Switched to " + ac.Label + " (new session).", "", nil
				}
			}
			return "", "", badf("account %q is not ready on this node", ac.Label)
		}
	}
	return "", "", badf("unknown account %q", args)
}

func cmdTasks(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	ts, _ := m.DB.ListTasks(ctx, a.ID)
	if f := strings.Fields(args); len(f) == 2 && f[0] == "kill" {
		for i, t := range ts {
			if fmt.Sprint(i+1) == f[1] || t.ID == f[1] {
				return "Stopping " + t.Name, "", m.StopTask(t.ID)
			}
		}
		return "", "", badf("no such task")
	}
	if len(ts) == 0 {
		return "No tasks.", "", nil
	}
	var sb strings.Builder
	for i, t := range ts {
		sb.WriteString(fmt.Sprintf("%d. %s [%s] %s\n", i+1, t.Name, t.State, truncate(t.Command, 60)))
	}
	return strings.TrimSpace(sb.String()), "", nil
}

func cmdPin(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	if a.ProjectID == "" {
		return "", "", badf("pin works for project agents")
	}
	msgs, _ := m.DB.ListMessages(ctx, a.ID, 0, 0)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "assistant" {
			continue
		}
		var blocks []struct{ Text string }
		json.Unmarshal(msgs[i].Content, &blocks)
		if len(blocks) == 0 {
			continue
		}
		data, _ := json.Marshal(map[string]string{"title": a.Name, "text": blocks[0].Text})
		item, err := m.DB.CreateCanvasItem(ctx, store.CanvasItem{ProjectID: a.ProjectID, Type: "note", X: 80, Y: 80, W: 280, H: 180, Data: data})
		if err != nil {
			return "", "", err
		}
		m.Bus.Publish("canvas.changed", a.ID, a.ProjectID, events.CanvasChanged{ItemID: item.ID})
		return "Pinned to the canvas.", "", nil
	}
	return "", "", badf("no reply to pin")
}

func cmdFork(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	if a.Kind != "agent" {
		return "", "", badf("fork works for agents")
	}
	na, err := m.SpawnAgent(ctx, SpawnSpec{Kind: "agent", ProjectID: a.ProjectID, AccountID: a.AccountID, Context: a.Context, ParentID: a.ParentID,
		Task: firstNonEmpty(args, "Continue the work of "+a.Name+" in a separate branch. Context: see the project and your instructions.")})
	if err != nil {
		return "", "", err
	}
	return "Forked into " + na.Name + ".", "", nil
}

func cmdUsage(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	us, _ := m.DB.ListUsage(ctx)
	for _, u := range us {
		if u.AccountID == a.AccountID {
			var parts []string
			for _, w := range u.Windows {
				if w.Quota > 0 {
					parts = append(parts, fmt.Sprintf("%s %.0f%%", w.Window, w.Percent))
				} else {
					parts = append(parts, fmt.Sprintf("%s $%.2f", w.Window, w.Used))
				}
			}
			return u.Label + ": " + firstNonEmpty(strings.Join(parts, ", "), "no usage recorded"), "", nil
		}
	}
	return "No usage data.", "", nil
}

func cmdTest(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	var ps struct {
		Test string `json:"test_command"`
	}
	if a.ProjectID != "" {
		if p, err := m.DB.GetProject(ctx, a.ProjectID); err == nil {
			json.Unmarshal(p.Settings, &ps)
		}
	}
	if ps.Test == "" {
		return "", "", badf("no test command configured in project settings")
	}
	t, err := m.StartTask(ctx, a.ID, TaskSpec{Name: "tests", Command: ps.Test})
	if err != nil {
		return "", "", err
	}
	return "Running tests as task " + t.ID, "", nil
}

// ---- Purrvisor commands ----

func (m *Manager) findProject(ctx context.Context, ref string) (store.Project, error) {
	ps, _ := m.DB.ListProjects(ctx)
	for _, p := range ps {
		if p.ID == ref || strings.EqualFold(p.Name, ref) {
			return p, nil
		}
	}
	return store.Project{}, badf("unknown project %q", ref)
}

func (m *Manager) findAgent(ctx context.Context, ref string) (store.Agent, error) {
	as, _ := m.DB.ListAgents(ctx, "", "", false)
	for _, x := range as {
		if x.ID == ref || strings.EqualFold(x.Name, ref) {
			return x, nil
		}
	}
	return store.Agent{}, badf("unknown agent %q", ref)
}

func cmdSpawn(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	proj, task, ok := strings.Cut(args, " ")
	if !ok || strings.TrimSpace(task) == "" {
		return "", "", badf("usage: /spawn <project> <task>")
	}
	p, err := m.findProject(ctx, proj)
	if err != nil {
		return "", "", err
	}
	na, err := m.SpawnChild(ctx, a, SpawnSpec{Kind: "agent", ProjectID: p.ID, Task: strings.TrimSpace(task)})
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("Spawned %s on %s.", na.Name, p.Name), "", nil
}

func cmdAgents(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	as, _ := m.DB.ListAgents(ctx, "agent", "", false)
	var sb strings.Builder
	for _, x := range as {
		if x.ParentID == a.ID {
			sb.WriteString(fmt.Sprintf("%s [%s] %s\n", x.Name, x.Status, x.StatusText))
		}
	}
	return firstNonEmpty(sb.String(), "No agents."), "", nil
}

func cmdTell(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	name, msg, ok := strings.Cut(args, " ")
	if !ok {
		return "", "", badf("usage: /tell <agent> <message>")
	}
	t, err := m.findAgent(ctx, name)
	if err != nil {
		return "", "", err
	}
	return "Sent to " + t.Name + ".", "", m.Send(ctx, t.ID, "Message from "+a.Name+": "+msg, "system")
}

func cmdStopAgent(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	t, err := m.findAgent(ctx, args)
	if err != nil {
		return "", "", err
	}
	m.Cancel(t.ID)
	return "Stopped " + t.Name + ".", "", nil
}

func cmdNodes(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	ns, _ := m.DB.ListNodes(ctx)
	var sb strings.Builder
	for _, n := range ns {
		var c store.Capabilities
		json.Unmarshal(n.Capabilities, &c)
		sb.WriteString(fmt.Sprintf("%s [%s] docker=%s container=%v\n", n.Name, n.Status, c.Docker.Mode, c.InContainer))
	}
	return strings.TrimSpace(sb.String()), "", nil
}

func cmdProjects(m *Manager, ctx context.Context, a store.Agent, _ string) (string, string, error) {
	var names []string
	for _, id := range a.ProjectIDs {
		if p, err := m.DB.GetProject(ctx, id); err == nil {
			names = append(names, p.Name)
		}
	}
	sort.Strings(names)
	return "Access: " + firstNonEmpty(strings.Join(names, ", "), "none"), "", nil
}

func cmdSchedule(m *Manager, ctx context.Context, a store.Agent, args string) (string, string, error) {
	when, note, _ := strings.Cut(args, " ")
	d, err := time.ParseDuration(when)
	if err != nil || note == "" {
		return "", "", badf("usage: /schedule <30m|2h> <note>")
	}
	b, err := m.CreateBoop(ctx, BoopSpec{Name: "Wake-up", AgentID: a.ID, Source: "schedule", Prompt: &note,
		Config: json.RawMessage(fmt.Sprintf(`{"kind":"once","at":%d}`, time.Now().Add(d).UnixMilli()))})
	if err != nil {
		return "", "", err
	}
	return "Wake-up scheduled (boop " + b.ID + ").", "", nil
}

// limits returns max_children and max_depth for a Purrvisor (defaults 4 and 1).
func (m *Manager) limits(a store.Agent) (int, int) {
	var s struct {
		MaxChildren int `json:"max_children"`
		MaxDepth    int `json:"max_depth"`
	}
	json.Unmarshal(a.Settings, &s)
	if s.MaxChildren == 0 {
		s.MaxChildren = 4
	}
	if s.MaxDepth == 0 {
		s.MaxDepth = 1
	}
	return s.MaxChildren, s.MaxDepth
}

// Limits is the effective max_children and max_depth of a Purrvisor, as SpawnChild enforces them.
func (m *Manager) Limits(a store.Agent) (int, int) { return m.limits(a) }

// SpawnChild spawns an agent on behalf of a parent, enforcing its limits.
func (m *Manager) SpawnChild(ctx context.Context, parent store.Agent, s SpawnSpec) (store.Agent, error) {
	maxC, maxD := m.limits(parent)
	var ps struct {
		CanSpawn *bool `json:"can_spawn"`
	}
	json.Unmarshal(parent.Settings, &ps)
	if ps.CanSpawn != nil && !*ps.CanSpawn {
		return store.Agent{}, badf("this Purrvisor is not allowed to spawn agents")
	}
	depth := 0
	for p := parent; p.ParentID != ""; depth++ {
		pp, err := m.DB.GetAgent(ctx, p.ParentID)
		if err != nil {
			break
		}
		p = pp
	}
	if depth+1 > maxD {
		return store.Agent{}, badf("max spawn depth %d reached", maxD)
	}
	children, _ := m.DB.ListAgents(ctx, "", "", false)
	n := 0
	for _, c := range children {
		if c.ParentID == parent.ID {
			n++
		}
	}
	if n >= maxC {
		return store.Agent{}, badf("max child agents (%d) reached", maxC)
	}
	allowed := false
	for _, id := range parent.ProjectIDs {
		if id == s.ProjectID {
			allowed = true
		}
	}
	if !allowed {
		return store.Agent{}, badf("project is not accessible to this Purrvisor")
	}
	s.ParentID = parent.ID
	if s.AccountID == "" {
		s.AccountID = parent.AccountID
	}
	return m.SpawnAgent(ctx, s)
}

// mergeRequest is the machine-readable part of a diff feed item that asks the user to approve a merge for a Purrvisor.
// Action "land" (land_work) also names every agent landed together and the check that gates the landing.
type mergeRequest struct {
	AgentID     string   `json:"agent_id"`
	RequestedBy string   `json:"requested_by"`
	Action      string   `json:"action"`
	Agents      []string `json:"agents,omitempty"`
	Branches    []string `json:"branches,omitempty"`
	ProjectID   string   `json:"project_id,omitempty"`
	Check       string   `json:"check,omitempty"`
	Fresh       bool     `json:"fresh,omitempty"`
}

func feedMergeRequest(f store.FeedItem) (mergeRequest, bool) {
	var r mergeRequest
	if json.Unmarshal(f.DiffRef, &r) != nil || r.RequestedBy == "" || !(f.Kind == "diff" && r.Action == "merge" || (f.Kind == "diff" || f.Kind == "question") && r.Action == "land") {
		return r, false
	}
	return r, true
}

// RequestMergeApproval asks the user to approve merging a kitten's work on behalf of a Purrvisor. The answer is acted
// on by AnswerFeed (the merge runs and the Purrvisor is told); an open request of the same Purrvisor for the same
// kitten is returned instead of posting another one.
func (m *Manager) RequestMergeApproval(ctx context.Context, kittenID string, requester store.Agent) (store.FeedItem, error) {
	open, _ := m.DB.ListFeed(ctx, "open")
	for _, f := range open {
		if r, ok := feedMergeRequest(f); ok && r.Action == "merge" && r.AgentID == kittenID && r.RequestedBy == requester.ID {
			return f, nil
		}
	}
	a, err := m.DB.GetAgent(ctx, kittenID)
	if err != nil {
		return store.FeedItem{}, err
	}
	wt, err := m.worktreeOf(ctx, kittenID)
	if err != nil {
		return store.FeedItem{}, err
	}
	files, _ := m.AgentChanges(ctx, kittenID)
	return m.PostFeed(ctx, FeedSpec{AgentID: kittenID, Kind: "diff", Title: fmt.Sprintf("%s: %d file(s) changed — merge?", a.Name, len(files)),
		Body: requester.Name + " wants to merge this work. Approve to merge it.", Options: []string{"Approve", "Request changes"},
		DiffRef: map[string]any{"agent_id": kittenID, "base": m.reviewTip(ctx, wt), "requested_by": requester.ID, "action": "merge"}})
}

// finishMergeRequest acts on the user's answer to a merge request: Approve merges, anything else does not; the
// requesting Purrvisor is told the outcome either way.
func (m *Manager) finishMergeRequest(ctx context.Context, r mergeRequest, title, answer string) {
	if r.Action == "land" {
		m.finishLandRequest(ctx, r, answer)
		return
	}
	kitten, err := m.DB.GetAgent(ctx, r.AgentID)
	if err != nil {
		m.Poke(r.RequestedBy, fmt.Sprintf("User answered the merge request %q: %s (the cat no longer exists)", title, answer))
		return
	}
	if !strings.EqualFold(strings.TrimSpace(answer), "approve") {
		m.Poke(r.RequestedBy, fmt.Sprintf("User answered the merge request for %s: %q. The work was NOT merged.", kitten.Name, answer))
		return
	}
	merged, err := m.MergeAgent(ctx, r.AgentID)
	switch {
	case err != nil:
		m.Poke(r.RequestedBy, fmt.Sprintf("User approved merging %s, but the merge failed: %v", kitten.Name, err))
	case !merged:
		m.Poke(r.RequestedBy, fmt.Sprintf("User approved merging %s, but there is nothing to merge (already merged).", kitten.Name))
	default:
		branch, def := "its branch", ""
		if wt, err := m.worktreeOf(ctx, r.AgentID); err == nil {
			branch = wt.Branch
		}
		pid := kitten.ProjectID
		if wt, err := m.worktreeOf(ctx, r.AgentID); err == nil {
			pid = wt.ProjectID
		}
		if p, err := m.DB.GetProject(ctx, pid); err == nil {
			def = p.DefaultBranch
		}
		m.Poke(r.RequestedBy, fmt.Sprintf("User approved; merged %s's work into %s (%s).", kitten.Name, def, branch))
	}
}

// RequestLandApproval asks the user to approve a gated landing (land_work) for a Purrvisor without can_merge. The
// item is a diff of the first agent; its diff_ref lists every agent and the check. An open request of the same
// Purrvisor for the same agents and check is returned instead of posting another one.
func (m *Manager) RequestLandApproval(ctx context.Context, spec LandSpec, requester store.Agent) (store.FeedItem, error) {
	if len(spec.AgentIDs) == 0 && len(spec.Branches) == 0 {
		return store.FeedItem{}, badf("name at least one agent or branch to land")
	}
	check := strings.TrimSpace(spec.Check)
	if check == "" {
		check = DefaultLandCheck
	}
	open, _ := m.DB.ListFeed(ctx, "open")
	for _, f := range open {
		if r, ok := feedMergeRequest(f); ok && r.Action == "land" && r.RequestedBy == requester.ID && r.Check == check &&
			strings.Join(r.Agents, ",") == strings.Join(spec.AgentIDs, ",") && strings.Join(r.Branches, ",") == strings.Join(spec.Branches, ",") {
			return f, nil
		}
	}
	var names []string
	files := 0
	for _, id := range spec.AgentIDs {
		a, err := m.DB.GetAgent(ctx, id)
		if err != nil {
			return store.FeedItem{}, err
		}
		names = append(names, a.Name)
		fs, _ := m.AgentChanges(ctx, id)
		files += len(fs)
	}
	names = append(names, spec.Branches...)
	ref := map[string]any{"agents": spec.AgentIDs, "check": check, "requested_by": requester.ID, "action": "land"}
	if spec.Fresh {
		ref["fresh"] = true
	}
	if len(spec.Branches) > 0 {
		ref["branches"], ref["project_id"] = spec.Branches, spec.ProjectID
	}
	body := fmt.Sprintf("%s wants to land this work into the default branch, gated by `%s`. Approve to merge it if the check passes.", requester.Name, check)
	opts := []string{"Approve", "Request changes"}
	if len(spec.AgentIDs) == 0 { // plain branches: no cat's diff to show
		return m.PostFeed(ctx, FeedSpec{AgentID: requester.ID, Kind: "question", Title: "Land " + strings.Join(names, ", ") + "?", Body: body, Options: opts, DiffRef: ref})
	}
	first := spec.AgentIDs[0]
	wt, err := m.worktreeOf(ctx, first)
	if err != nil {
		return store.FeedItem{}, err
	}
	ref["agent_id"], ref["base"] = first, m.reviewTip(ctx, wt)
	return m.PostFeed(ctx, FeedSpec{AgentID: first, Kind: "diff", Title: fmt.Sprintf("Land %s: %d file(s) changed — merge?", strings.Join(names, ", "), files),
		Body: body, Options: opts, DiffRef: ref})
}

// finishLandRequest acts on the user's answer to a land request: Approve starts the gated landing for the
// Purrvisor (its outcome arrives as the usual land_work poke), anything else does not.
func (m *Manager) finishLandRequest(ctx context.Context, r mergeRequest, answer string) {
	agents := r.Agents
	if len(agents) == 0 && len(r.Branches) == 0 && r.AgentID != "" {
		agents = []string{r.AgentID}
	}
	if !strings.EqualFold(strings.TrimSpace(answer), "approve") {
		m.Poke(r.RequestedBy, fmt.Sprintf("User answered the land request: %q. The work was NOT landed.", answer))
		return
	}
	req, err := m.DB.GetAgent(ctx, r.RequestedBy)
	if err != nil {
		return
	}
	res, err := m.StartLand(ctx, req, LandSpec{AgentIDs: agents, Branches: r.Branches, ProjectID: r.ProjectID, Check: r.Check, Fresh: r.Fresh})
	if err != nil {
		m.Poke(r.RequestedBy, fmt.Sprintf("User approved landing, but it could not start: %v", err))
		return
	}
	m.Poke(r.RequestedBy, "User approved landing. "+res.Note)
}

// RequestReview posts a diff feed item for the agent's current changes.
func (m *Manager) RequestReview(ctx context.Context, agentID, msg string) (store.FeedItem, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return store.FeedItem{}, err
	}
	wt, err := m.worktreeOf(ctx, agentID)
	if err != nil {
		return store.FeedItem{}, err
	}
	files, _ := m.AgentChanges(ctx, agentID)
	return m.PostFeed(ctx, FeedSpec{AgentID: agentID, Kind: "diff", Title: fmt.Sprintf("%s: %d file(s) changed — review", a.Name, len(files)), Body: msg,
		Options: []string{"Approve", "Request changes"}, DiffRef: map[string]any{"agent_id": agentID, "base": m.reviewTip(ctx, wt)}})
}
