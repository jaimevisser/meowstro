package store

import (
	"encoding/json"

	"github.com/jaimevisser/meowstro/backend/internal/provider"
)

// JSON shapes follow docs/api.md.

type Capabilities struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	InContainer bool   `json:"in_container"`
	Docker      struct {
		Mode   string `json:"mode"`
		Detail string `json:"detail,omitempty"`
	} `json:"docker"`
	Git     bool `json:"git"`
	GH      bool `json:"gh"`
	Browser bool `json:"browser"`
	// Mesh is the node's mesh protocol version (design/mesh-one-workspace.md §3): 2 = signature v2; absent on nodes
	// built before slice R1, which sign and accept v1 only.
	Mesh int `json:"mesh,omitempty"`
}

type Node struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	IsSelf       bool            `json:"is_self"`
	URL          string          `json:"url"`
	Status       string          `json:"status"`
	Capabilities json.RawMessage `json:"capabilities"`
	LastSeenAt   int64           `json:"last_seen_at"`
	AuthToken    string          `json:"-"`
	Fingerprint  string          `json:"fingerprint,omitempty"` // of the pinned Ed25519 key (docs/sync.md stage 4b)
	KeyChanged   bool            `json:"key_changed,omitempty"` // the peer now presents another key; no secrets or calls until re-paired
}

type AccountNode struct {
	NodeID   string `json:"node_id"`
	NodeName string `json:"node_name"`
	// Status is what the owning node stores: ready, logged_out and error are the login state; token_pending = a synced
	// token account whose sealed token has not reached the node yet; cli_missing = the provider CLI is not installed
	// there. Each node writes only its own rows (they sync as owned rows, docs/sync.md).
	Status string `json:"status" enum:"ready,logged_out,error,token_pending,cli_missing"`
	// Readiness is Status as the UI shows it (see Readiness).
	Readiness string `json:"readiness" enum:"ready,needs_sign_in,token_pending,cli_missing"`
	// Hint says what to do: the install hint for cli_missing, why for the other non-ready states, "" when ready.
	Hint     string `json:"hint"`
	HomePath string `json:"-"`
}

// Account node statuses (account_node.status). The first three are the login state the login flows write; the
// readiness check (core.RefreshAccountReadiness) writes the last two.
const (
	AccountReady        = "ready"
	AccountLoggedOut    = "logged_out"
	AccountError        = "error"
	AccountTokenPending = "token_pending"
	AccountCLIMissing   = "cli_missing"
)

// Readiness maps an account_node status to the readiness the UI shows: ready, needs_sign_in (logged_out, error or
// an unknown value), token_pending, cli_missing.
func Readiness(status string) string {
	switch status {
	case AccountReady, AccountTokenPending, AccountCLIMissing:
		return status
	}
	return "needs_sign_in"
}

// readinessHint is the AccountNode.Hint of a status on a node for an account of provider prov.
func readinessHint(status, prov, node string) string {
	switch status {
	case AccountReady:
		return ""
	case AccountCLIMissing:
		if h := provider.InstallHint(prov); h != "" {
			return "The " + prov + " CLI is not installed on " + node + ". " + h
		}
		return "The " + prov + " CLI is not installed on " + node + "."
	case AccountTokenPending:
		return "The account's token has not reached " + node + " yet: a node that holds it has to come online."
	case AccountError:
		return "The last sign-in check on " + node + " failed: sign in again."
	}
	return "Not signed in on " + node + "."
}

type Account struct {
	ID             string          `json:"id"`
	Provider       string          `json:"provider"`
	Protocol       string          `json:"protocol"`
	Label          string          `json:"label"`
	Command        string          `json:"command"`
	CredentialKind string          `json:"credential_kind"`
	Env            json.RawMessage `json:"env,omitempty"`
	Settings       json.RawMessage `json:"settings,omitempty"` // provider specific, e.g. ollama {model, idle_stop_secs}
	// MeterNodeID is the Claude account's meter node: the one node with a browser login, which reads the usage meter
	// (a setup-token cannot) and hands its readings to the other nodes, which run on the synced token. "" = none.
	// Stored as settings.meter_node_id, so it syncs with the account (docs/providers.md "Credential portability").
	MeterNodeID string        `json:"meter_node_id,omitempty"`
	Nodes       []AccountNode `json:"nodes"`
	CreatedAt   int64         `json:"created_at"`
}

type UsageWindow struct {
	Window   string  `json:"window"`
	Used     float64 `json:"used"`
	Quota    float64 `json:"quota"`
	Percent  float64 `json:"percent"`
	ResetsAt int64   `json:"resets_at"`
}

type Usage struct {
	AccountID string        `json:"account_id"`
	Label     string        `json:"label"`
	Windows   []UsageWindow `json:"windows"`
	Error     string        `json:"error,omitempty"` // why the live meter could not be read (see node.log)
}

type Replica struct {
	NodeID   string `json:"node_id"`
	NodeName string `json:"node_name"`
	SyncedAt int64  `json:"synced_at"`
	RepoPath string `json:"-"`
	IsOrigin bool   `json:"is_origin"`
}

type Project struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	UpstreamKind  string          `json:"upstream_kind"`
	UpstreamURL   string          `json:"upstream_url"`
	DefaultBranch string          `json:"default_branch"`
	Context       string          `json:"context"`
	Settings      json.RawMessage `json:"settings"`
	AgentCount    int             `json:"agent_count"`
	// GitCredentialID is the explicit choice; GitCredential is the one actually used (explicit, else host match), read-only.
	GitCredentialID *string        `json:"git_credential_id"`
	GitCredential   *GitCredential `json:"git_credential"`
	Replicas        []Replica      `json:"replicas"`
	CreatedAt       int64          `json:"created_at"`
}

// GitCredential is a repo credential. The token is never part of it.
type GitCredential struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	Host      string `json:"host,omitempty"`
	Username  string `json:"username"`
	CreatedAt int64  `json:"created_at,omitempty"`
}

type Changes struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

type Agent struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Kind           string          `json:"kind"`
	AvatarSeed     string          `json:"avatar_seed"`
	ProjectID      string          `json:"project_id"`
	ProjectIDs     []string        `json:"project_ids"`
	ParentID       string          `json:"parent_id"`
	ParentName     string          `json:"parent_name"`
	NodeID         string          `json:"node_id"`
	NodeName       string          `json:"node_name"`
	Replica        bool            `json:"replica"` // owned by another node: read-only here (writes answer 409 replica)
	AccountID      string          `json:"account_id"`
	AccountLabel   string          `json:"account_label"`
	SupportsImages bool            `json:"supports_images"` // the account's provider can take images in chat
	Status         string          `json:"status"`
	StatusText     string          `json:"status_text"`
	Branch         string          `json:"branch"`
	WorktreePath   string          `json:"worktree_path"`
	Context        string          `json:"context"`
	Settings       json.RawMessage `json:"settings"`
	Changes        Changes         `json:"changes"`
	TasksRunning   int             `json:"tasks_running"` // running + queued: a cat with only queued tasks is not idle
	TasksQueued    int             `json:"tasks_queued"`
	Epoch          int             `json:"epoch"`
	AccountChoice  *AccountChoice  `json:"account_choice,omitempty"` // set only on a spawn that picked the account automatically
	ReadyToLand    bool            `json:"ready_to_land,omitempty"`  // set by AgentView: done with unlanded commits for long enough (janitor)
	CreatedAt      int64           `json:"created_at"`
	EndedAt        int64           `json:"ended_at,omitempty"`
	ContextTokens  int64           `json:"context_tokens"`          // last call's total input of the current session; 0 unknown
	ContextWindow  int64           `json:"context_window"`          // model context window of the current session when the provider reports it (Copilot); 0 unknown
	TokensTotal    int64           `json:"tokens_total"`            // in+out+cache of the recorded turns (90 days)
	WeightedTokens int64           `json:"weighted_tokens"`         // cost-weighted tokens of the recorded turns (90 days): input 1, output 5, cache read 0.1, cache write 1.25
	CreditsTotal   *float64        `json:"credits_total,omitempty"` // AI credits of the recorded turns (90 days); omitted when no turn reported credits
	Reuse          *ReuseAdvice    `json:"reuse,omitempty"`         // set by GET /agents/{id} only
}

type Worktree struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	AgentID   string `json:"agent_id"`
	NodeID    string `json:"node_id"`
	Path      string `json:"path"`
	Branch    string `json:"branch"`
	BaseRef   string `json:"base_ref"`
	State     string `json:"state"`
}

type Session struct {
	ID                string
	AgentID           string
	ProviderSessionID string
	StartedAt         int64
	CreditsNano       int64 // Copilot: last cumulative totalNanoAiu seen in this session
	RecapPending      bool  // started by an account switch: the first turn gets a recap of the earlier transcript
}

type Message struct {
	ID        string          `json:"id"`
	SessionID string          `json:"session_id"`
	AgentID   string          `json:"agent_id"`
	Seq       int             `json:"seq"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	CreatedAt int64           `json:"created_at"`
	From      *CatRef         `json:"from,omitempty"` // the cat that sent it, if it came from another cat
	// Delivery of a queued message (migration 0036): queued, turn, mid_turn or dropped; empty when not tracked.
	Delivery    string `json:"delivery,omitempty"`
	DeliveredAt int64  `json:"delivered_at,omitempty"`
}

type FeedItem struct {
	ID          string          `json:"id"`
	AgentID     string          `json:"agent_id"`
	AgentName   string          `json:"agent_name"`
	AvatarSeed  string          `json:"avatar_seed"`
	Kind        string          `json:"kind"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	Options     json.RawMessage `json:"options"`
	DiffRef     json.RawMessage `json:"diff_ref"`
	Attachments []string        `json:"attachments"`
	State       string          `json:"state"`
	Answer      string          `json:"answer"`
	CreatedAt   int64           `json:"created_at"`
	ResolvedAt  int64           `json:"resolved_at,omitempty"`
}

type Attachment struct {
	ID     string
	Mime   string
	Data   []byte
	SHA256 string
	Size   int64
	Remote bool // replicated metadata whose bytes have not been fetched (blob_state 'remote')
	AttachmentInfo
}

// AttachmentInfo records what an upload looked like before and after downscaling (0 = unknown).
type AttachmentInfo struct {
	Width, Height         int   // stored pixel size
	OrigWidth, OrigHeight int   // pixel size as uploaded
	OrigSize              int64 // byte size as uploaded (Attachment.Size is the stored size)
}

type CanvasItem struct {
	ID        string          `json:"id"`
	ProjectID string          `json:"project_id"`
	Type      string          `json:"type"`
	X         float64         `json:"x"`
	Y         float64         `json:"y"`
	W         float64         `json:"w"`
	H         float64         `json:"h"`
	Z         int             `json:"z"`
	Data      json.RawMessage `json:"data"`
}

type CanvasEdge struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	From      string `json:"from_item"`
	To        string `json:"to_item"`
	Label     string `json:"label"`
}

type Task struct {
	ID            string          `json:"id"`
	AgentID       string          `json:"agent_id"`
	Name          string          `json:"name"`
	Command       string          `json:"command"`
	Cwd           string          `json:"cwd"`
	State         string          `json:"state"`
	ExitCode      *int            `json:"exit_code"`
	WakeOn        json.RawMessage `json:"wake_on"`
	Detached      bool            `json:"detached"`
	StartedAt     int64           `json:"started_at"`
	EndedAt       int64           `json:"ended_at,omitempty"`
	AssignmentID  *string         `json:"assignment_id"` // nil = historical: informational only
	HeadStart     string          `json:"head_start"`    // "" = git unknown
	HeadEnd       string          `json:"head_end"`
	DirtyStart    int             `json:"dirty_start"`
	DirtyEnd      int             `json:"dirty_end"`
	Heavy         bool            `json:"heavy"`
	QueuedAt      int64           `json:"queued_at,omitempty"`
	QueuePos      int             `json:"queue_position,omitempty"` // 1-based, only while queued (set by the manager)
	AgentName     string          `json:"agent_name,omitempty"`     // node-wide listing only
	NodeID        string          `json:"node_id,omitempty"`        // worker node of a placed task ("" = local)
	NodeName      string          `json:"node_name,omitempty"`      // (set by the manager)
	Placement     string          `json:"placement"`                // local | pinned
	Snapshot      string          `json:"snapshot,omitempty"`       // snapshot commit a placed task ran on
	BaseHead      string          `json:"base_head,omitempty"`
	SnapshotDirty int             `json:"snapshot_dirty,omitempty"` // uncommitted files in the snapshot
	RemoteSeq     int             `json:"-"`
	Reason        string          `json:"reason,omitempty"`   // placed tasks: why failed / unknown / unreachable (display only)
	RetryOf       string          `json:"retry_of,omitempty"` // the task this one replaces
}

// Job is the worker side of a placed task: a command run for a paired node against a snapshot.
type Job struct {
	ID          string `json:"id"`
	Origin      string `json:"origin"`
	ProjectID   string `json:"project"`
	BaseHead    string `json:"base_head"`
	Snapshot    string `json:"snapshot"`
	Dirty       int    `json:"dirty"`
	Command     string `json:"command"`
	Cwd         string `json:"cwd"`
	TimeoutSecs int    `json:"timeout_secs"`
	State       string `json:"state"` // queued | running | exited | cancelled | lost
	ExitCode    *int   `json:"exit_code"`
	Reason      string `json:"reason,omitempty"`
	Unconfirmed bool   `json:"unconfirmed,omitempty"` // lost at a worker restart: its process may still be running
	CreatedAt   int64  `json:"created_at"`
	StartedAt   int64  `json:"started_at"`
	EndedAt     int64  `json:"ended_at"`
}

// JobChunk is a piece of job output.
type JobChunk struct {
	Seq  int    `json:"seq"`
	Data []byte `json:"data"`
}

// AssignmentCheck is a command the supervisor declares; a passing run of it verifies a code assignment.
type AssignmentCheck struct {
	Label   string `json:"label"`
	Command string `json:"command"`
}

// AssignmentAck is a supervisor's acknowledgement of a review or research assignment.
type AssignmentAck struct {
	By   string `json:"by"`
	At   int64  `json:"at"`
	Note string `json:"note"`
}

// AssignmentReport is the last report_done written on an assignment.
type AssignmentReport struct {
	Summary string `json:"summary"`
	At      int64  `json:"at"`
	Head    string `json:"head"`
	// Evidence is what the cat claimed with this report: references, never verified.
	Evidence []AssignmentEvidence `json:"-"`
	// Unverified is set when writing: the assignment was not verified at report time (code kind only).
	Unverified bool `json:"-"`
}

// AssignmentEvidence is one reference a cat claims for a submission: a file, a link or a commit. It is a claim,
// labelled as such, and is never fetched or validated.
type AssignmentEvidence struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Note string `json:"note,omitempty"`
}

// Requirement is one condition of completion: check (params.check = label of a declared check), supervisor_review,
// evidence, peer_review (params.reviewer = agent id) or human_signoff. Types are validated by core.
type Requirement struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"`
	Label  string         `json:"label,omitempty"`
	Params map[string]any `json:"params,omitempty"`
}

// AssignmentReview is an explicit decision (approve | return) on one requirement of one submission.
type AssignmentReview struct {
	AssignmentID  string `json:"assignment_id"`
	Submission    int    `json:"submission"`
	RequirementID string `json:"requirement"`
	Decision      string `json:"decision"`
	By            string `json:"by"`
	// ByID is the authenticated agent that decided a peer review; empty for a supervisor or the user.
	ByID string `json:"by_id,omitempty"`
	Note string `json:"note,omitempty"`
	Head string `json:"head,omitempty"`
	At   int64  `json:"at"`
}

// Assignment is what a cat was asked to do. Stored as written; only its state and ack change afterwards.
type Assignment struct {
	ID         string            `json:"id"`
	AgentID    string            `json:"agent_id"`
	Seq        int               `json:"seq"`
	Goal       string            `json:"goal"`
	Scope      string            `json:"scope"`
	Acceptance string            `json:"acceptance"`
	Checks     []AssignmentCheck `json:"checks"`
	// Requirements is what was declared; empty = the defaults of Kind apply (core derives them).
	Requirements []Requirement `json:"requirements"`
	Constraints  string        `json:"constraints,omitempty"`
	Deliverables []string      `json:"deliverables"`
	// Submission counts report_dones; reviews bind to one submission. Evidence is what the last report claimed.
	Submission int                  `json:"submission"`
	Evidence   []AssignmentEvidence `json:"evidence"`
	Reviews    []AssignmentReview   `json:"reviews"`
	Kind       string               `json:"kind"`
	BaseHead   string               `json:"base_head"`
	State      string               `json:"state"`
	CreatedAt  int64                `json:"created_at"`
	ClosedAt   *int64               `json:"closed_at,omitempty"`
	Ack        *AssignmentAck       `json:"ack,omitempty"`
	Report     *AssignmentReport    `json:"report,omitempty"`
	// ReportedSummary and ReportedAt mirror Report: the cat's last report_done on this assignment (superseded ones too).
	ReportedSummary string `json:"reported_summary,omitempty"`
	ReportedAt      int64  `json:"reported_at,omitempty"`
	// SendBacks counts consecutive reports that left the assignment unverified; EscalatedAt is when the
	// supervising Purrvisor was told to step in (0 = not yet). Internal: surfaced through verification.
	SendBacks   int   `json:"-"`
	EscalatedAt int64 `json:"-"`
	// Replica: the cat runs on another node; this copy is read-only here (writes answer 409 replica).
	Replica bool `json:"replica"`
}

// ReuseAdvice is the deterministic guidance on what to do with a cat's context before giving it new work.
// Advice: fresh | reuse | compact | new | unknown | busy.
type ReuseAdvice struct {
	Advice string `json:"advice"`
	Reason string `json:"reason"`
}

type Event struct {
	ID        int64           `json:"id"`
	At        int64           `json:"at"`
	Type      string          `json:"type"`
	AgentID   string          `json:"agent_id"`
	ProjectID string          `json:"project_id"`
	Payload   json.RawMessage `json:"payload"`
}

type SearchHit struct {
	Kind    string `json:"kind"`
	RefID   string `json:"ref_id"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
}

// AccountChoice is the account an automatic spawn picked and why.
type AccountChoice struct {
	AccountID string `json:"account_id"`
	Reason    string `json:"reason"`
}
