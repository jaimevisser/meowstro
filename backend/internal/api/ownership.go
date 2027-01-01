package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// OwnerClass says which node a request belongs to (docs/design/mesh-one-workspace.md §4, docs/api.md "Ownership
// classes"). Every route declares one in routeIO; TestEveryRouteDeclaresOwnership fails on a route without.
type OwnerClass string

const (
	// OwnerAgent: the node that runs the agent the path id belongs to (Owner.Kind, a store.OwnerNode kind). Writes
	// on another node are refused with 409 replica; reads are served from the local replica.
	OwnerAgent OwnerClass = "agent"
	// OwnerAgentBody: the node that runs the agent the JSON body names (Owner.Field). Writes only.
	OwnerAgentBody OwnerClass = "agentBody"
	// OwnerSpawn: the node a new cat is spawned on, the body's node_id (else this node; primary_node_id as the
	// default comes with forwarding, F3).
	OwnerSpawn OwnerClass = "spawn"
	// OwnerNode: the node named by ?node= (default: this node). Its data is node-local, so reads are refused too.
	OwnerNode OwnerClass = "node"
	// OwnerRead: a read of data that lives only on the agent's node (Owner.Kind). Served locally until F3 forwards
	// it (today's handlers answer for a replica themselves).
	OwnerRead OwnerClass = "ownerRead"
	// OwnerShared: written locally, sync carries it to the others.
	OwnerShared OwnerClass = "shared"
	// OwnerLocal: about the node you are talking to, hands out its credentials or changes how it is reached. Never
	// forwarded.
	OwnerLocal OwnerClass = "local"
	// OwnerMesh: peer routes (/mesh/*), never forwarded.
	OwnerMesh OwnerClass = "mesh"
)

// Owner is a route's ownership class with its arguments. It is written to the contract as the route's "owner".
type Owner struct {
	Class OwnerClass `json:"class"`
	// Kind is the store.OwnerNode kind of the path id (agent, ownerRead).
	Kind string `json:"kind,omitempty"`
	// Param is the path wildcard holding that id (agent, ownerRead); empty means "id".
	Param string `json:"param,omitempty"`
	// Field is the JSON body field naming the agent (agentBody).
	Field string `json:"field,omitempty"`
}

var (
	ownShared = Owner{Class: OwnerShared}
	ownLocal  = Owner{Class: OwnerLocal}
	ownMesh   = Owner{Class: OwnerMesh}
	ownNode   = Owner{Class: OwnerNode}
	ownSpawn  = Owner{Class: OwnerSpawn}
)

// ownAgent: the path id {id} names a thing of this store.OwnerNode kind.
func ownAgent(kind string) Owner { return Owner{Class: OwnerAgent, Kind: kind} }

// ownAgentAt: the path wildcard param names a thing of this kind.
func ownAgentAt(param, kind string) Owner { return Owner{Class: OwnerAgent, Kind: kind, Param: param} }

// ownBody: the body field names the agent.
func ownBody(field string) Owner { return Owner{Class: OwnerAgentBody, Field: field} }

// ownRead: owner-only data of the thing {id} names.
func ownRead(kind string) Owner { return Owner{Class: OwnerRead, Kind: kind} }

func (o Owner) param() string {
	if o.Param == "" {
		return "id"
	}
	return o.Param
}

func isRead(r *http.Request) bool { return r.Method == http.MethodGet || r.Method == http.MethodHead }

// requireOwner resolves the node the request belongs to under its route's class and refuses it with a
// *core.ReplicaError when that is another node: nothing is forwarded yet (slice F2). Shared, local and mesh routes,
// reads other than a node-class read with ?node=, and ids this node does not know are handled here.
func (s *Server) requireOwner(r *http.Request, o Owner) error {
	ctx := r.Context()
	switch o.Class {
	case OwnerAgent:
		if isRead(r) {
			return nil
		}
		return s.M.RequireOwner(ctx, o.Kind, r.PathValue(o.param()))
	case OwnerAgentBody:
		if isRead(r) {
			return nil
		}
		return s.M.RequireOwner(ctx, "agent", bodyField(r, o.Field))
	case OwnerSpawn:
		if isRead(r) {
			return nil
		}
		return s.requireNode(ctx, bodyField(r, "node_id"), false, "a new cat on %s is spawned there; spawning on another node is not forwarded yet")
	case OwnerNode:
		return s.requireNode(ctx, r.URL.Query().Get("node"), true, "this asks %s; requests for another node are not forwarded yet")
	}
	return nil
}

// requireNode refuses a request that names another paired node. An unknown node is 404 when strict (?node=), else
// left to the handler (a spawn's node_id is validated there).
func (s *Server) requireNode(ctx context.Context, id string, strict bool, msg string) error {
	if id == "" || id == s.M.NodeID {
		return nil
	}
	n, err := s.M.DB.GetNode(ctx, id)
	if err != nil {
		if strict {
			return fmt.Errorf("unknown node %s: %w", id, store.ErrNotFound)
		}
		return nil
	}
	if n.IsSelf {
		return nil
	}
	return &core.ReplicaError{OwnerID: n.ID, OwnerName: n.Name, Msg: fmt.Sprintf(msg, n.Name)}
}

// bodyField reads one string field of the JSON body and puts the body back for the handler. "" when the body is not
// a JSON object or the field is not a string (the handler reports a bad body itself).
func bodyField(r *http.Request, field string) string {
	if r.Body == nil {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	r.Body = io.NopCloser(bytes.NewReader(b))
	if err != nil {
		return ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	var v string
	if json.Unmarshal(m[field], &v) != nil {
		return ""
	}
	return v
}
