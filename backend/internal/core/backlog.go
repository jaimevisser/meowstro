package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Shared project backlog (docs/api.md "Shared backlog"). Anyone captures; a named Purrvisor (or any eligible one for
// "Anyone") claims explicitly. A claim is one DB transaction that creates the claimer's work_item, so everything after
// it (dispatch, pause/hold, work_complete + workGate) is the unchanged work queue. Nothing here auto-claims.

var backlogIntents = map[string]bool{"do": true, "investigate": true, "discuss": true, "review": true}

const backlogHistory = 20

// BacklogSpec captures an item.
type BacklogSpec struct {
	Title           string   `json:"title"`
	Text            string   `json:"text"`
	Intent          string   `json:"intent"`
	AssigneeAgentID string   `json:"assignee_agent_id"`
	Priority        int      `json:"priority"`
	Labels          []string `json:"labels"`
	DependsOn       []string `json:"depends_on"`
}

// BacklogPatch edits an item (see PatchBacklog).
type BacklogPatch struct {
	Title           *string   `json:"title"`
	Text            *string   `json:"text"`
	Intent          *string   `json:"intent"`
	AssigneeAgentID *string   `json:"assignee_agent_id"`
	Priority        *int      `json:"priority"`
	Labels          *[]string `json:"labels"`
	Status          *string   `json:"status"`
}

// Backlog is a project's backlog as clients see it (and the payload of backlog.updated).
type Backlog struct {
	ProjectID string              `json:"project_id"`
	Items     []store.BacklogItem `json:"items"`
}

func (m *Manager) Backlog(ctx context.Context, projectID string, statuses []string, history int) (Backlog, error) {
	if _, err := m.DB.GetProject(ctx, projectID); err != nil {
		return Backlog{}, err
	}
	items, err := m.DB.ListBacklog(ctx, projectID, statuses, history)
	return Backlog{ProjectID: projectID, Items: items}, err
}

func (m *Manager) publishBacklog(ctx context.Context, projectID string) {
	if b, err := m.Backlog(ctx, projectID, nil, backlogHistory); err == nil {
		m.Bus.Publish("backlog.updated", "", projectID, b)
	}
}

// publishBacklogProject publishes a project's backlog when projectID is not "" (see backlogProjectOf).
func (m *Manager) publishBacklogProject(ctx context.Context, projectID string) {
	if projectID != "" {
		m.publishBacklog(ctx, projectID)
	}
}

func (m *Manager) checkAssignee(ctx context.Context, projectID, id string) error {
	if id == "" {
		return nil
	}
	a, err := m.DB.GetAgent(ctx, id)
	if err != nil || a.Kind != "purrvisor" || a.EndedAt != 0 {
		return badf("the addressee must be an active Purrvisor (or empty for Anyone)")
	}
	if ok, err := m.DB.AgentHasProject(ctx, id, projectID); err != nil || !ok {
		return badf("%s has no access to this project", a.Name)
	}
	return nil
}

func normLabels(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, l := range in {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}

// AddBacklog captures an item. createdBy is an agent id or "user"; an agent needs access to the project.
func (m *Manager) AddBacklog(ctx context.Context, projectID, createdBy string, s BacklogSpec) (store.BacklogItem, error) {
	if _, err := m.DB.GetProject(ctx, projectID); err != nil {
		return store.BacklogItem{}, err
	}
	if createdBy == "" {
		createdBy = "user"
	}
	if createdBy != "user" {
		if ok, _ := m.DB.AgentHasProject(ctx, createdBy, projectID); !ok {
			return store.BacklogItem{}, fmt.Errorf("%w: no access to this project", ErrForbidden)
		}
	}
	title, err := backlogTitle(s.Title, s.Text) // text is stored exactly as given
	if err != nil {
		return store.BacklogItem{}, err
	}
	if s.Intent == "" {
		s.Intent = "do"
	}
	if !backlogIntents[s.Intent] {
		return store.BacklogItem{}, badf("intent must be do, investigate, discuss or review")
	}
	if err := m.checkAssignee(ctx, projectID, s.AssigneeAgentID); err != nil {
		return store.BacklogItem{}, err
	}
	b, err := m.DB.AddBacklog(ctx, store.BacklogItem{ProjectID: projectID, Title: title, Text: s.Text, Intent: s.Intent, AssigneeAgentID: s.AssigneeAgentID,
		Priority: s.Priority, Labels: normLabels(s.Labels), CreatedBy: createdBy, DependsOn: s.DependsOn})
	if err != nil {
		return b, backlogErr(err)
	}
	m.publishBacklog(ctx, projectID)
	return b, nil
}

// backlogTitleMax is the longest title in characters.
const backlogTitleMax = 200

// derivedTitleMax: a title taken from the text's first line is cut to this many characters (as the migration did).
const derivedTitleMax = 80

// normTitle puts a title on one line: whitespace runs (newlines too) become one space, ends trimmed.
func normTitle(s string) string { return strings.Join(strings.Fields(s), " ") }

// backlogTitle validates a create: a non-blank title, or a text whose first non-blank line becomes the title.
func backlogTitle(title, text string) (string, error) {
	if t := normTitle(title); t != "" {
		if utf8.RuneCountInString(t) > backlogTitleMax {
			return "", badf("the title is longer than %d characters", backlogTitleMax)
		}
		return t, nil
	}
	if strings.TrimSpace(text) == "" {
		return "", badf("give the item a title (or a text whose first line becomes the title)")
	}
	return DeriveBacklogTitle(text), nil
}

// DeriveBacklogTitle is the title of an item created with text only: its first non-blank line, trimmed, at most 80
// characters (the same rule the migration used for existing items).
func DeriveBacklogTitle(text string) string {
	line, _, _ := strings.Cut(strings.TrimLeft(text, " \t\r\n"), "\n")
	line = normTitle(line)
	if r := []rune(line); len(r) > derivedTitleMax {
		line = strings.TrimSpace(string(r[:derivedTitleMax]))
	}
	return line
}

func backlogErr(err error) error {
	switch {
	case errors.Is(err, store.ErrBacklogCycle):
		return badf("%v", err)
	case errors.Is(err, store.ErrBacklogProject):
		return badf("%v", err)
	case errors.Is(err, store.ErrBacklogState):
		return fmt.Errorf("%w: the item changed meanwhile or is claimed", ErrConflict)
	}
	return err
}

// PatchBacklog edits an open or cancelled item; priority and labels also on claimed/done ones. status: cancelled
// (withdraw an open item), open (reopen a cancelled one), done (finished outside the backlog; unblocks dependents).
func (m *Manager) PatchBacklog(ctx context.Context, id string, p BacklogPatch) (store.BacklogItem, error) {
	cur, err := m.DB.GetBacklog(ctx, id)
	if err != nil {
		return cur, err
	}
	// validated before the transaction: UpdateBacklog holds the database's only connection, so the callback must not query
	if p.AssigneeAgentID != nil {
		if err := m.checkAssignee(ctx, cur.ProjectID, *p.AssigneeAgentID); err != nil {
			return cur, err
		}
	}
	projectID := cur.ProjectID
	b, err := m.DB.UpdateBacklog(ctx, id, func(b *store.BacklogItem) error {
		editable := b.Status == "open" || b.Status == "cancelled"
		if (p.Title != nil || p.Text != nil || p.Intent != nil || p.AssigneeAgentID != nil || p.Status != nil) && !editable {
			return fmt.Errorf("%w: the item is %s (cancel its work item to return it to the backlog)", ErrConflict, b.Status)
		}
		if p.Title != nil {
			t := normTitle(*p.Title)
			if t == "" {
				return badf("the title must not be blank")
			}
			if utf8.RuneCountInString(t) > backlogTitleMax {
				return badf("the title is longer than %d characters", backlogTitleMax)
			}
			b.Title = t
		}
		if p.Text != nil {
			b.Text = *p.Text // may be empty: the title says what the item is
		}
		if strings.TrimSpace(b.Title) == "" { // an old item without a title: never left with neither
			if strings.TrimSpace(b.Text) == "" {
				return badf("give the item a title")
			}
			b.Title = DeriveBacklogTitle(b.Text)
		}
		if p.Intent != nil {
			if !backlogIntents[*p.Intent] {
				return badf("intent must be do, investigate, discuss or review")
			}
			b.Intent = *p.Intent
		}
		if p.AssigneeAgentID != nil {
			b.AssigneeAgentID = *p.AssigneeAgentID
		}
		if p.Priority != nil {
			b.Priority = *p.Priority
		}
		if p.Labels != nil {
			b.Labels = normLabels(*p.Labels)
		}
		if p.Status != nil {
			switch *p.Status {
			case "open", "cancelled", "done":
				b.Status = *p.Status
			default:
				return badf("status can be set to open, cancelled or done")
			}
		}
		return nil
	})
	if err != nil {
		return b, backlogErr(err)
	}
	m.publishBacklog(ctx, projectID)
	return b, nil
}

// BacklogMove drags an open item: before or after another open item (at most one), optionally into another intent
// column, in one step (see store.MoveBacklog).
type BacklogMove struct {
	Before string  `json:"before"`
	After  string  `json:"after"`
	Intent *string `json:"intent"`
}

func (m *Manager) MoveBacklog(ctx context.Context, id string, mv BacklogMove) (store.BacklogItem, error) {
	if mv.Before != "" && mv.After != "" {
		return store.BacklogItem{}, badf("give before or after, not both")
	}
	if mv.Intent != nil && !backlogIntents[*mv.Intent] {
		return store.BacklogItem{}, badf("intent must be do, investigate, discuss or review")
	}
	// a claimed item dragged into an open column (do, investigate, discuss) is released and placed in one step
	release := mv.Intent != nil && releaseColumns[*mv.Intent]
	b, prev, err := m.DB.MoveBacklog(ctx, id, mv.Before, mv.After, mv.Intent, release)
	if err != nil {
		if errors.Is(err, store.ErrBacklogState) {
			return b, fmt.Errorf("%w: only an open item can be moved, or a claimed one into the do, investigate or discuss column (which releases it)", ErrConflict)
		}
		return b, backlogErr(err)
	}
	if prev.ID != "" {
		m.afterRelease(ctx, b, prev, "")
	}
	m.publishBacklog(ctx, b.ProjectID)
	return b, nil
}

// releaseColumns are the board columns a claimed item may be dragged back into (POST /backlog/{id}/move).
var releaseColumns = map[string]bool{"do": true, "investigate": true, "discuss": true}

// ReleaseBacklog returns a claimed item to open: its work item is cancelled (one transaction, store.ReleaseBacklog)
// WITHOUT the queue hold, since the release comes from the board (byAgent "") or from the claimer's own tool call
// (byAgent = the claimer; any other agent is refused). intent, when set, moves it to another column in the same step.
// The item keeps its priority, dependencies and addressee. 409 for an item that is open, done or cancelled.
func (m *Manager) ReleaseBacklog(ctx context.Context, id string, intent *string, byAgent string) (store.BacklogItem, error) {
	if intent != nil && !backlogIntents[*intent] {
		return store.BacklogItem{}, badf("intent must be do, investigate, discuss or review")
	}
	cur, err := m.DB.GetBacklog(ctx, id)
	if err != nil {
		return cur, err
	}
	if cur.Status != "claimed" {
		return cur, fmt.Errorf("%w: the item is %s; only a claimed item can be released", ErrConflict, cur.Status)
	}
	if byAgent != "" && byAgent != cur.ClaimedBy {
		return cur, fmt.Errorf("%w: only the Purrvisor that claimed the item (or the user) can release it", ErrForbidden)
	}
	if err := m.RequireOwner(ctx, "agent", cur.ClaimedBy); err != nil {
		return cur, err
	}
	b, prev, err := m.DB.ReleaseBacklog(ctx, id, intent)
	if err != nil {
		if errors.Is(err, store.ErrBacklogState) {
			return b, fmt.Errorf("%w: the item is no longer claimed", ErrConflict)
		}
		return b, err
	}
	m.afterRelease(ctx, b, prev, byAgent)
	m.publishBacklog(ctx, b.ProjectID)
	return b, nil
}

// afterRelease runs after a claimed item's work item was cancelled by a release (no hold): the claimer's queue is
// published and its free slots refilled. A release by someone other than the claimer tells the claimer to stop when
// a turn had already started on the item.
func (m *Manager) afterRelease(ctx context.Context, b store.BacklogItem, prev store.WorkItem, byAgent string) {
	if prev.State == "active" && prev.DispatchedAt != 0 && byAgent != prev.AgentID {
		m.Poke(prev.AgentID, fmt.Sprintf("Backlog item %s was released back to the backlog by the user: work item %s is cancelled. Stop working on it (it is no longer yours) and do not call work_complete for it.", b.ID, prev.ID))
	}
	m.advanceWork(ctx, prev.AgentID, false)
	m.publishWork(ctx, prev.AgentID)
}

// RemoveBacklog deletes a non-claimed item and its dependency edges.
func (m *Manager) RemoveBacklog(ctx context.Context, id string) error {
	b, err := m.DB.GetBacklog(ctx, id)
	if err != nil {
		return err
	}
	if err := m.DB.DeleteBacklog(ctx, id); err != nil {
		return backlogErr(err)
	}
	m.publishBacklog(ctx, b.ProjectID)
	return nil
}

func (m *Manager) AddBacklogDep(ctx context.Context, id, dep string) (store.BacklogItem, error) {
	b, err := m.DB.AddBacklogDep(ctx, id, dep)
	if err != nil {
		return b, backlogErr(err)
	}
	m.publishBacklog(ctx, b.ProjectID)
	return b, nil
}

func (m *Manager) RemoveBacklogDep(ctx context.Context, id, dep string) (store.BacklogItem, error) {
	b, err := m.DB.RemoveBacklogDep(ctx, id, dep)
	if err != nil {
		return b, err
	}
	m.publishBacklog(ctx, b.ProjectID)
	return b, nil
}

// ClaimBacklog takes an item into the Purrvisor's own work queue (explicit; never automatic). The claim itself is one
// database transaction (store.ClaimBacklog); afterwards the new work item is dispatched when the queue is idle, exactly
// like EnqueueWork.
func (m *Manager) ClaimBacklog(ctx context.Context, id, agentID string, selfAsk bool) (store.BacklogItem, store.WorkItem, error) {
	a, err := m.workAgent(ctx, agentID)
	if err != nil {
		return store.BacklogItem{}, store.WorkItem{}, err
	}
	b, w, err := m.DB.ClaimBacklog(ctx, id, a.ID, selfAsk)
	if err != nil {
		var ce *store.ClaimError
		if errors.As(err, &ce) {
			switch ce.Code {
			case "conflict":
				return b, w, fmt.Errorf("%w: %s", ErrConflict, ce.Msg)
			case "forbidden":
				return b, w, fmt.Errorf("%w: %s", ErrForbidden, ce.Msg)
			}
			return b, w, badf("%s", ce.Msg)
		}
		return b, w, err
	}
	m.armQueueDrained(ctx, a.ID)
	m.dispatchWork(ctx, a.ID, dispatchAuto)
	m.publishWork(ctx, a.ID)
	m.publishBacklog(ctx, b.ProjectID)
	if b.Issue != nil {
		m.Issues.Comment(b.ProjectID, b.ID, "Claimed by "+a.Name+" (Meowstro); work is queued.")
	}
	w, _ = m.DB.GetWorkItem(ctx, w.ID)
	return b, w, nil
}

// NextBacklog suggests (never claims) the best item the Purrvisor may claim now. reason explains a nil item.
func (m *Manager) NextBacklog(ctx context.Context, agentID string, selfAsk bool) (*store.BacklogItem, string, error) {
	if _, err := m.workAgent(ctx, agentID); err != nil {
		return nil, "", err
	}
	paused, hold, err := m.DB.WorkFlags(ctx, agentID)
	if err != nil {
		return nil, "", err
	}
	if paused {
		return nil, "your work queue is paused: you cannot claim until it is resumed", nil
	}
	if hold {
		return nil, "your work queue is on hold (an item was cancelled): start the next item or resume first", nil
	}
	why, err := m.DB.AgentOccupied(ctx, agentID, selfAsk)
	if err != nil {
		return nil, "", err
	}
	b, ok, err := m.DB.NextBacklog(ctx, agentID, why == "")
	if err != nil || !ok {
		reason := "nothing open, unblocked and addressed to you or to Anyone"
		if why != "" {
			reason = "nothing open, unblocked and named for you; Anyone items are held back because you " + why
		}
		return nil, reason, err
	}
	return &b, "", nil
}
