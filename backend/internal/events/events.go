// Package events persists and fans out node events (the UI stream).
package events

import (
	"context"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Bus persists events and broadcasts them to subscribers.
type Bus struct {
	db   *store.DB
	mu   sync.Mutex
	subs map[chan store.Event]struct{}
}

func New(db *store.DB) *Bus { return &Bus{db: db, subs: map[chan store.Event]struct{}{}} }

// Publish stores and broadcasts an event. Transient events (high-volume, e.g. deltas) are not stored.
func (b *Bus) Publish(typ, agentID, projectID string, payload any) store.Event {
	var e store.Event
	if typ == "message.delta" || typ == "task.output" {
		e = store.Event{At: store.Now(), Type: typ, AgentID: agentID, ProjectID: projectID}
		e.Payload = mustJSON(payload)
	} else {
		var err error
		e, err = b.db.AddEvent(context.Background(), typ, agentID, projectID, payload)
		if err != nil {
			return e
		}
	}
	b.mu.Lock()
	for ch := range b.subs {
		select {
		case ch <- e:
		default: // slow consumer: drop; client can resume with ?after=
		}
	}
	b.mu.Unlock()
	return e
}

// Subscribe returns a channel of future events and a cancel func.
func (b *Bus) Subscribe() (<-chan store.Event, func()) {
	ch := make(chan store.Event, 256)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}
