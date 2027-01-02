package mcp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// kittenTools is the registry area for driving children: messages, assignment reviews, transcripts, stop, merge, add project.
func kittenTools() []Tool {
	return []Tool{
		{Name: "message_agent", PurrvisorOnly: true, Description: "Message a child you spawned. kind: prompt (default), answer (reply_to) or note. Slash commands (/new, /compact) run in the child.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"text":{"type":"string"},"kind":{"type":"string","enum":["prompt","answer","note"]},"reply_to":{"type":"string","description":"message id replied to"},"assignment":` + assignmentSchema + `},"required":["agent","text"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent, Text, Kind string
				ReplyTo           string               `json:"reply_to"`
				Assignment        *core.AssignmentSpec `json:"assignment"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if a.Kind == "" {
				a.Kind = "prompt"
			}
			if a.Assignment != nil && a.Kind != "prompt" {
				return nil, bad("an assignment needs kind prompt")
			}
			if a.Kind != "prompt" && a.Kind != "answer" && a.Kind != "note" {
				return nil, bad("kind must be prompt, answer or note")
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			if a.Assignment != nil && isSlashCommand(t.Kind, strings.TrimSpace(a.Text)) {
				return nil, bad("a slash command cannot carry an assignment")
			}
			if text := strings.TrimSpace(a.Text); isSlashCommand(t.Kind, text) {
				if err := c.M.Send(ctx, t.ID, text, "user"); err != nil {
					return nil, err
				}
				return map[string]string{"status": "command", "text": text}, nil
			}
			cm, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: t, Kind: a.Kind, Text: a.Text, ReplyTo: a.ReplyTo, Assignment: a.Assignment})
			if err != nil {
				return nil, err
			}
			return map[string]string{"status": "sent", "message_id": cm.ID}, nil
		}},
		{Name: "ack_assignment", PurrvisorOnly: true, Description: "Ack a child's review/research assignment after reading its result (never verifies code).", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"note":{"type":"string"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Agent, Note string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			asg, err := c.M.DB.ActiveAssignment(ctx, t.ID)
			if err != nil {
				return nil, bad("%s has no active assignment", t.Name)
			}
			ack, err := c.M.AckAssignment(ctx, t.ID, asg.ID, c.Agent.Name, a.Note)
			if err != nil {
				return nil, err
			}
			return map[string]any{"assignment_id": ack.ID, "state": ack.State, "ack": ack.Ack}, nil
		}},
		{Name: "review_assignment", PurrvisorOnly: true, Description: "Approve or return (note required) a child's current submission for a supervisor_review requirement. Name assignment id and submission from list_agents; stale pairs are refused.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"assignment":{"type":"string"},"submission":{"type":"integer"},"requirement":{"type":"string"},"decision":{"type":"string","enum":["approve","return"]},"note":{"type":"string"}},"required":["agent","assignment","submission","requirement","decision"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent, Assignment, Requirement, Decision, Note string
				Submission                                     int
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			rv, err := c.M.ReviewAssignment(ctx, &c.Agent, t.ID, a.Assignment, a.Submission, a.Requirement, a.Decision, a.Note)
			if err != nil {
				return nil, err
			}
			v, err := c.M.AssignmentVerificationOf(ctx, t.ID, a.Assignment)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"review": rv, "completion": v.Completion, "verification": v.State}
			if rv.Warning != "" {
				out["warning"] = rv.Warning
			}
			if rv.Delivered != nil {
				out["delivered"] = *rv.Delivered
			}
			return out, nil
		}},
		{Name: "peer_review_assignment", Description: "Decide a peer review that names you: approve, or return with a note.", Schema: `{"type":"object","properties":{"assignment":{"type":"string"},"submission":{"type":"integer"},"requirement":{"type":"string"},"decision":{"type":"string","enum":["approve","return"]},"note":{"type":"string"}},"required":["assignment","submission","requirement","decision"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Assignment, Requirement, Decision, Note string
				Submission                              int
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			rv, err := c.M.PeerReviewAssignment(ctx, c.Agent, a.Assignment, a.Submission, a.Requirement, a.Decision, a.Note)
			if err != nil {
				return nil, err
			}
			asg, err := c.M.DB.GetAssignment(ctx, rv.AssignmentID)
			if err != nil {
				return nil, err
			}
			v, err := c.M.AssignmentVerificationOf(ctx, asg.AgentID, asg.ID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"review": rv, "completion": v.Completion, "verification": v.State}, nil
		}},
		{Name: "read_agent_transcript", PurrvisorOnly: true, Description: "A child's chat, oldest first; last 30 by default. Page with before (seq). Tool results cut to 500 chars unless full.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"before":{"type":"integer","description":"older than this seq"},"since_seq":{"type":"integer","description":"after this seq"},"limit":{"type":"integer","description":"default 30"},"full":{"type":"boolean","description":"untruncated tool results"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent    string
				Before   *int
				SinceSeq *int `json:"since_seq"`
				Limit    int
				Tail     int
				Full     bool
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			limit := a.Limit
			if limit <= 0 {
				limit = a.Tail
			}
			if limit <= 0 {
				limit = 30
			}
			msgs, _, err := c.M.DB.MessagePage(ctx, t.ID, a.SinceSeq, a.Before, limit)
			if err != nil {
				return nil, err
			}
			rows := make([]transcriptRow, 0, len(msgs))
			for _, m := range msgs {
				rows = append(rows, transcriptRow{ID: m.ID, Seq: m.Seq, Role: m.Role, Content: compactContent(m.Role, m.Content, a.Full), CreatedAt: m.CreatedAt, From: m.From})
			}
			return rows, nil
		}},
		{Name: "stop_agent", PurrvisorOnly: true, Description: "archive=true retires a child (frees its cap slot); else only cancels its current work.", Schema: `{"type":"object","properties":{"agent":{"type":"string"},"archive":{"type":"boolean"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent   string
				Archive bool
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if err != nil {
				return nil, err
			}
			if a.Archive {
				return "archived", c.M.ArchiveAgent(ctx, t.ID)
			}
			c.M.Cancel(t.ID)
			return "stopped", nil
		}},
		{Name: "merge_agent_work", PurrvisorOnly: true, Hidden: true, Description: "Ungated merge of a child's (or your own) branch into the default branch (asks the user unless can_merge); prefer land_work.", Schema: `{"type":"object","properties":{"agent":{"type":"string"}},"required":["agent"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Agent string }
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			t, err := child(ctx, c, a.Agent)
			if c.Agent.WorktreePath != "" && (a.Agent == c.Agent.ID || strings.EqualFold(a.Agent, c.Agent.Name)) {
				t, err = c.Agent, nil // a Purrvisor merges its own branch the same way
			}
			if err != nil {
				return nil, err
			}
			if files, err := c.M.AgentChanges(ctx, t.ID); err == nil && len(files) == 0 {
				return nothingUnmerged(ctx, c, t), nil
			}
			var ps struct {
				CanMerge bool `json:"can_merge"`
			}
			json.Unmarshal(c.Agent.Settings, &ps)
			if !ps.CanMerge {
				f, err := c.M.RequestMergeApproval(ctx, t.ID, c.Agent)
				if err != nil {
					return nil, err
				}
				return map[string]string{"status": "needs_user_approval", "feed_id": f.ID, "note": "No need to call again: when the user answers, the merge runs (if approved) and you are poked with the result."}, nil
			}
			merged, err := c.M.MergeAgent(ctx, t.ID)
			if err == nil && !merged {
				return nothingUnmerged(ctx, c, t), nil
			}
			return "merged", err
		}},
		{Name: "land_work", PurrvisorOnly: true, Description: "Merge agents/branches into local main if check (default: chosen from the diff, scripts/gate.sh when unsure) passes. Never pushes. Skips the run (status landed, note says \"check reused\") when this node already passed that check, or the full scripts/gate.sh, green on a clean worktree whose tree equals the merge's; fresh:true always runs it.", Schema: `{"type":"object","properties":{"agents":{"type":"array","items":{"type":"string"}},"check":{"type":"string"},"fresh":{"type":"boolean"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Agent  string // accepted, not advertised (budget): one name instead of agents
				Agents []string
				Check  string
				Fresh  bool
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			refs := a.Agents
			if a.Agent != "" {
				refs = append([]string{a.Agent}, refs...)
			}
			if len(refs) == 0 {
				return nil, bad("name agents to land: children, yourself or branches")
			}
			var spec core.LandSpec
			spec.Check, spec.Fresh = a.Check, a.Fresh
			for _, ref := range refs {
				t, err := child(ctx, c, ref)
				if c.Agent.WorktreePath != "" && (ref == c.Agent.ID || strings.EqualFold(ref, c.Agent.Name)) {
					t, err = c.Agent, nil // a Purrvisor lands its own branch the same way
				}
				switch {
				case err == nil:
					spec.AgentIDs = append(spec.AgentIDs, t.ID)
				case t.ID == "": // no such agent: a plain branch of your primary project
					spec.Branches = append(spec.Branches, ref)
				default:
					return nil, err
				}
			}
			var ps struct {
				CanMerge bool `json:"can_merge"`
			}
			json.Unmarshal(c.Agent.Settings, &ps)
			if !ps.CanMerge {
				f, err := c.M.RequestLandApproval(ctx, spec, c.Agent)
				if err != nil {
					return nil, err
				}
				return map[string]string{"status": "needs_user_approval", "feed_id": f.ID, "note": "No need to call again: when the user approves, the gated landing starts and you are poked with its outcome."}, nil
			}
			return c.M.StartLand(ctx, c.Agent, spec)
		}},
		{Name: "add_project", PurrvisorOnly: true, Description: "Propose adding a project (always asks the user first).", Schema: `{"type":"object","properties":{"name":{"type":"string"},"upstream_url":{"type":"string"}},"required":["upstream_url"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Name        string
				UpstreamURL string `json:"upstream_url"`
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "question", Title: "Add project " + ifEmpty(a.Name, a.UpstreamURL, "?") + "?", Body: a.UpstreamURL, Options: []string{"Add it", "No"}})
			return map[string]string{"status": "needs_user_approval", "feed_id": f.ID}, err
		}},
	}
}
