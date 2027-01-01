package api

import (
	"encoding/json"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Request bodies of the routes that bind an ad-hoc struct, named so docs/contract/api.json can describe them
// (routeIO). The names follow the route: <method><path without ids>Request.

type postAgentsProjectRequest struct {
	ProjectID string `json:"project_id"`
}

type patchAgentsRequest struct {
	Name       *string         `json:"name"`
	Context    *string         `json:"context"`
	AvatarSeed *string         `json:"avatar_seed"`
	Settings   json.RawMessage `json:"settings"`
	ProjectIDs *[]string       `json:"project_ids"`
	AccountID  *string         `json:"account_id"`
	KeepModel  bool            `json:"keep_model"`
}

type postAgentsMessagesRequest struct {
	Text        string
	Attachments []string
	Assignment  *core.AssignmentSpec `json:"assignment"`
}

type postAgentsCommitRequest struct{ Message string }

type postAgentsPrRequest struct{ Title, Body string }

type putSettingsTaskLimitsRequest struct {
	HeavySlots int `json:"heavy_slots"`
}

type putProjectsSnapshotExcludeRequest struct {
	Exclude []string `json:"exclude"`
}

type postTasksInputRequest struct{ Text string }

type addNodeRequest struct{ URL, Token, Key string }

type postAgentsAssignmentsAckRequest struct {
	Note string `json:"note"`
}

type postAgentsAssignmentsReviewRequest struct {
	Submission  int    `json:"submission"`
	Requirement string `json:"requirement"`
	Decision    string `json:"decision"`
	Note        string `json:"note"`
}

type postAgentsAssignmentsSignoffRequest struct {
	Submission  int    `json:"submission"`
	Requirement string `json:"requirement"`
	Decision    string `json:"decision"`
	Note        string `json:"note"`
}

type postAccountsRequest struct {
	store.Account
	Token string `json:"token"`
}

type patchAccountsRequest struct {
	Label, Command *string
	Settings       json.RawMessage
}

type postLocalModelPullRequest struct{ Model string }

type postAccountsStatusRequest struct{ Status string }

type putProvidersDefaultsRequest struct {
	Kind        string `json:"kind"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	ContextSize string `json:"context_size"`
}

type postLoginsRequest struct {
	Provider  string `json:"provider"`
	Label     string `json:"label"`
	Method    string `json:"method"`
	AccountID string `json:"account_id"`
}

type postLoginsInputRequest struct{ Text string }

type postAdminShutdownRequest struct {
	Restart bool `json:"restart"`
}

type postBacklogDepsRequest struct {
	DependsOn string `json:"depends_on"`
}

type postBacklogMoveRequest struct {
	Before string  `json:"before"`
	After  string  `json:"after"`
	Intent *string `json:"intent"`
}

// postBacklogReleaseRequest: intent, when set, moves the released item to that column in the same step.
type postBacklogReleaseRequest struct {
	Intent *string `json:"intent"`
}

type postBacklogClaimRequest struct {
	AgentID string `json:"agent_id"`
}

type patchCanvasItemsRequest struct {
	X, Y, W, H *float64
	Z          *int
	Data       json.RawMessage
}

type postFeedAnswerRequest struct {
	Answer      string
	Attachments []string
}

type postKnowledgeLogsRequest struct{ Text, Scope, Project string }

type putKnowledgeManualsRequest struct{ Body string }

// postMeshRegisterRequest is core.Registration: the calling node, its key and where it can be reached.
type postMeshRegisterRequest = core.Registration

type postMeshNudgeRequest struct {
	NodeID string `json:"node_id"`
}

type putAttributionRequest struct{ Email string }

// putSettingsPrimaryNodeRequest sets the node the app talks to first: a known node id, or "" to clear it.
type putSettingsPrimaryNodeRequest struct {
	NodeID string `json:"node_id"`
}

type putSettingsGeneralContextRequest struct {
	Text string `json:"text"`
}

type putSettingsSyncRequest struct {
	HistoryDays int `json:"history_days"`
}

type putSettingsKeepAwakeRequest struct {
	KeepAwake bool `json:"keep_awake"`
}

// putSettingsMeshRequest changes the node's mesh settings; an absent field is left as it is.
type putSettingsMeshRequest struct {
	AcceptV1 *bool `json:"accept_v1,omitempty"` // accept signature v1 from peers that do not advertise mesh 2
}

type patchNodesRequest struct{ Name string }

type postProjectsRequest struct {
	Name          string `json:"name"`
	UpstreamKind  string `json:"upstream_kind"`
	UpstreamURL   string `json:"upstream_url"`
	GitCredential string `json:"git_credential_id"`
}

type patchProjectsRequest struct {
	Name          *string         `json:"name"`
	DefaultBranch *string         `json:"default_branch"`
	Context       *string         `json:"context"`
	Settings      json.RawMessage `json:"settings"`
	GitCredential json.RawMessage `json:"git_credential_id"`
}

type postGitCredentialsRequest struct{ Kind, Label, Host, Token string }

type patchGitCredentialsRequest struct{ Label, Token *string }

type putToysDefaultsRequest struct {
	Kind     string   `json:"kind"`
	Disabled []string `json:"disabled"`
}

type postAgentsWorkReorderRequest struct {
	IDs []string `json:"ids"`
}

type postWorkTransferRequest struct {
	AgentID string `json:"agent_id"`
}

type postWorkCompleteRequest struct {
	Receipt core.WorkReceipt `json:"receipt"`
}

type postWorkBlockRequest struct {
	Reason string `json:"reason"`
}

type postStorageRequest struct {
	Path  string `json:"path"`
	Reset bool   `json:"reset"`
}
