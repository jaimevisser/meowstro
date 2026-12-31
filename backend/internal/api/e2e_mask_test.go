package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// An MCP call goes through the outbound sink (core/outbound.go): a vault value the cat reads back (a note the user
// pasted it into) is masked in the result, args naming it reach the tool masked, the error text is masked, and no
// event carries it. The other sink paths are covered by core's TestOutboundSinkMasksEveryPath and, end to end, by
// TestVaultCRUDDeliveryAndRedaction, TestVaultValueRedactedInMCPToolArguments and TestIssueSyncCommentRedactsVault.
func TestOutboundSinkMasksMCPCalls(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const val = "MCP-RESULT-VALUE-4b3a2c1d"
	const marker = "‹secret:MCP_KEY›"
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "mask"}, &proj)
	e.must("POST", "/secrets?project="+proj.ID, map[string]any{"name": "MCP_KEY", "value": val}, nil)
	var note store.CanvasItem
	e.must("POST", "/projects/"+proj.ID+"/canvas/items", map[string]any{"type": "note", "data": map[string]string{"text": "pasted " + val}}, &note)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": "wait"}, &ag)
	e.waitIdle(ag.ID)
	evs, stop := e.m.Bus.Subscribe()
	defer stop()

	call := func(name string, args any) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		resp, err := http.Post(e.url+"/mcp/"+e.m.AgentToken(ag.ID), "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return string(raw)
	}
	res := call("canvas_list", map[string]any{"id": note.ID})
	if strings.Contains(res, val) || !strings.Contains(res, marker) {
		t.Errorf("canvas_list result not masked: %s", res)
	}
	// the args are masked before the tool sees them: a purr echoing the value is stored with the marker
	call("post_purr", map[string]any{"title": "T", "markdown": "echo " + val})
	if n := e.count(`SELECT COUNT(*) FROM feed_item WHERE body LIKE ?`, "%"+marker+"%"); n != 1 {
		t.Errorf("purr body not masked: %d", n)
	}
	// an error naming the value
	if res := call("canvas_list", map[string]any{"id": "missing-" + val}); strings.Contains(res, val) {
		t.Errorf("error result not masked: %s", res)
	}
	for done := false; !done; {
		select {
		case ev := <-evs:
			if strings.Contains(string(ev.Payload), val) {
				t.Errorf("value in event %s: %s", ev.Type, ev.Payload)
			}
		default:
			done = true
		}
	}
	for _, h := range e.dbHasText(val) {
		if h != "canvas_item.data" && h != "oplog.cols" { // the user's own note and its sync op
			t.Errorf("value stored outside the user's own note: %s", h)
		}
	}
}
