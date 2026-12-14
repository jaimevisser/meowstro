package core

import (
	"context"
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
}

// SendCatMessage is the one way a cat messages another: it validates, writes the cat_message record, delivers it
// to the recipient (transcript row attributed to the sender, then queued like any prompt) and publishes
// cat_message.created.
func (m *Manager) SendCatMessage(ctx context.Context, s CatSpec) (store.CatMessage, error) {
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
	asUser := s.Kind == "prompt" || s.Kind == "answer" || s.Kind == "note"
	deliver := s.Deliver
	if deliver == "" {
		deliver = s.Text
		if asUser {
			deliver = "Message from " + s.From.Name + ": " + s.Text
		}
	}
	rec := store.CatMessage{From: store.CatRef{ID: s.From.ID}, To: store.CatRef{ID: to.ID}, Kind: s.Kind, Text: s.Text, ReplyTo: s.ReplyTo}
	if !s.RecordOnly {
		role := "system"
		if asUser {
			role = "user"
		}
		if msg, ok := m.addMessageFrom(ctx, to, role, []map[string]any{{"type": "text", "text": deliver}}, s.From.ID); ok {
			rec.ChatMessageID = msg.ID
		}
	}
	cm, err := m.DB.AddCatMessage(ctx, rec)
	if err != nil {
		return store.CatMessage{}, err
	}
	m.Bus.Publish("cat_message.created", to.ID, to.ProjectID, cm)
	if !s.RecordOnly {
		if asUser {
			m.enqueue(to.ID, deliver)
		} else {
			m.enqueue(to.ID, "[meowstro notification] "+deliver)
		}
	}
	return cm, nil
}

// WouldNotifyParent reports whether NotifyParent would poke the parent for an event of this kind (agent's notify_on).
func WouldNotifyParent(a store.Agent, kind string) bool {
	return a.ParentID != "" && notifyAllows(a, kind)
}
