package core

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"sync"

	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The outbound sink: every path on which cat or user text leaves the node's memory (stored, published, posted to a
// tracker, returned to a provider) goes through this file, and here every text is masked with the vault values of
// the cat (or project) it belongs to (vault.Masker: ‹secret:NAME›). Masking is the default, not something a path
// opts into: the store, bus and tracker calls that carry such text are made only here. TestOutboundOnlyThroughSink
// fails on such a call anywhere else in core, api or mcp, unless the line (or the one above it) carries an explicit
// `outbound:raw <reason>` comment.
//
// Paths: search index (index, indexProject), transcript rows (addMessage*), message.delta events (deltaOut), task
// output (taskOut, taskChunk), feed items (createFeed), issue comments (projectText, wired into issuesync), MCP
// calls (Sink: args, results and the mcp.call event).

// catMask is the masker for everything a cat could fetch or was given (nil = nothing to mask).
func (m *Manager) catMask(ctx context.Context, a store.Agent) *vault.Masker {
	return m.Vault.CatMasker(ctx, a)
}

// projectText masks text that belongs to a project rather than a cat (issue comments, project index entries).
func (m *Manager) projectText(ctx context.Context, projectID, text string) string {
	return m.Vault.Masker(ctx, projectID).String(text)
}

// maskContent returns the message content with the cat's vault values replaced (raw and JSON-escaped).
func maskContent(k *vault.Masker, content any) any {
	if k.Empty() {
		return content
	}
	b, err := json.Marshal(content)
	if err != nil {
		return content
	}
	if out := k.JSON(b); !bytes.Equal(out, b) {
		return json.RawMessage(out)
	}
	return content
}

// index writes a search entry for a cat's content (every search_index write that carries cat or user text of a
// cat's project).
func (m *Manager) index(ctx context.Context, a store.Agent, kind, refID, title, body string) {
	k := m.catMask(ctx, a)
	m.DB.Index(ctx, kind, refID, k.String(title), k.String(body))
}

// indexProject writes the search entry of a project (its name and upstream URL), masked with the project's vault.
func (m *Manager) indexProject(ctx context.Context, p store.Project) {
	k := m.Vault.Masker(ctx, p.ID)
	m.DB.Index(ctx, "project", p.ID, k.String(p.Name), k.String(p.UpstreamURL))
}

// storeMessage writes a transcript row of the cat's session; delivery "" is the store default.
func (m *Manager) storeMessage(ctx context.Context, a store.Agent, sessionID, role string, content any, fromAgentID, delivery string) (store.Message, error) {
	content = maskContent(m.catMask(ctx, a), content)
	if delivery == "" {
		return m.DB.AddMessageFrom(ctx, sessionID, role, content, fromAgentID)
	}
	return m.DB.AddMessageDelivery(ctx, sessionID, role, content, fromAgentID, delivery)
}

// createFeed stores a feed item of the cat with its title and body masked, and indexes it.
func (m *Manager) createFeed(ctx context.Context, a store.Agent, f store.FeedItem) (store.FeedItem, error) {
	k := m.catMask(ctx, a)
	f.Title, f.Body = k.String(f.Title), k.String(f.Body)
	f, err := m.DB.CreateFeedItem(ctx, f)
	if err != nil {
		return f, err
	}
	m.index(ctx, a, "feed", f.ID, f.Title, f.Body)
	return f, nil
}

// deltaOut publishes a turn's live text (message.delta) with the cat's values masked. A tail that could be the
// start of a value is held back until it can be decided.
type deltaOut struct {
	m      *Manager
	a      store.Agent
	stream *vault.Stream // nil = nothing to mask
}

func (m *Manager) delta(ctx context.Context, a store.Agent) *deltaOut {
	return &deltaOut{m: m, a: a, stream: m.catMask(ctx, a).Stream()}
}

// push publishes a chunk (an empty one too when nothing is masked, as before the sink).
func (d *deltaOut) push(text string) {
	if txt := d.stream.Push([]byte(text)); len(txt) > 0 || d.stream == nil {
		d.m.Bus.Publish("message.delta", d.a.ID, d.a.ProjectID, events.MessageDelta{Text: string(txt)})
	}
}

// reset drops a held-back tail: the whole message is stored (masked) next, the tail is part of it.
func (d *deltaOut) reset() { d.stream.Reset() }

// close publishes whatever is still held back.
func (d *deltaOut) close() {
	if d.stream == nil {
		return
	}
	d.stream.Final()
	if tail := d.stream.Push(nil); len(tail) > 0 {
		d.m.Bus.Publish("message.delta", d.a.ID, d.a.ProjectID, events.MessageDelta{Text: string(tail)})
	}
}

// taskOut stores a running task's output with the cat's values masked and announces it (task.output). Its lock
// is a leaf: it covers the masking state and the append, so chunks are stored in the order they were masked.
type taskOut struct {
	m      *Manager
	a      store.Agent
	taskID string
	mu     sync.Mutex
	stream *vault.Stream
}

func (m *Manager) taskOutput(ctx context.Context, a store.Agent, taskID string) *taskOut {
	return &taskOut{m: m, a: a, taskID: taskID, stream: m.catMask(ctx, a).Stream()}
}

// flush takes the pending output (take runs under t.mu, so taking, masking and storing keep their order across
// concurrent flushes), masks and stores it.
func (t *taskOut) flush(take func() []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	data := t.stream.Push(take())
	if len(data) == 0 {
		return
	}
	if seq, err := t.m.DB.AppendTaskOutput(context.Background(), t.taskID, data); err == nil {
		t.m.Bus.Publish("task.output", t.a.ID, t.a.ProjectID, events.TaskOutput{TaskID: t.taskID, Seq: seq})
	}
}

// final makes the next write return everything held back (the process ended).
func (t *taskOut) final() {
	t.mu.Lock()
	t.stream.Final()
	t.mu.Unlock()
}

// taskChunk stores one self-contained chunk of a placed task's output (relayed from the worker), masked.
func (m *Manager) taskChunk(ctx context.Context, a store.Agent, t store.Task, data []byte) {
	if s, err := m.DB.AppendTaskOutput(ctx, t.ID, m.catMask(ctx, a).Bytes(data)); err == nil {
		m.Bus.Publish("task.output", t.AgentID, a.ProjectID, events.TaskOutput{TaskID: t.ID, Seq: s})
	}
}

// Sink masks the text of one cat's MCP call: the arguments before a tool sees them (so nothing a cat echoes into a
// note, canvas item, purr or message is stored or synced with a value in it), the result returned to the provider
// and the mcp.call event. The values are read once per call.
type Sink struct{ k *vault.Masker }

// SinkFor is the outbound sink of one MCP call of the cat.
func (m *Manager) SinkFor(ctx context.Context, a store.Agent) Sink { return Sink{m.catMask(ctx, a)} }

// JSON masks JSON (raw and JSON-escaped values).
func (s Sink) JSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	return s.k.JSON(raw)
}

// Text masks text that may be plain or JSON (a rendered result, an error JSON): raw and JSON-escaped values.
func (s Sink) Text(t string) string {
	if s.k.Empty() || t == "" {
		return t
	}
	return string(s.k.JSON([]byte(t)))
}
