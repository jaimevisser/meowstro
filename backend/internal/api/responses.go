package api

import (
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/vault"
	"github.com/jaimevisser/meowstro/backend/internal/mcp"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Typed response bodies for the routes that used to answer a map literal, so docs/contract/api.json can describe
// them (internal/contract). The wire JSON is unchanged: a map marshals its keys sorted, so each struct declares its
// fields in key order and has no omitempty unless the map left the key out.

type okResponse struct {
	OK bool `json:"ok"`
}

// errorResponse is the body of every error (writeErr, catErr).
type errorResponse struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code string `json:"code"`
	// Epoch is the owning agent's epoch on the answering node, in a not_owner answer of POST /mesh/forward (which
	// uses this same body with code "not_owner").
	Epoch   int    `json:"epoch,omitempty"`
	Message string `json:"message"`
	Name    string `json:"name,omitempty"` // the secret a cat was refused (/cat/secrets)
}

// replicaErrorResponse is the 409 for a request another node owns (docs/api.md "Ownership classes").
type replicaErrorResponse struct {
	Error replicaError `json:"error"`
}

type replicaError struct {
	Code string `json:"code"`
	// Epoch is the owning agent's epoch on the answering node, in a not_owner answer of POST /mesh/forward (which
	// uses this same body with code "not_owner").
	Epoch   int    `json:"epoch,omitempty"`
	Message string `json:"message"`
	// OwnerName and OwnerNode name the node the request belongs to.
	OwnerName string `json:"owner_name"`
	OwnerNode string `json:"owner_node"`
	// OwnerOffline: a forward to the owner failed, so nothing was applied (except after reason timeout).
	OwnerOffline bool `json:"owner_offline,omitempty"`
	// Reason says why, with OwnerOffline: no_route, timeout (the one ambiguous case: it may have been applied, and
	// a retry with the same Idempotency-Key is safe), key_changed or revoked. Without OwnerOffline: unsupported (the
	// owner's version does not take forwarded writes).
	Reason string `json:"reason,omitempty"`
	// Since is when the owner last answered this node (unix ms), with OwnerOffline.
	Since int64 `json:"since,omitempty"`
}

type infoResponse struct {
	Identity core.IdentityDoc `json:"identity"`
	// KeepingAwake: the node holds a macOS idle-sleep assertion (caffeinate) because a cat or task is working.
	KeepingAwake bool       `json:"keeping_awake"`
	Node         store.Node `json:"node"`
	// PrimaryNodeID: the node the app should talk to first (synced setting; "" = not set, stay on this node).
	PrimaryNodeID string `json:"primary_node_id"`
	Version       string `json:"version"`
}

// primaryNodeResponse is the primary node setting (GET /info primary_node_id).
type primaryNodeResponse struct {
	NodeID string `json:"node_id"`
}

type nameResponse struct {
	Name string `json:"name"`
}

type idResponse struct {
	ID string `json:"id"`
}

type urlResponse struct {
	URL string `json:"url"`
}

type textResponse struct {
	Text string `json:"text"`
}

// terminalResponse names a PTY and the WebSocket to attach to it.
type terminalResponse struct {
	ID string `json:"id"`
	WS string `json:"ws"`
}

type assignmentsResponse struct {
	Assignments []store.Assignment `json:"assignments"`
}

type catMessagesPage struct {
	HasMore bool               `json:"has_more"`
	Items   []store.CatMessage `json:"items"`
}

type diffResponse struct {
	Path       string `json:"path"`
	TotalBytes int    `json:"total_bytes"`
	Truncated  bool   `json:"truncated"`
	Unified    string `json:"unified"`
}

type commitResponse struct {
	Committed bool `json:"committed"`
}

type mergeResponse struct {
	Merged         bool `json:"merged"`
	NothingToMerge bool `json:"nothing_to_merge"`
}

type taskLimitsResponse struct {
	HeavySlots int `json:"heavy_slots"`
}

type snapshotExcludeResponse struct {
	Exclude []string `json:"exclude"`
}

type taskOutputResponse struct {
	Cursor   int    `json:"cursor"`
	ExitCode *int   `json:"exit_code"`
	Next     int    `json:"next"`
	Output   string `json:"output"`
	State    string `json:"state"`
}

type backlogClaimResponse struct {
	Item     store.BacklogItem `json:"item"`
	WorkItem store.WorkItem    `json:"work_item"`
}

type backlogNextResponse struct {
	Item   *store.BacklogItem `json:"item"`
	Reason string             `json:"reason"`
}

type knowledgeLogsPage struct {
	Entries []core.LogEntry `json:"entries"`
	Next    *string         `json:"next"` // null on the last page
}

type knowledgeLogCreated struct {
	Entry     core.LogEntry `json:"entry"`
	Truncated bool          `json:"truncated"`
}

type meshCursorsResponse struct {
	MemoryHead string                       `json:"memory_head"`
	NodeID     string                       `json:"node_id"`
	Origins    map[string]store.OriginRange `json:"origins"`
}

type meshOpsPage struct {
	More bool       `json:"more"`
	Next int64      `json:"next"`
	Ops  []store.Op `json:"ops"`
}

type meshSnapshotPage struct {
	More bool            `json:"more"`
	Next string          `json:"next"`
	Rows []store.SnapRow `json:"rows"`
}

type meshRegisterResponse struct {
	Identity core.IdentityDoc `json:"identity"`
	OK       bool             `json:"ok"`
}

type meshSecretsResponse struct {
	Envelopes []store.Envelope `json:"envelopes"`
	NodeID    string           `json:"node_id"`
}

type workNextResponse struct {
	Item *store.WorkItem `json:"item"`
}

type workRedeliverResponse struct {
	Item   store.WorkItem `json:"item"`
	Queued bool           `json:"queued"`
}

type workCompleteResponse struct {
	Changed bool           `json:"changed"`
	Item    store.WorkItem `json:"item"`
}

type suggestionsExplainResponse struct {
	Skipped     []core.Skipped    `json:"skipped"`
	Suggestions []core.Suggestion `json:"suggestions"`
}

type canvasResponse struct {
	Edges []store.CanvasEdge `json:"edges"`
	Items []store.CanvasItem `json:"items"`
}

type pairingResponse struct {
	Enabled bool   `json:"enabled"`
	Key     string `json:"key"`
}

// nodeCredentialResponse is the only place a peer's token leaves the node (local token only, never in events or logs).
type nodeCredentialResponse struct {
	Token string `json:"token"`
	URL   string `json:"url"`
}

type attributionResponse struct {
	Default string `json:"default"`
	Email   string `json:"email"`
}

type syncSettingsResponse struct {
	HistoryDays int `json:"history_days"`
}

// keepAwakeResponse is the keep_awake setting and whether the node holds the idle-sleep assertion right now.
type keepAwakeResponse struct {
	KeepAwake    bool `json:"keep_awake"`
	KeepingAwake bool `json:"keeping_awake"`
}

// meshSettingsResponse is the node's mesh settings (node-local).
type meshSettingsResponse struct {
	AcceptV1 bool `json:"accept_v1"` // signature v1 accepted from peers that do not advertise capabilities.mesh = 2
}

type toysResponse struct {
	Defaults map[string][]string `json:"defaults"`
	Toys     []mcp.Toy           `json:"toys"`
}

type shutdownResponse struct {
	Restart      bool `json:"restart"`
	ShuttingDown bool `json:"shutting_down"`
}

type secretAskResponse struct {
	Ask []string `json:"ask"`
}

type secretFetchResponse struct {
	Secrets []vault.Fetched `json:"secrets"`
}

type storageResponse struct {
	AccountsDir  string   `json:"accounts_dir"`
	Configurable bool     `json:"configurable"`
	DataDir      string   `json:"data_dir"`
	DefaultDir   string   `json:"default_dir"`
	LastError    string   `json:"last_error"`
	Moves        []string `json:"moves"`
	StateDir     string   `json:"state_dir"`
}

type restartingResponse struct {
	Restarting bool `json:"restarting"`
}
