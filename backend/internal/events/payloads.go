package events

// Typed payloads for the events whose payload is not a whole domain object (docs/contract/api.json lists every event
// type with its payload). They replace map literals; the wire JSON is unchanged: a map marshals its keys sorted, so
// each struct declares its fields in key order, and a key the map only set sometimes is a pointer or omitempty.

// Ptr returns a pointer to v, for the optional fields of a payload.
func Ptr[T any](v T) *T { return &v }

// AgentPatch (agent.updated) carries only the fields of the agent that changed; a nil field is absent. Other
// agent.updated events carry the whole store.Agent.
type AgentPatch struct {
	AvatarSeed    *string `json:"avatar_seed,omitempty"`
	Committed     *bool   `json:"committed,omitempty"`
	ContextTokens *int64  `json:"context_tokens,omitempty"`
	ContextWindow *int64  `json:"context_window,omitempty"`
	Ended         *bool   `json:"ended,omitempty"`
	Merged        *bool   `json:"merged,omitempty"`
	Name          *string `json:"name,omitempty"`
	ReadyToLand   *bool   `json:"ready_to_land,omitempty"` // janitor: done with unlanded commits for long enough
	Status        *string `json:"status,omitempty"`
	StatusText    *string `json:"status_text,omitempty"`
}

// TaskUpdate (task.updated): a background task changed state or queue position.
type TaskUpdate struct {
	ExitCode      *int   `json:"exit_code,omitempty"`
	NodeID        string `json:"node_id,omitempty"` // the worker node of a placed task
	QueuePosition *int   `json:"queue_position,omitempty"`
	Reason        string `json:"reason,omitempty"`
	State         string `json:"state"`
	TaskID        string `json:"task_id"`
}

// TaskOutput (task.output, transient): new output up to seq; clients fetch it.
type TaskOutput struct {
	Seq    int    `json:"seq"`
	TaskID string `json:"task_id"`
}

// MessageDelta (message.delta, transient): streamed assistant text.
type MessageDelta struct {
	Text string `json:"text"`
}

// AssignmentUpdated (assignment.updated): an assignment was created, closed, acknowledged or re-verified.
type AssignmentUpdated struct {
	AgentID string `json:"agent_id"`
	ID      string `json:"id"`
	State   string `json:"state"`
}

// Ref (boop.deleted, project.deleted, and secrets.changed from a sync): the id of the row.
type Ref struct {
	ID string `json:"id"`
}

// CanvasChanged (canvas.changed): the item that changed; empty when several did (the client refetches the canvas).
type CanvasChanged struct {
	ItemID string `json:"item_id,omitempty"`
}

// NodeStatus (node.status): a peer went online or offline. Other node.status events carry the whole store.Node.
type NodeStatus struct {
	NodeID string `json:"node_id"`
	Status string `json:"status"`
}

// SyncUpdated (sync.updated): memory, shared-table, snapshot or blob sync state changed.
type SyncUpdated struct {
	Kind   string `json:"kind,omitempty"`    // ops, snapshot, blobs; empty for memory sync with a peer
	NodeID string `json:"node_id,omitempty"` // the peer, when one is involved
}

// KnowledgeUpdated (knowledge.updated): a log line, a manual or a memory sync pull.
type KnowledgeUpdated struct {
	Kind    string `json:"kind"`    // log, manual, sync
	Project string `json:"project"` // the log's project id; empty for global
}

// AccountUpdated (account.updated): an account changed; empty when any may have. A shared-table sync names it by
// id (account_id elsewhere).
type AccountUpdated struct {
	AccountID string `json:"account_id,omitempty"`
	ID        string `json:"id,omitempty"`
}

// UsageUpdated (usage.updated): fresh usage numbers for an account.
type UsageUpdated struct {
	AccountID string `json:"account_id"`
}

// UsageSuggestions (usage.suggestions): the number of balancing suggestions now.
type UsageSuggestions struct {
	Count int `json:"count"`
}

// GitCredentialsChanged (git_credentials.changed): a repo credential was added, edited or deleted.
type GitCredentialsChanged struct {
	Deleted bool   `json:"deleted,omitempty"`
	ID      string `json:"id"`
}

// MCPServersChanged (mcp_servers.changed): a registry MCP server was added, edited or deleted.
type MCPServersChanged struct {
	Deleted bool   `json:"deleted,omitempty"`
	Name    string `json:"name"`
}

// SecretsChanged (secrets.changed): a vault secret changed; never carries a value. project_id is null for a global
// secret. A change applied by a sync carries a Ref instead.
type SecretsChanged struct {
	ID        string  `json:"id"`
	ProjectID *string `json:"project_id"`
}

// SecretsAccessed (secrets.accessed): a cat fetched, or was refused, a secret on demand.
type SecretsAccessed struct {
	ID        string  `json:"id"`
	Outcome   string  `json:"outcome"`
	ProjectID *string `json:"project_id"` // null for a global secret
}

// MCPCall (mcp.call): a toy call failed; the error is masked.
type MCPCall struct {
	Error string `json:"error"`
	Tool  string `json:"tool"`
}
