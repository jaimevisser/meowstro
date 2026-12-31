package events

import (
	"encoding/json"
	"testing"
)

// The typed payloads replaced map literals; each case pins the wire JSON of the map it replaced, byte for byte.
func TestPayloadsMatchTheMapsTheyReplaced(t *testing.T) {
	gid := "p1"
	code := 3
	cases := []struct {
		name string
		got  any
		was  any
	}{
		{"agent status", AgentPatch{Status: Ptr("idle"), StatusText: Ptr("")}, map[string]any{"status": "idle", "status_text": ""}},
		{"agent context zero", AgentPatch{ContextTokens: Ptr[int64](0), ContextWindow: Ptr[int64](0)}, map[string]any{"context_tokens": 0, "context_window": 0}},
		{"agent ended", AgentPatch{Status: Ptr("done"), Ended: Ptr(true)}, map[string]any{"status": "done", "ended": true}},
		{"agent face", AgentPatch{AvatarSeed: Ptr("s")}, map[string]any{"avatar_seed": "s"}},
		{"task exited", TaskUpdate{TaskID: "t", State: "exited", ExitCode: Ptr(0)}, map[string]any{"task_id": "t", "state": "exited", "exit_code": 0}},
		{"task queued", TaskUpdate{TaskID: "t", State: "queued", QueuePosition: Ptr(0)}, map[string]any{"task_id": "t", "state": "queued", "queue_position": 0}},
		{"task placed", TaskUpdate{TaskID: "t", State: "failed", NodeID: "n", ExitCode: &code, Reason: "r"}, map[string]any{"task_id": "t", "state": "failed", "node_id": "n", "exit_code": 3, "reason": "r"}},
		{"task placed no code", TaskUpdate{TaskID: "t", State: "running", NodeID: "n"}, map[string]any{"task_id": "t", "state": "running", "node_id": "n"}},
		{"task output", TaskOutput{TaskID: "t", Seq: 9}, map[string]any{"task_id": "t", "seq": 9}},
		{"delta", MessageDelta{Text: "hi <b>"}, map[string]string{"text": "hi <b>"}},
		{"assignment", AssignmentUpdated{ID: "a", AgentID: "c", State: "open"}, map[string]any{"id": "a", "agent_id": "c", "state": "open"}},
		{"ref", Ref{ID: "x"}, map[string]any{"id": "x"}},
		{"canvas item", CanvasChanged{ItemID: "i"}, map[string]string{"item_id": "i"}},
		{"canvas all", CanvasChanged{}, nil},
		{"node status", NodeStatus{NodeID: "n", Status: "online"}, map[string]string{"node_id": "n", "status": "online"}},
		{"sync snapshot", SyncUpdated{NodeID: "n", Kind: "snapshot"}, map[string]string{"node_id": "n", "kind": "snapshot"}},
		{"sync ops", SyncUpdated{Kind: "ops"}, map[string]string{"kind": "ops"}},
		{"knowledge global", KnowledgeUpdated{Kind: "manual", Project: ""}, map[string]string{"kind": "manual", "project": ""}},
		{"account", AccountUpdated{AccountID: "a"}, map[string]string{"account_id": "a"}},
		{"account by sync", AccountUpdated{ID: "a"}, map[string]string{"id": "a"}},
		{"account any", AccountUpdated{}, nil},
		{"usage", UsageUpdated{AccountID: "a"}, map[string]string{"account_id": "a"}},
		{"suggestions", UsageSuggestions{Count: 2}, map[string]int{"count": 2}},
		{"git creds deleted", GitCredentialsChanged{ID: "g", Deleted: true}, map[string]any{"id": "g", "deleted": true}},
		{"git creds", GitCredentialsChanged{ID: "g"}, map[string]string{"id": "g"}},
		{"mcp servers deleted", MCPServersChanged{Name: "m", Deleted: true}, map[string]any{"name": "m", "deleted": true}},
		{"secret global", SecretsChanged{ID: "s"}, map[string]any{"id": "s", "project_id": (*string)(nil)}},
		{"secret project", SecretsChanged{ID: "s", ProjectID: &gid}, map[string]any{"id": "s", "project_id": &gid}},
		{"secret accessed", SecretsAccessed{ID: "s", Outcome: "denied"}, map[string]any{"id": "s", "project_id": (*string)(nil), "outcome": "denied"}},
		{"mcp call", MCPCall{Tool: "t", Error: ""}, map[string]any{"tool": "t", "error": ""}},
	}
	for _, c := range cases {
		got, was := mustJSON(c.got), mustJSON(c.was)
		if string(got) != string(was) {
			t.Errorf("%s: %s, was %s", c.name, got, was)
		}
	}
	if b, _ := json.Marshal(CanvasChanged{}); string(b) != "{}" {
		t.Errorf("empty payload: %s", b)
	}
}
