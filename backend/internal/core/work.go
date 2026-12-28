package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Purrvisor work queues (docs/data-model.md "Work queue"). Capturing a thought never interrupts a Purrvisor: items
// wait in its queue and the next ready one is dispatched only when the previous item is explicitly completed (or
// blocked, or the queue is resumed). Turn idle, waiting for kittens / checks / approval and cancelling a turn never
// advance the queue. All state lives in the database; the only in-memory piece is the dispatch mutex.

var workIntents = map[string]bool{"do": true, "investigate": true, "discuss": true, "review": true, "note": true}

// WorkSpec creates a work item. Mode: now (dispatch at once, parking the active item), next (front of the queue),
// queue (end; default) or later (saved: never dispatched until promoted).
type WorkSpec struct {
	Text         string          `json:"text"`
	Intent       string          `json:"intent"`
	Mode         string          `json:"mode"`
	SourceRef    json.RawMessage `json:"source_ref"`
	AssignmentID string          `json:"assignment_id"`
}

// WorkPatch edits an item. State may be queued, saved or cancelled (see PatchWork).
type WorkPatch struct {
	Text         *string         `json:"text"`
	Intent       *string         `json:"intent"`
	State        *string         `json:"state"`
	SourceRef    json.RawMessage `json:"source_ref"`
	AssignmentID *string         `json:"assignment_id"`
}

// WorkReceipt is what a completed item records.
type WorkReceipt struct {
	Outcome      string   `json:"outcome"`
	Commits      []string `json:"commits"`
	Verification string   `json:"verification"`
	Decisions    []string `json:"decisions"`
	Conversation string   `json:"conversation"` // link to the conversation / message that holds the details
}

// WorkQueue is a Purrvisor's queue as clients see it (and the payload of the work.updated event).
type WorkQueue struct {
	AgentID  string           `json:"agent_id"`
	Paused   bool             `json:"paused"`
	Items    []store.WorkItem `json:"items"`    // open: active first, then by position
	Finished []store.WorkItem `json:"finished"` // newest first, capped
}

const workHistory = 20

var workMu sync.Mutex // serializes dispatch decisions (the DB compare-and-set is the real guard)

func (m *Manager) workAgent(ctx context.Context, agentID string) (store.Agent, error) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return a, err
	}
	if a.Kind != "purrvisor" {
		return a, badf("only a Purrvisor has a work queue")
	}
	if a.EndedAt != 0 {
		return a, badf("%s is archived", a.Name)
	}
	if err := m.RequireOwner(ctx, "agent", a.ID); err != nil {
		return a, err
	}
	return a, nil
}

// WorkItemOf loads an item for a caller that checks ownership itself.
func (m *Manager) WorkItemOf(ctx context.Context, id string) (store.WorkItem, error) {
	return m.DB.GetWorkItem(ctx, id)
}

func (m *Manager) Queue(ctx context.Context, agentID string) (WorkQueue, error) {
	q := WorkQueue{AgentID: agentID}
	var err error
	if q.Items, q.Finished, err = m.DB.ListWork(ctx, agentID, workHistory); err != nil {
		return q, err
	}
	q.Paused, err = m.DB.WorkPaused(ctx, agentID)
	return q, err
}

func (m *Manager) publishWork(ctx context.Context, agentID string) {
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil {
		return
	}
	if q, err := m.Queue(ctx, agentID); err == nil {
		m.Bus.Publish("work.updated", agentID, a.ProjectID, q)
	}
}

func normalizeSourceRef(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return json.RawMessage("{}"), nil
	}
	var o map[string]any
	if json.Unmarshal(raw, &o) != nil {
		return nil, badf("source_ref must be a JSON object like {\"kind\":\"message\",\"id\":\"...\"}")
	}
	return raw, nil
}

func (m *Manager) checkWorkAssignment(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if _, err := m.DB.GetAssignment(ctx, id); err != nil {
		return badf("unknown assignment %q", id)
	}
	return nil
}

// EnqueueWork adds an item to a Purrvisor's queue and dispatches it when nothing is active.
func (m *Manager) EnqueueWork(ctx context.Context, agentID string, s WorkSpec) (store.WorkItem, error) {
	a, err := m.workAgent(ctx, agentID)
	if err != nil {
		return store.WorkItem{}, err
	}
	text := strings.TrimSpace(s.Text)
	if text == "" {
		return store.WorkItem{}, badf("write what the item is about")
	}
	if s.Intent == "" {
		s.Intent = "do"
	}
	if !workIntents[s.Intent] {
		return store.WorkItem{}, badf("intent must be do, investigate, discuss, review or note")
	}
	if s.Mode == "" {
		s.Mode = "queue"
	}
	if s.Mode != "now" && s.Mode != "next" && s.Mode != "queue" && s.Mode != "later" {
		return store.WorkItem{}, badf("mode must be now, next, queue or later")
	}
	ref, err := normalizeSourceRef(s.SourceRef)
	if err != nil {
		return store.WorkItem{}, err
	}
	if err := m.checkWorkAssignment(ctx, s.AssignmentID); err != nil {
		return store.WorkItem{}, err
	}
	w := store.WorkItem{AgentID: a.ID, Text: text, Intent: s.Intent, State: "queued", SourceRef: ref, AssignmentID: s.AssignmentID}
	pos := "back"
	switch {
	case s.Intent == "note" || s.Mode == "later":
		w.State = "saved"
	case s.Mode == "now" || s.Mode == "next":
		pos = "front"
	}
	w, err = m.DB.AddWork(ctx, w, pos)
	if err != nil {
		return w, err
	}
	m.armQueueDrained(ctx, a.ID)
	if w.State == "queued" {
		if s.Mode == "now" {
			m.preemptWork(ctx, a.ID, w.ID)
		}
		m.dispatchWork(ctx, a.ID, s.Mode == "now")
	}
	m.publishWork(ctx, a.ID)
	w, _ = m.DB.GetWorkItem(ctx, w.ID)
	return w, nil
}

// preemptWork returns the active item to the queue (behind `newID`, which sits at the front) so a "now" item can
// start. This is the one explicit, user-asked way an item leaves "active" without completing.
func (m *Manager) preemptWork(ctx context.Context, agentID, newID string) {
	open, _, err := m.DB.ListWork(ctx, agentID, 0)
	if err != nil {
		return
	}
	for _, it := range open {
		if it.State == "active" && it.ID != newID {
			m.DB.WorkTransition(ctx, it.ID, "queued", []string{"active"}, nil)
		}
	}
}

// PatchWork edits an item: text, intent, source link, assignment link, and the states queued (promote or resume),
// saved (park for later) and cancelled. Cancelling the active item does not start the next one: use NextWork.
func (m *Manager) PatchWork(ctx context.Context, id string, p WorkPatch) (store.WorkItem, error) {
	w, err := m.DB.GetWorkItem(ctx, id)
	if err != nil {
		return w, err
	}
	if err := m.RequireOwner(ctx, "agent", w.AgentID); err != nil {
		return w, err
	}
	if w.State == "done" || w.State == "cancelled" {
		return w, badf("the item is %s", w.State)
	}
	if p.Text != nil {
		if w.Text = strings.TrimSpace(*p.Text); w.Text == "" {
			return w, badf("write what the item is about")
		}
	}
	if p.Intent != nil {
		if !workIntents[*p.Intent] {
			return w, badf("intent must be do, investigate, discuss, review or note")
		}
		if *p.Intent == "note" && w.State == "active" {
			return w, badf("the active item cannot become a note")
		}
		w.Intent = *p.Intent
	}
	if p.SourceRef != nil {
		if w.SourceRef, err = normalizeSourceRef(p.SourceRef); err != nil {
			return w, err
		}
	}
	if p.AssignmentID != nil {
		if err := m.checkWorkAssignment(ctx, *p.AssignmentID); err != nil {
			return w, err
		}
		w.AssignmentID = *p.AssignmentID
	}
	to := w.State
	if p.State != nil {
		to = *p.State
		if to != "queued" && to != "saved" && to != "cancelled" {
			return w, badf("state can be set to queued, saved or cancelled (use complete and block for the others)")
		}
	}
	if w.Intent == "note" && to == "queued" {
		return w, badf("a note is never dispatched; change its intent first")
	}
	if w.Intent == "note" && w.State == "queued" && to == "queued" {
		to = "saved" // queued item turned into a note
	}
	if err := m.DB.SaveWork(ctx, w); err != nil {
		return w, badf("the item is no longer open")
	}
	if to != w.State {
		from := []string{"queued", "saved", "waiting"}
		if to == "cancelled" {
			from = append(from, "active")
		}
		if to == "queued" && w.State == "active" || to == "saved" && w.State == "active" {
			return w, badf("the active item can only be completed, blocked or cancelled")
		}
		if _, _, err := m.DB.WorkTransition(ctx, id, to, from, func(x *store.WorkItem, _ string) { x.BlockedReason = "" }); err != nil {
			return w, badf("the item cannot move to %s now", to)
		}
	} else if w.Intent == "note" && w.State == "queued" {
		m.DB.WorkTransition(ctx, id, "saved", []string{"queued"}, nil)
	}
	if to == "queued" {
		m.armQueueDrained(ctx, w.AgentID)
		m.dispatchWork(ctx, w.AgentID, false)
	}
	m.publishWork(ctx, w.AgentID)
	return m.DB.GetWorkItem(ctx, id)
}

// RemoveWork deletes a queued, saved or waiting item (the active one is completed, blocked or cancelled instead).
func (m *Manager) RemoveWork(ctx context.Context, id string) error {
	w, err := m.DB.GetWorkItem(ctx, id)
	if err != nil {
		return err
	}
	if err := m.RequireOwner(ctx, "agent", w.AgentID); err != nil {
		return err
	}
	if err := m.DB.DeleteWork(ctx, id); err != nil {
		return badf("the active item cannot be removed: complete, block or cancel it")
	}
	m.publishWork(ctx, w.AgentID)
	return nil
}

// ReorderWork puts the listed items first, in order. The active item is not part of the order.
func (m *Manager) ReorderWork(ctx context.Context, agentID string, ids []string) (WorkQueue, error) {
	if _, err := m.workAgent(ctx, agentID); err != nil {
		return WorkQueue{}, err
	}
	if err := m.DB.ReorderWork(ctx, agentID, ids); err != nil {
		if errors.Is(err, store.ErrWorkState) {
			return WorkQueue{}, badf("ids must be open, non-active items of this queue")
		}
		return WorkQueue{}, err
	}
	m.publishWork(ctx, agentID)
	return m.Queue(ctx, agentID)
}

// TransferWork moves an unfinished, non-active item to the end of another Purrvisor's queue.
func (m *Manager) TransferWork(ctx context.Context, id, toAgent string) (store.WorkItem, error) {
	w, err := m.DB.GetWorkItem(ctx, id)
	if err != nil {
		return w, err
	}
	if err := m.RequireOwner(ctx, "agent", w.AgentID); err != nil {
		return w, err
	}
	if _, err := m.workAgent(ctx, toAgent); err != nil {
		return w, err
	}
	from := w.AgentID
	if w, err = m.DB.TransferWork(ctx, id, toAgent); err != nil {
		if errors.Is(err, store.ErrWorkState) {
			return w, badf("only queued, saved or waiting items can be transferred")
		}
		return w, err
	}
	if w.State == "queued" {
		m.armQueueDrained(ctx, toAgent)
		m.dispatchWork(ctx, toAgent, false)
	}
	m.publishWork(ctx, from)
	m.publishWork(ctx, toAgent)
	return m.DB.GetWorkItem(ctx, id)
}

// SetWorkPaused sets "pause after current": the active item finishes, the next one is not started. Resuming
// dispatches the next ready item when nothing is active.
func (m *Manager) SetWorkPaused(ctx context.Context, agentID string, paused bool) (WorkQueue, error) {
	if _, err := m.workAgent(ctx, agentID); err != nil {
		return WorkQueue{}, err
	}
	if err := m.DB.SetWorkPaused(ctx, agentID, paused); err != nil {
		return WorkQueue{}, err
	}
	if !paused {
		m.dispatchWork(ctx, agentID, false)
	}
	m.publishWork(ctx, agentID)
	return m.Queue(ctx, agentID)
}

// CompleteWork marks an item done with its receipt. It is explicit and idempotent: completing a done item changes
// nothing and returns it. When the item is linked to an assignment whose requirements are not met, completion is
// refused with the reason. A real completion dispatches the next ready item (unless paused) and, when nothing is
// left, fires queue_drained boops. changed reports whether this call did the completing.
func (m *Manager) CompleteWork(ctx context.Context, id string, r WorkReceipt) (w store.WorkItem, changed bool, err error) {
	if w, err = m.DB.GetWorkItem(ctx, id); err != nil {
		return w, false, err
	}
	if err := m.RequireOwner(ctx, "agent", w.AgentID); err != nil {
		return w, false, err
	}
	if w.State == "done" {
		return w, false, nil
	}
	if w.State == "cancelled" {
		return w, false, badf("the item was cancelled")
	}
	if err := m.workGate(ctx, w); err != nil {
		return w, false, err
	}
	if r.Commits == nil {
		r.Commits = []string{}
	}
	if r.Decisions == nil {
		r.Decisions = []string{}
	}
	raw, _ := json.Marshal(r)
	w, changed, err = m.DB.WorkTransition(ctx, id, "done", []string{"queued", "active", "waiting", "saved"}, func(x *store.WorkItem, _ string) {
		x.Receipt, x.BlockedReason = raw, ""
	})
	if err != nil || !changed {
		return w, false, err
	}
	m.advanceWork(ctx, w.AgentID, true)
	m.publishWork(ctx, w.AgentID)
	return w, true, nil
}

// workGate refuses completion while the linked assignment is active and its requirements are unmet.
func (m *Manager) workGate(ctx context.Context, w store.WorkItem) error {
	if w.AssignmentID == "" {
		return nil
	}
	asg, err := m.DB.GetAssignment(ctx, w.AssignmentID)
	if err != nil || asg.State != "active" {
		return nil // gone or superseded: nothing left to wait for
	}
	v, err := m.AssignmentVerificationOf(ctx, asg.AgentID, asg.ID)
	if err != nil {
		return nil
	}
	if v.Completion.State == completionSatisfied {
		return nil
	}
	reason := strings.Join(v.Completion.Reasons, "; ")
	if reason == "" {
		reason = "requirements are not met"
	}
	return badf("the linked assignment is not complete yet: %s", reason)
}

// BlockWork parks an item as waiting with a reason and dispatches the next independent ready item.
func (m *Manager) BlockWork(ctx context.Context, id, reason string) (store.WorkItem, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return store.WorkItem{}, badf("say what the item is blocked on")
	}
	w, err := m.DB.GetWorkItem(ctx, id)
	if err != nil {
		return w, err
	}
	if err := m.RequireOwner(ctx, "agent", w.AgentID); err != nil {
		return w, err
	}
	w, changed, err := m.DB.WorkTransition(ctx, id, "waiting", []string{"active", "queued"}, func(x *store.WorkItem, _ string) { x.BlockedReason = reason })
	if errors.Is(err, store.ErrWorkState) {
		return w, badf("only an active or queued item can be blocked (it is %s)", w.State)
	}
	if err != nil {
		return w, err
	}
	if !changed { // already waiting: just refresh the reason
		w, _, _ = m.DB.WorkTransition(ctx, id, "waiting", []string{"waiting"}, nil)
		return w, nil
	}
	m.advanceWork(ctx, w.AgentID, false)
	m.publishWork(ctx, w.AgentID)
	return w, nil
}

// NextWork returns the active item, or starts the next ready one even when the queue is paused (an explicit ask).
// nil when there is nothing to start.
func (m *Manager) NextWork(ctx context.Context, agentID string) (*store.WorkItem, error) {
	if _, err := m.workAgent(ctx, agentID); err != nil {
		return nil, err
	}
	open, _, err := m.DB.ListWork(ctx, agentID, 0)
	if err != nil {
		return nil, err
	}
	for i := range open {
		if open[i].State == "active" {
			return &open[i], nil
		}
	}
	if w := m.dispatchWork(ctx, agentID, true); w != nil {
		m.publishWork(ctx, agentID)
		return w, nil
	}
	return nil, nil
}

// advanceWork runs after an item left "active" explicitly: dispatch the next ready item unless paused; after a
// completion that leaves nothing outstanding, fire queue_drained.
func (m *Manager) advanceWork(ctx context.Context, agentID string, completed bool) {
	if m.dispatchWork(ctx, agentID, false) != nil || !completed {
		return
	}
	if out, err := m.DB.WorkOutstanding(ctx, agentID); err == nil && !out {
		m.fireQueueDrained(ctx, agentID)
	}
}

// dispatchWork claims the next ready item (compare-and-set in the DB) and delivers it to the Purrvisor. force
// ignores the paused flag. Returns the dispatched item, or nil.
func (m *Manager) dispatchWork(ctx context.Context, agentID string, force bool) *store.WorkItem {
	workMu.Lock()
	defer workMu.Unlock()
	if !force {
		if p, err := m.DB.WorkPaused(ctx, agentID); err != nil || p {
			return nil
		}
	}
	a, err := m.DB.GetAgent(ctx, agentID)
	if err != nil || a.EndedAt != 0 || a.NodeID != m.NodeID {
		return nil
	}
	w, ok, err := m.DB.ClaimNextWork(ctx, agentID)
	if err != nil {
		slog.Warn("work dispatch", "agent", agentID, "err", err)
		return nil
	}
	if !ok {
		return nil
	}
	m.armQueueDrained(ctx, agentID)
	m.deliverWork(ctx, a, w)
	return &w
}

func (m *Manager) deliverWork(ctx context.Context, a store.Agent, w store.WorkItem) {
	m.Poke(a.ID, workDispatchText(w))
	m.DB.MarkWorkDispatched(ctx, w.ID)
}

var intentHints = map[string]string{
	"do":          "Do the work.",
	"investigate": "Investigate and report what you find; change nothing unless it is needed to find out.",
	"discuss":     "Discuss first: bring back options (with a recommendation) before implementing anything.",
	"review":      "Review it and report your findings.",
}

func workDispatchText(w store.WorkItem) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Work queue: your next item (id %s, intent: %s).\n\n%s\n\n%s", w.ID, w.Intent, w.Text, intentHints[w.Intent])
	if src := describeSourceRef(w.SourceRef); src != "" {
		fmt.Fprintf(&sb, "\nSource: %s", src)
	}
	if w.AssignmentID != "" {
		fmt.Fprintf(&sb, "\nLinked assignment: %s (the item cannot be completed while its requirements are unmet).", w.AssignmentID)
	}
	fmt.Fprintf(&sb, "\n\nWhen the item is really finished, call work_complete with item=%s and a receipt. Waiting for kittens, checks or approval does not finish it; if you are blocked, call work_block with the reason and the next item starts.", w.ID)
	return sb.String()
}

func describeSourceRef(raw json.RawMessage) string {
	var o map[string]any
	if json.Unmarshal(raw, &o) != nil || len(o) == 0 {
		return ""
	}
	kind, _ := o["kind"].(string)
	id, _ := o["id"].(string)
	switch {
	case kind != "" && id != "":
		return kind + " " + id
	case id != "":
		return id
	}
	return string(raw)
}

// ResumeQueues runs after a node start (and is safe to run any time): active items whose dispatch message was
// never recorded are re-delivered, and queues that have ready items but nothing active start them. It derives
// everything from the database, so a restart never dispatches an item twice.
func (m *Manager) ResumeQueues() {
	ctx := context.Background()
	if ws, err := m.DB.UndispatchedWork(ctx); err == nil {
		for _, w := range ws {
			if a, err := m.DB.GetAgent(ctx, w.AgentID); err == nil && a.NodeID == m.NodeID && a.EndedAt == 0 {
				m.deliverWork(ctx, a, w)
			}
		}
	}
	if ids, err := m.DB.AgentsWithReadyWork(ctx); err == nil {
		for _, id := range ids {
			if m.dispatchWork(ctx, id, false) != nil {
				m.publishWork(ctx, id)
			}
		}
	}
}
