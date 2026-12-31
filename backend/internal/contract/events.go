package contract

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/issuesync"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Event is one bus event type: what it means and the Go types its payload can be (a zero value of each). Most
// carry one type; a few carry either the whole object or a small patch.
type Event struct {
	Type     string
	Doc      string
	Payloads []any
}

// Events lists every event type the node publishes on /ws/events, sorted by type. A Bus.Publish with a type or
// payload not listed here fails the tests (TestPublishCallsAreInContract, and the payload check of the api e2e).
var Events = []Event{
	{"account.updated", "A provider account changed (login, edit, sync); empty when any may have.", []any{events.AccountUpdated{}}},
	{"agent.created", "A cat was spawned here or arrived by sync.", []any{store.Agent{}}},
	{"agent.updated", "A cat changed: the whole agent, or only the changed fields.", []any{store.Agent{}, events.AgentPatch{}}},
	{"assignment.updated", "An assignment was created, closed, acknowledged or re-verified.", []any{events.AssignmentUpdated{}}},
	{"backlog.updated", "A project's backlog changed; the payload is the whole backlog.", []any{core.Backlog{}}},
	{"boop.deleted", "A boop was removed.", []any{events.Ref{}}},
	{"boop.updated", "A boop was created, edited or fired.", []any{store.Boop{}}},
	{"canvas.changed", "A canvas item or edge changed; the client refetches the canvas.", []any{events.CanvasChanged{}}},
	{"cat_message.created", "A cat-to-cat message was sent.", []any{store.CatMessage{}}},
	{"feed.created", "A Hairball or Purr was posted.", []any{store.FeedItem{}}},
	{"feed.updated", "A feed item was answered, resolved or read.", []any{store.FeedItem{}}},
	{"git_credentials.changed", "A repo credential was added, edited or deleted.", []any{events.GitCredentialsChanged{}}},
	{"issue_sync.updated", "A project's issue sync settings or state changed.", []any{issuesync.Status{}}},
	{"knowledge.updated", "A log line or manual was written, or a memory sync pulled changes.", []any{events.KnowledgeUpdated{}}},
	{"local_model.pull", "Progress of a local model download.", []any{localmodel.PullStatus{}}},
	{"local_model.state", "The local model runtime changed state.", []any{localmodel.Status{}}},
	{"login.updated", "A provider login flow advanced.", []any{&core.Login{}}},
	{"mcp.call", "A toy call by a cat failed (the error is masked).", []any{events.MCPCall{}}},
	{"mcp_servers.changed", "A registry MCP server was added, edited or deleted.", []any{events.MCPServersChanged{}}},
	{"message.created", "A transcript message was stored.", []any{store.Message{}}},
	{"message.delta", "Streamed assistant text (transient).", []any{events.MessageDelta{}}},
	{"message.updated", "A transcript message changed in place (e.g. a queued message was delivered).", []any{store.Message{}}},
	{"node.status", "A node changed: the whole node, or a peer going online or offline.", []any{store.Node{}, events.NodeStatus{}}},
	{"project.created", "A project was added here or arrived by sync.", []any{store.Project{}}},
	{"project.deleted", "A project was removed.", []any{events.Ref{}}},
	{"project.updated", "A project changed.", []any{store.Project{}}},
	{"secrets.accessed", "A cat fetched, or was refused, a secret on demand.", []any{events.SecretsAccessed{}}},
	{"secrets.changed", "A vault secret changed (never carries a value).", []any{events.SecretsChanged{}, events.Ref{}}},
	{"sync.updated", "Memory, shared-table, snapshot or blob sync state changed.", []any{events.SyncUpdated{}}},
	{"task.output", "New background task output (transient); the client fetches it.", []any{events.TaskOutput{}}},
	{"task.updated", "A background task changed state or queue position.", []any{events.TaskUpdate{}}},
	{"usage.suggestions", "The number of balancing suggestions changed.", []any{events.UsageSuggestions{}}},
	{"usage.updated", "Fresh usage numbers for an account.", []any{events.UsageUpdated{}}},
	{"work.updated", "A Purrvisor's work queue changed; the payload is the whole queue.", []any{core.WorkQueue{}}},
}

// EventByType returns the catalog entry of typ.
func EventByType(typ string) (Event, bool) {
	for _, e := range Events {
		if e.Type == typ {
			return e, true
		}
	}
	return Event{}, false
}

// CheckPayload returns an error when typ is not in the catalog or payload is not one of its types. A nil payload
// is never allowed: use the empty value of the event's struct.
func CheckPayload(typ string, payload any) error {
	e, ok := EventByType(typ)
	if !ok {
		return fmt.Errorf("event %q is not in the contract (internal/contract Events)", typ)
	}
	var want []string
	for _, p := range e.Payloads {
		if reflect.TypeOf(p) == reflect.TypeOf(payload) {
			return nil
		}
		want = append(want, fmt.Sprintf("%T", p))
	}
	return fmt.Errorf("event %q: payload %T is not in the contract (want %s)", typ, payload, strings.Join(want, " or "))
}
