package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// CatSpec describes a cat-to-cat message.
type CatSpec struct {
	From, To store.Agent
	Kind     string // prompt | answer | question | report | review | note | flag
	Text     string // markdown stored in the cat_message record
	ReplyTo  string // optional cat_message id
	// Deliver is the text the recipient's transcript and model get. Empty: "Message from <from>: <text>" for
	// prompt/answer/note, the text itself for question/report/review/flag (delivered as a system notification).
	Deliver string
	// RecordOnly stores the record (and publishes the event) without delivering anything to the recipient,
	// e.g. a report the recipient asked not to be notified about (notify_on).
	RecordOnly bool
	// Assignment (prompt only) makes the message open the recipient's next assignment; see deliverWithAssignment.
	Assignment *AssignmentSpec
}

// SendCatMessage is the one way a cat messages another: it validates, writes the cat_message record, delivers it
// to the recipient (transcript row attributed to the sender, then queued like any prompt) and publishes
// cat_message.created.
func (m *Manager) SendCatMessage(ctx context.Context, s CatSpec) (store.CatMessage, error) {
	if s.Assignment == nil {
		return m.sendCatMessage(ctx, s, "")
	}
	if s.Kind != "prompt" {
		return store.CatMessage{}, badf("an assignment needs kind prompt")
	}
	to, err := m.DB.GetAgent(ctx, s.To.ID)
	if err != nil {
		return store.CatMessage{}, err
	}
	as := *s.Assignment
	if strings.TrimSpace(as.Goal) == "" {
		as.Goal = s.Text
	}
	var cm store.CatMessage
	err = m.deliverWithAssignment(ctx, to, &as, func(asg store.Assignment) (err error) {
		if !isPlainAssignment(asg) {
			s.Deliver = deliveredText(asg, m.agentCwd(to), s.Text)
		}
		cm, err = m.sendCatMessage(ctx, s, asg.ID)
		return err
	})
	return cm, err
}

// sendCatMessage delivers a message; asgID is the assignment its turn binds to ("" for none).
func (m *Manager) sendCatMessage(ctx context.Context, s CatSpec, asgID string) (store.CatMessage, error) {
	s.Text = strings.TrimSpace(s.Text)
	if s.Text == "" {
		return store.CatMessage{}, badf("empty message")
	}
	if !store.CatMessageKinds[s.Kind] {
		return store.CatMessage{}, badf("invalid message kind %q", s.Kind)
	}
	if s.From.ID == "" || s.To.ID == "" || s.From.ID == s.To.ID {
		return store.CatMessage{}, badf("a cat message needs two different cats")
	}
	to, err := m.DB.GetAgent(ctx, s.To.ID)
	if err != nil {
		return store.CatMessage{}, err
	}
	if to.EndedAt != 0 && !s.RecordOnly {
		return store.CatMessage{}, badf("agent has ended")
	}
	if s.ReplyTo != "" {
		if _, err := m.DB.GetCatMessage(ctx, s.ReplyTo); err != nil {
			return store.CatMessage{}, badf("unknown reply_to %q", s.ReplyTo)
		}
	}
	m.catMu.Lock()
	defer m.catMu.Unlock()
	if n, _ := m.DB.CountCatMessagesFrom(ctx, s.From.ID, store.Now()-CatRateWindow); n >= CatRateLimit {
		return store.CatMessage{}, badf("slow down: at most %d cat messages per minute", CatRateLimit)
	}
	peers := !IsHierarchy(s.From, to)
	if peers {
		if pair, _ := m.DB.GetCatPair(ctx, s.From.ID, to.ID); pair.Paused {
			return store.CatMessage{}, badf("paused: %s and %s look stuck in a loop; the user has been asked whether they may continue", s.From.Name, to.Name)
		}
	}
	asUser := s.Kind == "prompt" || s.Kind == "answer" || s.Kind == "note"
	deliver := s.Deliver
	if deliver == "" {
		deliver = s.Text
		if asUser {
			deliver = "Message from " + s.From.Name + ": " + s.Text
		}
	}
	// the recipient sees the id, so it can reply_to it; the stored text stays clean
	id := store.NewID()
	deliver += "\n\n[message id: " + id + "]"
	rec := store.CatMessage{ID: id, From: store.CatRef{ID: s.From.ID}, To: store.CatRef{ID: to.ID}, Kind: s.Kind, Text: s.Text, ReplyTo: s.ReplyTo}
	if !s.RecordOnly {
		role := "system"
		if asUser {
			role = "user"
		}
		if msg, ok := m.addMessageFrom(ctx, to, role, []map[string]any{{"type": "text", "text": deliver}}, s.From.ID); ok {
			rec.ChatMessageID = msg.ID
		}
	}
	var cc []string
	for _, sup := range m.supervisorCopies(ctx, s.From, to) {
		cc = append(cc, sup.ID)
	}
	cm, err := m.DB.AddCatMessageCC(ctx, rec, cc)
	if err != nil {
		return store.CatMessage{}, err
	}
	m.Bus.Publish("cat_message.created", to.ID, to.ProjectID, cm)
	if !s.RecordOnly {
		if asUser {
			m.enqueueWith(to.ID, deliver, nil, asgID)
		} else {
			m.enqueue(to.ID, "[meowstro notification] "+deliver)
		}
		// anything addressed to a cat that is not from its peer is outside input for its loop counters
		m.DB.ResetCatPairs(ctx, to.ID, s.From.ID)
	}
	if peers {
		if n, err := m.DB.BumpCatPair(ctx, s.From.ID, to.ID); err == nil && n >= CatLoopLimit {
			m.pauseLoop(ctx, s.From, to)
		}
	}
	return cm, nil
}

// liveSupervisor returns the live Purrvisor that supervises a kitten.
func (m *Manager) liveSupervisor(ctx context.Context, a store.Agent) (store.Agent, bool) {
	if a.Kind != "agent" || a.ParentID == "" {
		return store.Agent{}, false
	}
	sup, err := m.DB.GetAgent(ctx, a.ParentID)
	if err != nil || sup.Kind != "purrvisor" || sup.EndedAt != 0 {
		return store.Agent{}, false
	}
	return sup, true
}

// supervisorCopies are the Purrvisors that get a copy (cc) of a message: the live supervisor of either kitten,
// unless it is itself an end of the message. Copies are only visible through the API, never delivered.
func (m *Manager) supervisorCopies(ctx context.Context, from, to store.Agent) []store.Agent {
	var out []store.Agent
	seen := map[string]bool{from.ID: true, to.ID: true}
	for _, x := range []store.Agent{from, to} {
		if sup, ok := m.liveSupervisor(ctx, x); ok && !seen[sup.ID] {
			seen[sup.ID] = true
			out = append(out, sup)
		}
	}
	return out
}

// pauseLoop pauses two peers that look stuck in a loop: pokes their supervisors and asks the user with one Hairball.
func (m *Manager) pauseLoop(ctx context.Context, a, b store.Agent) {
	last, _ := m.DB.ListCatMessages(ctx, a.ID, b.ID, "", "", 6)
	var body strings.Builder
	body.WriteString(fmt.Sprintf("%s and %s exchanged %d messages without any outside input, so their conversation is paused. Last messages:\n", a.Name, b.Name, CatLoopLimit))
	for i := len(last) - 1; i >= 0; i-- {
		if last[i].From.ID == a.ID || last[i].From.ID == b.ID {
			body.WriteString(fmt.Sprintf("\n**%s → %s** (%s): %s\n", last[i].From.Name, last[i].To.Name, last[i].Kind, truncate(last[i].Text, 400)))
		}
	}
	f, err := m.PostFeed(ctx, FeedSpec{AgentID: a.ID, Kind: "question", Title: a.Name + " and " + b.Name + " look stuck in a loop", Body: body.String(),
		Options: []string{CatLoopAnswer, CatLoopKeep}})
	feedID := ""
	if err == nil {
		feedID = f.ID
	}
	m.DB.PauseCatPair(ctx, a.ID, b.ID, feedID)
	for _, sup := range m.supervisorCopies(ctx, a, b) {
		m.Poke(sup.ID, fmt.Sprintf("%s and %s look stuck in a loop (%d messages without outside input). Their conversation is paused and the user has been asked.", a.Name, b.Name, CatLoopLimit))
	}
}

// loopAnswered handles the user's answer to a loop Hairball. It reports whether the feed item was one.
func (m *Manager) loopAnswered(ctx context.Context, feedID, answer string) bool {
	pair, ok := m.DB.CatPairByFeed(ctx, feedID)
	if !ok {
		return false
	}
	if answer != CatLoopAnswer {
		return true // Keep paused: the item is resolved, the pause stays
	}
	m.DB.ResumeCatPair(ctx, pair.A, pair.B)
	for _, id := range []string{pair.A, pair.B} {
		m.Poke(id, "The user let your conversation with the other cat continue.")
	}
	return true
}

// WouldNotifyParent reports whether NotifyParent would poke the parent for an event of this kind (agent's notify_on).
func WouldNotifyParent(a store.Agent, kind string) bool {
	return a.ParentID != "" && notifyAllows(a, kind)
}
