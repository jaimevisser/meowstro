package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// statusTools is the registry area for context and status: who am I, status line, done, other agents.
func statusTools() []Tool {
	return []Tool{
		{Name: "whoami", Description: "Your id, context size, capabilities, permissions, limits, model. include: context or all.", Schema: `{"type":"object","properties":{"include":{"type":"array","items":{"type":"string"}}}}`, Run: toolWhoami},
		{Name: "set_status", Description: "Set your status line in the UI.", Schema: `{"type":"object","properties":{"text":{"type":"string"},"state":{"type":"string","enum":["working","waiting","blocked"]}},"required":["text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Text, State string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.State != "" {
				st := map[string]string{"working": "working", "waiting": "waiting", "blocked": "waiting"}[a.State]
				if st == "" {
					return nil, bad("state must be working, waiting or blocked")
				}
				c.M.DB.SetAgentStatus(ctx, c.Agent.ID, st, a.Text)
			} else {
				c.M.DB.SetAgentStatusText(ctx, c.Agent.ID, a.Text)
			}
			c.M.Bus.Publish("agent.updated", c.Agent.ID, c.Agent.ProjectID, events.AgentPatch{StatusText: events.Ptr(a.Text)})
			return "ok", nil
		}},
		{Name: "report_done", Description: "Declare work finished (your Purrvisor is told, or the feed gets the summary). evidence: refs you claim, never checked; meets evidence requirements only.", Schema: `{"type":"object","properties":{"summary":{"type":"string"},"needs_review":{"type":"boolean"},"evidence":{"type":"array","items":{"type":"object","properties":{"kind":{"type":"string","enum":["file","link","commit","note"]},"ref":{"type":"string"},"note":{"type":"string"}},"required":["kind","ref"]}}},"required":["summary"]}`, Run: toolReportDone},
		{Name: "list_agents", Description: "Agents on your projects, to avoid collisions.", Schema: `{"type":"object","properties":{"project":{"type":"string"}}}`, Run: toolListAgents},
	}
}

func toolWhoami(ctx context.Context, c *Call) (any, error) {
	var in struct {
		Include []string `json:"include"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, x := range in.Include {
		want[x] = true
	}
	a := c.M.AgentView(ctx, c.Agent)
	model := c.M.AgentModel(ctx, c.Agent)
	if want["all"] {
		mc, md := c.M.Limits(a)
		if a.Kind != "purrvisor" {
			mc, md = 0, 0
		}
		return map[string]any{"agent": a, "model": model, "node": c.M.Cfg.NodeName, "capabilities": c.M.Caps, "max_children": mc, "max_depth": md,
			"relations": catRelations(ctx, c)}, nil
	}
	rel := catRelations(ctx, c)
	purr := a.Kind == "purrvisor"
	var set struct {
		CanMerge bool  `json:"can_merge"`
		CanSpawn *bool `json:"can_spawn"`
	}
	json.Unmarshal(a.Settings, &set)
	caps := map[string]any{"git": c.M.Caps.Git, "gh": c.M.Caps.GH, "browser": c.M.Caps.Browser, "in_container": c.M.Caps.InContainer}
	if c.M.Caps.InContainer {
		caps["docker"] = c.M.Caps.Docker
	}
	m := map[string]any{"id": a.ID, "name": a.Name, "kind": a.Kind, "context_tokens": a.ContextTokens, "capabilities": caps,
		"permissions": map[string]bool{"can_merge": purr && set.CanMerge, "can_spawn": purr && (set.CanSpawn == nil || *set.CanSpawn), "can_message": true, "can_add_projects": purr},
		"projects":    rel["projects"], "model": map[string]string{"provider": model.Provider, "model": model.Model, "effort": model.Effort}}
	window := a.ContextWindow
	if window == 0 && (strings.EqualFold(model.ContextSize, "1m") || strings.Contains(strings.ToLower(model.Model), "1m")) {
		window = 1_000_000
	}
	if window > 0 {
		m["context_window"] = window
	}
	if purr {
		mc, md := c.M.Limits(a)
		m["limits"] = map[string]int{"max_children": mc, "max_depth": md}
	} else {
		m["branch"], m["worktree_path"] = a.Branch, a.WorktreePath
		if a.Changes.Files > 0 {
			m["changes"] = a.Changes
		}
	}
	if a.ParentID != "" {
		m["parent"] = rel["parent"]
	}
	for _, k := range []string{"children", "siblings"} {
		if l, _ := rel[k].([]catBrief); len(l) > 0 {
			m[k] = l
		}
	}
	if want["context"] {
		m["context"] = a.Context
	}
	return m, nil
}

func toolReportDone(ctx context.Context, c *Call) (any, error) {
	var a struct {
		Summary     string
		NeedsReview *bool `json:"needs_review"`
		Evidence    []store.AssignmentEvidence
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	claims, err := core.NormalizeEvidence(a.Evidence)
	if err != nil {
		return nil, err
	}
	changes := c.M.AgentViewFresh(ctx, c.Agent).Changes
	ev := c.M.ReportEvidence(ctx, c.Agent, changes)
	reported := map[string]any{"summary": a.Summary, "needs_review": a.NeedsReview}
	if len(claims) > 0 {
		reported["evidence"] = claims
	}
	asgID, err := c.M.RecordReport(ctx, c.Agent, a.Summary, claims...)
	if err != nil {
		return nil, err
	}
	// the verification is that of the assignment the report landed on, even if a newer one is active now
	ver, err := c.M.ReportVerification(ctx, c.Agent.ID, asgID)
	if err != nil {
		return nil, err
	}
	evidence := evidenceText(ev, ver)
	if cl := claimedText(claims); cl != "" {
		evidence += "\n" + cl
	}
	if sup, ok := supervisor(ctx, c); ok {
		c.M.DB.SetAgentStatus(ctx, c.Agent.ID, "done", firstLine(a.Summary))
		c.M.Bus.Publish("agent.updated", c.Agent.ID, c.Agent.ProjectID, events.AgentPatch{Status: events.Ptr("done")})
		text := fmt.Sprintf("%s finished: %s\n%s", c.Agent.Name, a.Summary, evidence)
		summary := strings.TrimSpace(a.Summary)
		if summary == "" {
			summary = "(no summary)"
		}
		if _, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: sup, Kind: "report", Text: summary, Deliver: text, RecordOnly: !core.WouldNotifyParent(c.Agent, "done")}); err != nil {
			return nil, err
		}
		return map[string]any{"note": "Reported to your Purrvisor " + sup.Name + ".", "reported": reported, "observed": ev, "verification": ver}, nil
	}
	f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "purr", Title: c.Agent.Name + " finished", Body: a.Summary + "\n\n" + evidence})
	if err != nil {
		return nil, err
	}
	if changes.Files > 0 && (a.NeedsReview == nil || *a.NeedsReview) {
		if _, err := c.M.RequestReview(ctx, c.Agent.ID, a.Summary); err != nil {
			return nil, err
		}
	}
	c.M.DB.SetAgentStatus(ctx, c.Agent.ID, "done", firstLine(a.Summary))
	c.M.Bus.Publish("agent.updated", c.Agent.ID, c.Agent.ProjectID, events.AgentPatch{Status: events.Ptr("done")})
	c.M.NotifyParent(ctx, c.Agent, "done", fmt.Sprintf("%s finished: %s", c.Agent.Name, a.Summary))
	return map[string]any{"feed_id": f.ID, "reported": reported, "observed": ev, "verification": ver}, nil
}

// claimedText lists the references a report claims. They are labelled as claims: nothing fetched or checked them.
func claimedText(claims []store.AssignmentEvidence) string {
	if len(claims) == 0 {
		return ""
	}
	parts := make([]string, 0, len(claims))
	for _, c := range claims {
		p := c.Kind + " " + c.Ref
		if c.Note != "" {
			p += " (" + c.Note + ")"
		}
		parts = append(parts, p)
	}
	return "Claimed by the cat, not verified: " + strings.Join(parts, "; ") + "."
}

// evidenceText is the observed part of a report, labelled apart from the agent's own claims. It states what
// was seen (branch, HEAD, dirty files, changes against the base, task exit codes) and the verification state.
func evidenceText(ev core.ReportEvidence, ver core.Verification) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Observed: %s changed vs base (+%d -%d)", plural(ev.ChangesVsBase.Files, "file"), ev.ChangesVsBase.Added, ev.ChangesVsBase.Removed)
	if ev.GitUnavailable != "" {
		fmt.Fprintf(&b, "; git state unavailable (%s)", ev.GitUnavailable)
	} else {
		head := ev.Head
		if len(head) > 7 {
			head = head[:7]
		}
		fmt.Fprintf(&b, "; branch %s at %s, %s uncommitted", ev.Branch, head, plural(ev.DirtyFiles, "file"))
	}
	b.WriteString(".\n")
	reasons := ""
	if len(ver.Reasons) > 0 {
		reasons = " (" + strings.Join(ver.Reasons, "; ") + ")"
	}
	if ver.Superseded {
		fmt.Fprintf(&b, "Assignment #%d superseded; its verification: %s%s.\n", ver.AssignmentSeq, ver.State, reasons)
	} else {
		fmt.Fprintf(&b, "Verification: %s%s.\n", ver.State, reasons)
	}
	if ver.Completion.State != "" {
		fmt.Fprintf(&b, "Completion: %s (submission #%d).", ver.Completion.State, ver.Completion.Submission)
		for _, r := range ver.Completion.Requirements {
			if r.State != "satisfied" {
				fmt.Fprintf(&b, " Pending: %s [%s id=%s] %s", r.Label, r.Type, r.ID, r.State)
				if r.Reason != "" {
					fmt.Fprintf(&b, " (%s)", r.Reason)
				}
				b.WriteString(";")
			}
		}
		if len(ver.Completion.Reasons) > 0 && len(ver.Completion.Requirements) == 0 {
			fmt.Fprintf(&b, " %s.", strings.Join(ver.Completion.Reasons, "; "))
		}
		b.WriteString("\n")
	}
	if ev.ChecksUnavailable != "" {
		fmt.Fprintf(&b, "Checks: unavailable (%s).", ev.ChecksUnavailable)
		return b.String()
	}
	if len(ev.Checks) == 0 {
		b.WriteString("Checks: none observed.")
		return b.String()
	}
	var bound, other []core.CheckRun
	for _, ck := range ev.Checks {
		if ck.AssignmentID != "" && ck.AssignmentID == ver.AssignmentID {
			bound = append(bound, ck)
		} else {
			other = append(other, ck)
		}
	}
	list := func(title string, cks []core.CheckRun) {
		if len(cks) == 0 {
			return
		}
		b.WriteString(title + "\n")
		for _, ck := range cks {
			state := ck.State
			if ck.ExitCode != nil {
				state = fmt.Sprintf("exit %d", *ck.ExitCode)
			}
			fmt.Fprintf(&b, "- task %s: %s, started %s\n", ck.TaskID, state, time.UnixMilli(ck.StartedAt).UTC().Format(time.RFC3339))
		}
	}
	list("Tasks bound to this assignment (commands omitted; only the verification above counts):", bound)
	list("Other tasks, not bound to this assignment (informational; commands omitted):", other)
	return strings.TrimRight(b.String(), "\n")
}

type agentRow struct {
	ID         string `json:"ID"`
	Name       string `json:"Name"`
	Kind       string `json:"Kind"`
	Status     string `json:"Status"`
	StatusText string `json:"StatusText,omitempty"`
	Project    string `json:"Project,omitempty"`
	Branch     string `json:"Branch,omitempty"`
	Files      int    `json:"Files,omitempty"`
	// 0 = unknown and omitted. Stored values only: whoami's model-name fallback for the window is not applied here.
	ContextTokens int64 `json:"context_tokens,omitempty"`
	ContextWindow int64 `json:"context_window,omitempty"`
	// Active assignment only: state plus its first reason. Omitted without an assignment.
	Verification       string `json:"verification,omitempty"`
	VerificationReason string `json:"verification_reason,omitempty"`
	// Completion of the active assignment's requirements (incomplete | satisfied | returned), with the assignment id
	// and its current submission number: what review_assignment names. Omitted without an assignment.
	Completion          string       `json:"completion,omitempty"`
	AssignmentID        string       `json:"assignment_id,omitempty"`
	Submission          int          `json:"submission,omitempty"`
	PendingRequirements []pendingReq `json:"pending_requirements,omitempty"`
	// Reuse guidance (fresh | reuse | compact | new | busy) and why. Omitted when unknown.
	Reuse       string `json:"reuse,omitempty"`
	ReuseReason string `json:"reuse_reason,omitempty"`
	// GitStale: the cat's git info was not ready within the list's wait (or its git timed out). Files is then the
	// last known count (omitted when none), check-bound verification is unverified (no revision) and reuse gives no reset
	// guidance. Omitted when fresh.
	GitStale bool `json:"git_stale,omitempty"`
}

type pendingReq struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	State string `json:"state"`
}

// toolListAgents answers within about ListGitWait whatever git does: the git-derived fields of every row come from
// the git-info cache, refreshed in parallel, and a row whose refresh is not done by then is built from the last
// known values with git_stale set (see core/gitinfo.go).
func toolListAgents(ctx context.Context, c *Call) (any, error) {
	all, err := c.M.DB.ListAgents(ctx, "", "", false)
	if err != nil {
		return nil, err
	}
	var shown []store.Agent
	for _, x := range all {
		share := false
		for _, id := range append([]string{x.ProjectID}, x.ProjectIDs...) {
			if id != "" && canAccess(c.Agent, id) {
				share = true
			}
		}
		if share && x.ID != c.Agent.ID {
			shown = append(shown, x)
		}
	}
	c.M.WarmGit(shown)
	gctx, done := c.M.GitWait(ctx)
	defer done()
	out := []agentRow{}
	for _, x := range shown {
		gi := c.M.GitInfo(gctx, x)
		files := 0
		if x.WorktreePath != "" {
			files = gi.Changes.Files
		}
		ver, hasAsg, err := c.M.ActiveVerificationFrom(ctx, x, gi)
		if err != nil {
			return nil, err
		}
		state, reason := ver.State, ""
		if len(ver.Reasons) > 0 {
			reason = ver.Reasons[0]
		}
		row := agentRow{ID: x.ID, Name: x.Name, Kind: x.Kind, Status: x.Status, StatusText: clip(x.StatusText, 120), Project: x.ProjectID,
			Branch: x.Branch, Files: files, ContextTokens: x.ContextTokens, ContextWindow: x.ContextWindow,
			Verification: state, VerificationReason: reason, GitStale: gi.Stale}
		if hasAsg {
			row.Completion, row.AssignmentID, row.Submission = ver.Completion.State, ver.AssignmentID, ver.Completion.Submission
			for _, r := range ver.Completion.Requirements {
				if r.State != "satisfied" {
					row.PendingRequirements = append(row.PendingRequirements, pendingReq{r.ID, r.Type, r.State})
				}
			}
		}
		if adv := c.M.ReuseAdviceFrom(ctx, x, gi); adv.Advice != "unknown" && x.EndedAt == 0 {
			row.Reuse = adv.Advice
			if adv.Advice != "fresh" && adv.Advice != "reuse" {
				row.ReuseReason = adv.Reason
			}
		}
		out = append(out, row)
	}
	return out, nil
}
